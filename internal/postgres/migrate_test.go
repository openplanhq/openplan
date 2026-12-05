package postgres_test

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

const referenceKeys = "0054_references_are_foreign_keys"

// beforeReferenceKeys arranges, the way rows were written before every
// reference was a key, stack-1 with st-web installed from tmpl-1's rev-2 and
// nothing applied or planned (an empty id for none), and run-web on st-web
// naming runRevision.
func beforeReferenceKeys(t *testing.T, stackID string, runRevision string) *pgxpool.Pool {
	t.Helper()
	pool := migratedBefore(t, referenceKeys)
	_, err := pool.Exec(t.Context(), `
		insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-1', 'tenant-a', 'web', 'web', 'user-1', now());
		insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ('tmpl-1', 'tenant-a', 'acme', 'infra', 'main', 'web');
		insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref,
			resolved_commit_sha, root_path, name, status)
		values ('rev-2', 'tenant-a', 'tmpl-1', 'acme', 'infra', 'main', 'abc123', 'web', 'web', 'active');
	`)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `
		insert into stack_templates (id, tenant_id, stack_id, key, template_id, workspace_name, lifecycle,
			desired_template_revision_id)
		values ('st-web', 'tenant-a', $1, 'web', 'tmpl-1', 'default', 'active', 'rev-2')
	`, stackID)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `
		insert into template_runs (id, tenant_id, stack_template_id, operation, status, template_revision_id,
			run_number, source_ref, workspace_name, trigger_actor, created_at)
		values ('run-web', 'tenant-a', 'st-web', 'apply', 'completed', $1, 1, 'main', 'default', 'user-1', now())
	`, runRevision)
	require.NoError(t, err)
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
	// Stacks are never deleted, so an install naming a missing one is damage
	// to look at, not history to clear: the upgrade stops on it.
	pool := beforeReferenceKeys(t, "stack-gone", "rev-2")

	err := postgres.Migrate(t.Context(), pool)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "stack_templates_stack_id_fkey")
	assert.NotContains(t, appliedVersions(t, pool), referenceKeys)
}

const snapshotsFromRuns = "0055_snapshots_from_runs"

// beforeSnapshotsFromRuns arranges, the way rows were written before 0055,
// st-web wanting rev-2 with {"size": "m"} and run-web, a plan of exactly that
// waiting for approval, as its pending plan, with copiedRevision copied beside
// the pointer as the plan's revision.
func beforeSnapshotsFromRuns(t *testing.T, copiedRevision string) *pgxpool.Pool {
	t.Helper()
	pool := migratedBefore(t, snapshotsFromRuns)
	_, err := pool.Exec(t.Context(), `
		insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-1', 'tenant-a', 'web', 'web', 'user-1', now());
		insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ('tmpl-1', 'tenant-a', 'acme', 'infra', 'main', 'web');
		insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref,
			resolved_commit_sha, root_path, name, status)
		values ('rev-1', 'tenant-a', 'tmpl-1', 'acme', 'infra', 'main', 'aaa', 'web', 'web', 'active'),
			('rev-2', 'tenant-a', 'tmpl-1', 'acme', 'infra', 'main', 'bbb', 'web', 'web', 'active');
		insert into stack_templates (id, tenant_id, stack_id, key, template_id, workspace_name, lifecycle,
			desired_template_revision_id, desired_config_json)
		values ('st-web', 'tenant-a', 'stack-1', 'web', 'tmpl-1', 'default', 'active', 'rev-2', '{"size": "m"}');
		insert into template_runs (id, tenant_id, stack_template_id, operation, status, template_revision_id,
			config_json, run_number, source_ref, workspace_name, trigger_actor, created_at)
		values ('run-web', 'tenant-a', 'st-web', 'apply', 'waiting_approval', 'rev-2', '{"size": "m"}',
			1, 'main', 'default', 'user-1', now());
	`)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `
		update stack_templates
		set pending_plan_run_id = 'run-web', pending_plan_template_revision_id = $1,
			pending_plan_config_json = '{"size": "m"}', pending_plan_at = now()
		where id = 'st-web'
	`, copiedRevision)
	require.NoError(t, err)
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
