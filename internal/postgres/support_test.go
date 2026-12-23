package postgres_test

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// The tests arrange rows with their own SQL rather than through the store, so
// a scenario says exactly which facts it starts from, and read what a write
// did with their own SQL too, so the expectation never comes from the store
// under test.

const (
	tenantA domain.TenantID = "tenant-a"
	tenantB domain.TenantID = "tenant-b"
)

// Two snapshots a stack template can be compared against. desired* is what
// every arranged stack template wants; an arranged run carries either it or
// the older one, so a write that copied the wrong side shows.
const (
	olderRevision   domain.TemplateRevisionID = "rev-1"
	olderConfig                               = `{"size": "s"}`
	desiredRevision domain.TemplateRevisionID = "rev-2"
	desiredConfig                             = `{"size": "m"}`
)

type fixture struct {
	t     *testing.T
	pool  *pgxpool.Pool
	store *postgres.Store
}

// newFixture is a migrated schema of the test's own and a store over it.
func newFixture(t *testing.T) fixture {
	t.Helper()
	pool := postgrestest.MigratedPool(t)
	return fixture{t: t, pool: pool, store: postgres.NewStore(pool)}
}

// newCipherFixture is newFixture with a store that holds the credential
// cipher, for what the store keeps encrypted.
func newCipherFixture(t *testing.T) fixture {
	t.Helper()
	pool := postgrestest.MigratedPool(t)
	return fixture{t: t, pool: pool, store: postgres.NewStore(pool, postgres.WithCredentialCipher(credentialCipher(t)))}
}

// credentialCipher is the cipher a cipher fixture's store holds. Every call
// makes one from the same key, so a row a test arranges with it is one the
// store can open.
func credentialCipher(t *testing.T) *encryption.Cipher {
	t.Helper()
	cipher, err := encryption.NewCipher(strings.Repeat("c", 32))
	require.NoError(t, err)
	return cipher
}

func (f fixture) exec(sql string, args ...any) {
	f.t.Helper()
	_, err := f.pool.Exec(f.t.Context(), sql, args...)
	require.NoError(f.t, err)
}

// stackTemplate installs tmpl-1 in stack-1 as an active stack template that
// wants desiredRevision with desiredConfig, with nothing planned or applied
// yet. Every reference is a key, so the stack, the template and both its
// revisions are arranged too, unless the test arranged them first.
func (f fixture) stackTemplate(tenant domain.TenantID, id domain.StackTemplateID) {
	f.t.Helper()
	f.exec(`insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-1', $1, 'web', 'web', 'user-1', now()) on conflict do nothing`, tenant)
	f.exec(`insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ('tmpl-1', $1, 'acme', 'infra', 'main', 'web') on conflict do nothing`, tenant)
	// Each revision's id doubles as its commit, so the two never share one.
	f.exec(`insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref,
			resolved_commit_sha, root_path, name, status)
		values ($2, $1, 'tmpl-1', 'acme', 'infra', 'main', $2, 'web', 'web', 'active'),
			($3, $1, 'tmpl-1', 'acme', 'infra', 'main', $3, 'web', 'web', 'active')
		on conflict do nothing`, tenant, olderRevision, desiredRevision)
	f.exec(`
		insert into stack_templates (id, tenant_id, stack_id, key, template_id, workspace_name, lifecycle,
			desired_template_revision_id, desired_config_json)
		values ($1, $2, 'stack-1', $1, 'tmpl-1', 'default', 'active', $3, $4::jsonb)
	`, id, tenant, desiredRevision, desiredConfig)
}

// pendingPlan makes runID the stack template's pending plan, as a finished
// plan with changes leaves it.
func (f fixture) pendingPlan(id domain.StackTemplateID, runID domain.TemplateRunID) {
	f.t.Helper()
	f.exec(`update stack_templates set pending_plan_run_id = $2, pending_plan_at = now() where id = $1`, id, runID)
}

// run is a template run as arranged: one row of template_runs, carrying the
// revision and config it snapshotted when it started.
type run struct {
	tenant        domain.TenantID
	id            domain.TemplateRunID
	stackTemplate domain.StackTemplateID
	operation     domain.OperationType
	status        domain.TemplateRunStatus
	revision      domain.TemplateRevisionID
	config        string
	number        int
}

// A run in a final status has finished, so it is arranged with a completion
// time, as every path that ends a run gives it one.
func (f fixture) run(r run) {
	f.t.Helper()
	f.exec(`
		insert into template_runs (id, tenant_id, stack_template_id, operation, status,
			template_revision_id, config_json, run_number, source_ref, workspace_name, trigger_actor, created_at,
			completed_at)
		values ($1, $2, $3, $4, $5, $6, $7::jsonb, $8, 'main', 'default', 'user-1', now(),
			case when $9 then now() end)
	`, r.id, r.tenant, r.stackTemplate, r.operation, r.status, r.revision, r.config, r.number, r.status.Terminal())
}

// execution records a workflow execution of the run's phase in status.
func (f fixture) execution(tenant domain.TenantID, runID domain.TemplateRunID, phase domain.RunPhase, status domain.TemplateRunExecutionStatus) {
	f.t.Helper()
	f.exec(`
		insert into template_run_workflow_executions (tenant_id, run_id, phase, workflow_id, actor, status, started_at, finished_at)
		values ($1, $2, $3, 'workflow-' || $3, 'user-1', $4::text, now(), case when $4::text = 'running' then null else now() end)
	`, tenant, runID, phase, status)
}

// snapshots are a stack template's pending plan and last apply as stored: the
// run each points at, that run's revision and config, and whether its time is
// set. No run reads as "" throughout.
type snapshots struct {
	pendingRunID    string
	pendingRevision string
	pendingConfig   string
	pendingAtSet    bool
	appliedRunID    string
	appliedRevision string
	appliedConfig   string
	appliedAtSet    bool
}

func (f fixture) snapshots(id domain.StackTemplateID) snapshots {
	f.t.Helper()
	var s snapshots
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `
		select coalesce(st.pending_plan_run_id, ''), coalesce(pending.template_revision_id, ''),
			coalesce(pending.config_json::text, ''), st.pending_plan_at is not null,
			coalesce(st.last_applied_run_id, ''), coalesce(applied.template_revision_id, ''),
			coalesce(applied.config_json::text, ''), st.last_applied_at is not null
		from stack_templates st
		left join template_runs pending on pending.id = st.pending_plan_run_id
		left join template_runs applied on applied.id = st.last_applied_run_id
		where st.id = $1
	`, id).Scan(&s.pendingRunID, &s.pendingRevision, &s.pendingConfig, &s.pendingAtSet,
		&s.appliedRunID, &s.appliedRevision, &s.appliedConfig, &s.appliedAtSet))
	return s
}

// stamp reads one of a stack template's timestamps, column, a constant of
// the caller's, in UTC.
func (f fixture) stamp(column string, id domain.StackTemplateID) time.Time {
	f.t.Helper()
	var at time.Time
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `select `+column+` from stack_templates where id = $1`, id).Scan(&at))
	return at.UTC()
}

func (f fixture) runStatus(id domain.TemplateRunID) string {
	f.t.Helper()
	var status string
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `select status from template_runs where id = $1`, id).Scan(&status))
	return status
}

// count runs a select count(*) of the caller's.
func (f fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), sql, args...).Scan(&n))
	return n
}

// seen reads the stack template the way the app does, for the status a reader
// is shown.
func (f fixture) seen(tenant domain.TenantID, id domain.StackTemplateID) domain.StackTemplate {
	f.t.Helper()
	stackTemplate, err := f.store.GetStackTemplate(f.t.Context(), tenant, id)
	require.NoError(f.t, err)
	return stackTemplate
}

// requireRefused fails unless err is Postgres refusing a write with the given
// SQLSTATE: 23502 for a null, 23503 for a foreign key, 23514 for a check.
func requireRefused(t *testing.T, err error, sqlState string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "want SQLSTATE %s, got %v", sqlState, err)
	require.Equal(t, sqlState, pgErr.Code)
}

// The helpers below race writers against each other: hold the row they
// write, start them on a named store, wait until each is queued on the row,
// then let go.

// namedStore is a store on f's schema, built with options, whose connections
// carry a name of their own, returned, so pg_stat_activity can pick them out.
func (f fixture) namedStore(options ...postgres.Option) (*postgres.Store, string) {
	f.t.Helper()
	name := "racing-" + rand.Text()
	config := f.pool.Config().ConnConfig.Copy()
	config.RuntimeParams["application_name"] = name
	return postgres.NewStore(poolOnSchema(f.t, config), options...), name
}

// begin opens a transaction for the test to write in while racing writers
// wait on it. The test's end rolls it back unless the test committed it, so a
// failed wait does not hold what it wrote.
func (f fixture) begin() pgx.Tx {
	f.t.Helper()
	tx, err := f.pool.Begin(f.t.Context())
	require.NoError(f.t, err)
	f.t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

// execIn makes a write of the caller's in tx.
func (f fixture) execIn(tx pgx.Tx, sql string, args ...any) {
	f.t.Helper()
	_, err := tx.Exec(f.t.Context(), sql, args...)
	require.NoError(f.t, err)
}

// holdRow locks tenant A's row id in table for no key update, the lock an
// update takes, until the returned release.
func (f fixture) holdRow(table, id string) func() {
	f.t.Helper()
	tx := f.begin()
	f.execIn(tx, `select 1 from `+table+` where tenant_id = $1 and id = $2 for no key update`, tenantA, id)
	return func() { _ = tx.Rollback(context.Background()) }
}

// racing starts write on a store of its own and returns once it waits on a
// lock, with a wait for what it returns.
func (f fixture) racing(write func(context.Context, *postgres.Store) error) (outcome func() error) {
	f.t.Helper()
	store, name := f.namedStore()
	var err error
	var wg sync.WaitGroup
	wg.Go(func() { err = write(f.t.Context(), store) })
	f.waitForLockWaiters(name, 1)
	return func() error {
		wg.Wait()
		return err
	}
}

// racingStart is racing for a run's start, with the number the run got.
func (f fixture) racingStart(run domain.TemplateRun) func() (int, error) {
	f.t.Helper()
	var number int
	outcome := f.racing(func(ctx context.Context, store *postgres.Store) error {
		var err error
		number, err = store.CreateTemplateRun(ctx, run)
		return err
	})
	return func() (int, error) {
		err := outcome()
		return number, err
	}
}

// waitForLockWaiters holds the test until n of the connections named name
// wait on a lock.
func (f fixture) waitForLockWaiters(name string, n int) {
	f.t.Helper()
	require.EventuallyWithT(f.t, func(c *assert.CollectT) {
		var waiting int
		require.NoError(c, f.pool.QueryRow(f.t.Context(), `
			select count(*) from pg_stat_activity where application_name = $1 and wait_event_type = 'Lock'
		`, name).Scan(&waiting))
		assert.Equal(c, n, waiting)
	}, 10*time.Second, 10*time.Millisecond, "the racing writers never all waited on a lock")
}
