package postgres_test

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// migrationFiles is every migration in the repository, by version: the file
// names in migrations/, read from disk rather than from what Migrate embeds,
// so a file Migrate skipped shows up as missing.
func migrationFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir("migrations")
	require.NoError(t, err)
	versions := make([]string, 0, len(entries))
	for _, entry := range entries {
		versions = append(versions, strings.TrimSuffix(entry.Name(), ".sql"))
	}
	return versions
}

func appliedVersions(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `select version from schema_migrations order by version`)
	require.NoError(t, err)
	var versions []string
	for rows.Next() {
		var version string
		require.NoError(t, rows.Scan(&version))
		versions = append(versions, version)
	}
	require.NoError(t, rows.Err())
	return versions
}

func TestMigrateAppliesEveryMigrationToAnEmptySchema(t *testing.T) {
	t.Parallel()
	pool := postgrestest.Pool(t)

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	assert.Equal(t, migrationFiles(t), appliedVersions(t, pool))
}

func TestMigrateAgainAppliesNothing(t *testing.T) {
	t.Parallel()
	pool := postgrestest.Pool(t)
	require.NoError(t, postgres.Migrate(t.Context(), pool))
	var firstRun string
	require.NoError(t, pool.QueryRow(t.Context(), `select max(applied_at)::text from schema_migrations`).Scan(&firstRun))

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	// A second run that re-applied anything would have recorded it later
	// than the first run's last migration.
	var latest string
	require.NoError(t, pool.QueryRow(t.Context(), `select max(applied_at)::text from schema_migrations`).Scan(&latest))
	assert.Equal(t, firstRun, latest)
	assert.Equal(t, migrationFiles(t), appliedVersions(t, pool))
}

func TestMigrationRefusesTemplatesThatShareARepositoryAndPath(t *testing.T) {
	t.Parallel()
	// An install from before #747, where a ref made its own template: put the
	// schema back to that, with acme/infra's web path registered on two refs.
	pool := postgrestest.MigratedPool(t)
	_, err := pool.Exec(t.Context(), `
		delete from schema_migrations where version = '0052_template_identity_without_ref';
		drop index templates_identity_idx;
		create unique index templates_identity_idx on templates (tenant_id, repo_owner, repo_name, root_path, source_ref);
		insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ('tmpl-1', 'tenant-a', 'acme', 'infra', 'main', 'web'),
			('tmpl-2', 'tenant-a', 'acme', 'infra', 'feat/x', 'web');
	`)
	require.NoError(t, err)

	err = postgres.Migrate(t.Context(), pool)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "acme/infra:web")
	assert.NotContains(t, appliedVersions(t, pool), "0052_template_identity_without_ref")
}

// migratedBefore is a schema migrated up to, not including, version: every
// earlier migration applied and recorded the way Migrate records it, so the
// next Migrate applies version and what follows.
func migratedBefore(t *testing.T, version string) *pgxpool.Pool {
	t.Helper()
	pool := postgrestest.Pool(t)
	_, err := pool.Exec(t.Context(), `create table schema_migrations (version text primary key, applied_at timestamptz not null default now())`)
	require.NoError(t, err)
	for _, earlier := range migrationFiles(t) {
		if earlier >= version {
			break
		}
		sql, err := os.ReadFile("migrations/" + earlier + ".sql")
		require.NoError(t, err)
		_, err = pool.Exec(t.Context(), string(sql))
		require.NoError(t, err, earlier)
		_, err = pool.Exec(t.Context(), `insert into schema_migrations (version) values ($1)`, earlier)
		require.NoError(t, err)
	}
	return pool
}

// mustExec runs sql on pool, failing the test if Postgres refuses it.
func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(t.Context(), sql, args...)
	require.NoError(t, err)
}

// installedBefore is a schema migrated up to, not including, version, holding
// stack-1, tmpl-1 with rev-1 and rev-2, and st-web installed in stackID wanting
// rev-2 with {"size": "m"}, nothing planned or applied.
func installedBefore(t *testing.T, version, stackID string) *pgxpool.Pool {
	t.Helper()
	pool := migratedBefore(t, version)
	mustExec(t, pool, `
		insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-1', 'tenant-a', 'web', 'web', 'user-1', now());
		insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ('tmpl-1', 'tenant-a', 'acme', 'infra', 'main', 'web');
		insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref,
			resolved_commit_sha, root_path, name, status)
		values ('rev-1', 'tenant-a', 'tmpl-1', 'acme', 'infra', 'main', 'aaa', 'web', 'web', 'active'),
			('rev-2', 'tenant-a', 'tmpl-1', 'acme', 'infra', 'main', 'bbb', 'web', 'web', 'active');
	`)
	mustExec(t, pool, `
		insert into stack_templates (id, tenant_id, stack_id, key, template_id, workspace_name, lifecycle,
			desired_template_revision_id, desired_config_json)
		values ('st-web', 'tenant-a', $1, 'web', 'tmpl-1', 'default', 'active', 'rev-2', '{"size": "m"}')
	`, stackID)
	return pool
}

const referenceKeys = "0054_references_are_foreign_keys"

// beforeReferenceKeys is installedBefore 0054, the way rows were written before
// every reference was a key (an empty id for none), with run-web, a finished
// apply on st-web, naming runRevision.
func beforeReferenceKeys(t *testing.T, stackID string, runRevision string) *pgxpool.Pool {
	t.Helper()
	pool := installedBefore(t, referenceKeys, stackID)
	mustExec(t, pool, `
		insert into template_runs (id, tenant_id, stack_template_id, operation, status, template_revision_id,
			run_number, source_ref, workspace_name, trigger_actor, created_at, completed_at)
		values ('run-web', 'tenant-a', 'st-web', 'apply', 'completed', $1, 1, 'main', 'default', 'user-1', now(), now())
	`, runRevision)
	return pool
}

func TestMigrationTurnsAnEmptyReferenceIntoNone(t *testing.T) {
	t.Parallel()
	pool := beforeReferenceKeys(t, "stack-1", "rev-2")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	var none bool
	require.NoError(t, pool.QueryRow(t.Context(),
		`select last_applied_run_id is null from stack_templates where id = 'st-web'`).Scan(&none))
	assert.True(t, none)
}

func TestMigrationClearsARunsReferenceToARevisionThatIsGone(t *testing.T) {
	t.Parallel()
	// Deleting a template took its revisions while runs still named them,
	// before the key could set those references null itself.
	pool := beforeReferenceKeys(t, "stack-1", "rev-gone")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	var none bool
	require.NoError(t, pool.QueryRow(t.Context(),
		`select template_revision_id is null from template_runs where id = 'run-web'`).Scan(&none))
	assert.True(t, none)
}

func TestMigrationRefusesAnInstallInAStackThatDoesNotExist(t *testing.T) {
	t.Parallel()
	// A stack's row is never removed, so an install naming a missing one is damage
	// to look at, not history to clear: the upgrade stops on it.
	pool := beforeReferenceKeys(t, "stack-gone", "rev-2")

	err := postgres.Migrate(t.Context(), pool)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "stack_templates_stack_id_fkey")
	assert.NotContains(t, appliedVersions(t, pool), referenceKeys)
}

const snapshotsFromRuns = "0055_snapshots_from_runs"

// beforeSnapshotsFromRuns is installedBefore 0055 with run-web, a plan of
// exactly what st-web wants, waiting for approval as its pending plan, and
// copiedRevision copied beside the pointer as the plan's revision.
func beforeSnapshotsFromRuns(t *testing.T, copiedRevision string) *pgxpool.Pool {
	t.Helper()
	pool := installedBefore(t, snapshotsFromRuns, "stack-1")
	mustExec(t, pool, `
		insert into template_runs (id, tenant_id, stack_template_id, operation, status, template_revision_id,
			config_json, run_number, source_ref, workspace_name, trigger_actor, created_at)
		values ('run-web', 'tenant-a', 'st-web', 'apply', 'waiting_approval', 'rev-2', '{"size": "m"}',
			1, 'main', 'default', 'user-1', now())
	`)
	mustExec(t, pool, `
		update stack_templates
		set pending_plan_run_id = 'run-web', pending_plan_template_revision_id = $1,
			pending_plan_config_json = '{"size": "m"}', pending_plan_at = now()
		where id = 'st-web'
	`, copiedRevision)
	return pool
}

func TestMigrationKeepsAPendingPlanThatMatchesMatching(t *testing.T) {
	t.Parallel()
	// Before 0055 an install kept copies of its pending plan's revision and
	// config; after it they are read from the plan's run, and an install whose
	// plan matched still does, so its apply stays allowed.
	pool := beforeSnapshotsFromRuns(t, "rev-2")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	got, err := postgres.NewStore(pool).GetStackTemplate(t.Context(), "tenant-a", "st-web")
	require.NoError(t, err)
	assert.Equal(t, domain.PlanMatches, got.PlanState())
}

func TestMigrationRefusesAnInstallWhosePlanCopyDiffersFromItsRun(t *testing.T) {
	t.Parallel()
	// A copy no writer could have made: dropping it would change what the
	// install reports, here from a stale plan to one the apply gate lets
	// through, so the upgrade stops and names the install instead.
	pool := beforeSnapshotsFromRuns(t, "rev-1")

	err := postgres.Migrate(t.Context(), pool)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "st-web")
	assert.NotContains(t, appliedVersions(t, pool), snapshotsFromRuns)
}

const runTimes = "0056_run_times"

// beforeRunTimes is installedBefore 0056 with run-web on st-web in status,
// created and completed at the given times, an empty one meaning none, as
// older code could leave a run.
func beforeRunTimes(t *testing.T, status, createdAt, completedAt string) *pgxpool.Pool {
	t.Helper()
	pool := installedBefore(t, runTimes, "stack-1")
	mustExec(t, pool, `
		insert into template_runs (id, tenant_id, stack_template_id, operation, status, template_revision_id,
			run_number, source_ref, workspace_name, trigger_actor, created_at, completed_at)
		values ('run-web', 'tenant-a', 'st-web', 'apply', $1, 'rev-2', 1, 'main', 'default', 'user-1',
			nullif($2, '')::timestamptz, nullif($3, '')::timestamptz)
	`, status, createdAt, completedAt)
	return pool
}

// runHas reports whether run-web satisfies condition, a predicate on its row.
func runHas(t *testing.T, pool *pgxpool.Pool, condition string) bool {
	t.Helper()
	var holds bool
	require.NoError(t, pool.QueryRow(t.Context(), `select `+condition+` from template_runs where id = 'run-web'`).Scan(&holds))
	return holds
}

func TestMigrationLeavesARunThatKeepsTheRuleAsItWas(t *testing.T) {
	t.Parallel()
	pool := beforeRunTimes(t, "completed", "2026-01-01T09:00:00Z", "2026-01-01T10:00:00Z")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	assert.True(t, runHas(t, pool,
		"created_at = '2026-01-01T09:00:00Z' and completed_at = '2026-01-01T10:00:00Z'"))
}

func TestMigrationGivesARunWithoutACreationTimeItsCompletionTime(t *testing.T) {
	t.Parallel()
	pool := beforeRunTimes(t, "failed", "", "2026-01-01T10:00:00Z")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	assert.True(t, runHas(t, pool, "created_at = '2026-01-01T10:00:00Z'"))
}

func TestMigrationGivesARunWithNeitherTimeOne(t *testing.T) {
	t.Parallel()
	pool := beforeRunTimes(t, "queued", "", "")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	assert.True(t, runHas(t, pool, "created_at is not null"))
}

func TestMigrationGivesAFinishedRunWithoutACompletionTimeItsCreationTime(t *testing.T) {
	t.Parallel()
	pool := beforeRunTimes(t, "failed", "2026-01-01T09:00:00Z", "")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	assert.True(t, runHas(t, pool, "completed_at = '2026-01-01T09:00:00Z'"))
}

func TestMigrationTakesTheCompletionTimeFromARunStillInFlight(t *testing.T) {
	t.Parallel()
	pool := beforeRunTimes(t, "running", "2026-01-01T09:00:00Z", "2026-01-01T10:00:00Z")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	assert.True(t, runHas(t, pool, "completed_at is null"))
}

// poolOnSchema opens another pool on the schema config connects to.
func poolOnSchema(t *testing.T, config *pgx.ConnConfig) *pgxpool.Pool {
	t.Helper()
	poolConfig, err := pgxpool.ParseConfig("")
	require.NoError(t, err)
	poolConfig.ConnConfig = config.Copy()
	pool, err := pgxpool.NewWithConfig(t.Context(), poolConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

const deletedStacks = "0064_deleted_stacks"

func TestMigrationLeavesEveryStackThereIsUndeleted(t *testing.T) {
	t.Parallel()
	pool := installedBefore(t, deletedStacks, "stack-1")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	stacks, err := postgres.NewStore(pool).ListStacks(t.Context(), "tenant-a", nil)
	require.NoError(t, err)
	require.Len(t, stacks, 1)
	assert.Equal(t, domain.StackID("stack-1"), stacks[0].ID)
}

func TestMigrationKeepsAStacksSlugItsOwn(t *testing.T) {
	t.Parallel()
	pool := installedBefore(t, deletedStacks, "stack-1")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	err := postgres.NewStore(pool).CreateStack(t.Context(), stack(tenantA, "stack-2", "web"))
	assert.ErrorIs(t, err, app.ErrDuplicateStackSlug)
}

// A deferred trigger's events wait for the commit, and Postgres alters no table
// that has some waiting. It has none when no row was updated, so without a row
// here this would pass whatever Migrate did.
func TestAMigrationMayUpdateRowsADeferredTriggerWatchesThenAlterTheirTable(t *testing.T) {
	t.Parallel()
	pool := postgrestest.MigratedPool(t)
	mustExec(t, pool, `
		create table watched (note text);
		insert into watched values ('before');
		create function watch() returns trigger language plpgsql as $$ begin return null; end $$;
		create constraint trigger watch after update on watched
			deferrable initially deferred for each row execute function watch();
	`)

	err := postgres.ApplyMigration(t.Context(), pool, "9999_test", `
		update watched set note = 'after';
		alter table watched add column more text;
	`)

	assert.NoError(t, err)
}

const stackActivity = "0066_stack_activity"

// What a stack did before openplan kept it is worked out from its runs. When
// its templates changed was never recorded.
// @openspec ui/stacks#a-stack-from-an-older-version
func TestMigrationStartsEachStacksActivityFromItsLastRunOrItsCreation(t *testing.T) {
	t.Parallel()
	pool := installedBefore(t, stackActivity, "stack-1")
	created := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	mustExec(t, pool, `update stacks set created_at = $1`, created)
	mustExec(t, pool, `
		insert into stacks (id, tenant_id, name, slug, created_by, created_at, deleted_at, deleted_by)
		values ('stack-waits', 'tenant-a', 'waits', 'waits', 'user-1', $1, null, null),
			('stack-installed', 'tenant-a', 'installed', 'installed', 'user-1', $1, null, null),
			('stack-empty', 'tenant-a', 'empty', 'empty', 'user-1', $1, null, null),
			('stack-deleted', 'tenant-a', 'deleted', 'deleted', 'user-1', $1, $1, 'user-1')
	`, created)
	mustExec(t, pool, `
		insert into stack_templates (id, tenant_id, stack_id, key, template_id, workspace_name, lifecycle, desired_template_revision_id)
		values ('st-waits', 'tenant-a', 'stack-waits', 'web', 'tmpl-1', 'default', 'active', 'rev-2'),
			('st-installed', 'tenant-a', 'stack-installed', 'web', 'tmpl-1', 'default', 'active', 'rev-2')
	`)
	// stack-1's later run ended first, as two templates' runs can. The other's
	// plan was ready an hour after its run was started.
	mustExec(t, pool, `
		insert into template_runs (id, tenant_id, stack_template_id, operation, status, template_revision_id,
			run_number, source_ref, workspace_name, trigger_actor, created_at, completed_at)
		values ('run-1', 'tenant-a', 'st-web', 'apply', 'completed', 'rev-2', 1, 'main', 'default', 'user-1', $1::timestamptz + interval '1 hour', $1::timestamptz + interval '5 hours'),
			('run-2', 'tenant-a', 'st-web', 'apply', 'failed', 'rev-2', 2, 'main', 'default', 'user-1', $1::timestamptz + interval '2 hours', $1::timestamptz + interval '3 hours'),
			('run-3', 'tenant-a', 'st-waits', 'apply', 'waiting_approval', 'rev-2', 1, 'main', 'default', 'user-1', $1::timestamptz + interval '1 hour', null)
	`, created)
	mustExec(t, pool, `
		insert into template_run_workflow_executions (tenant_id, run_id, phase, workflow_id, actor, status, started_at, finished_at)
		values ('tenant-a', 'run-3', 'plan', 'workflow-plan', 'user-1', 'succeeded', $1::timestamptz + interval '1 hour', $1::timestamptz + interval '2 hours')
	`, created)

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	type activity struct {
		Stack, Kind string
		At          time.Time
	}
	rows, err := pool.Query(t.Context(), `select stack_id, last_activity, last_activity_at from stack_activity order by stack_id`)
	require.NoError(t, err)
	stored, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (activity, error) {
		var a activity
		err := row.Scan(&a.Stack, &a.Kind, &a.At)
		a.At = a.At.UTC()
		return a, err
	})
	require.NoError(t, err)
	assert.Equal(t, []activity{
		{"stack-1", "ran", created.Add(5 * time.Hour)},
		{"stack-empty", "created", created},
		{"stack-installed", "created", created},
		{"stack-waits", "ran", created.Add(2 * time.Hour)},
	}, stored)
}

func TestMigrateFromTwoReplicasAtOnceSucceedsForBothAndAppliesEachMigrationOnce(t *testing.T) {
	t.Parallel()
	// Two replicas starting together: two pools on one schema. Without the
	// migration lock both run the same DDL and one of them fails on it.
	config := postgrestest.Config(t)
	first, second := poolOnSchema(t, config), poolOnSchema(t, config)

	var wg sync.WaitGroup
	var firstErr, secondErr error
	wg.Go(func() { firstErr = postgres.Migrate(t.Context(), first) })
	wg.Go(func() { secondErr = postgres.Migrate(t.Context(), second) })
	wg.Wait()

	assert.NoError(t, firstErr)
	assert.NoError(t, secondErr)
	assert.Equal(t, migrationFiles(t), appliedVersions(t, first))
}

// What the template was at an old revision's commit isn't worked out after the
// fact: it says nothing, and never the same as another.
func TestMigrationLeavesOldRevisionsWithoutAContentHash(t *testing.T) {
	t.Parallel()
	pool := installedBefore(t, "0068_template_revisions_content_hash", "stack-1")

	require.NoError(t, postgres.Migrate(t.Context(), pool))

	rows, err := pool.Query(t.Context(), `select id, content_hash from template_revisions order by id`)
	require.NoError(t, err)
	hashes := map[string]string{}
	var id, hash string
	_, err = pgx.ForEachRow(rows, []any{&id, &hash}, func() error { hashes[id] = hash; return nil })
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"rev-1": "", "rev-2": ""}, hashes)
}

// A run's end clears the pending plan of whichever install it was, by tenant
// and run (releaseRunPlan). That its behaviour holds, the run-end tests in
// status_writers_test.go prove; this proves it no longer reads every install to
// do so: an index on exactly that predicate, partial since most installs have
// no plan pending.
func TestMigrationIndexesInstallsWithAPendingPlanByItsRun(t *testing.T) {
	t.Parallel()
	pool := postgrestest.MigratedPool(t)

	// Postgres prints the table with the test's schema, whose name is random.
	var def string
	require.NoError(t, pool.QueryRow(t.Context(), `
		select replace(indexdef, schemaname || '.', '') from pg_indexes
		where schemaname = current_schema() and indexname = 'stack_templates_tenant_id_pending_plan_run_id_idx'
	`).Scan(&def))

	assert.Equal(t, "CREATE INDEX stack_templates_tenant_id_pending_plan_run_id_idx ON stack_templates"+
		" USING btree (tenant_id, pending_plan_run_id) WHERE (pending_plan_run_id IS NOT NULL)", def)
}
