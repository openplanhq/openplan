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
