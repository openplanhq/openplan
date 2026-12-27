// Package postgrestest gives each test a Postgres schema of its own, for the
// tests of code whose contract is what Postgres does: mocking pgx would only
// test the mock.
//
// The database is the one OPENPLAN_POSTGRES_TEST_DSN names. CI and
// `make check` set it; without it a test is skipped, with the reason. Each
// test gets a fresh schema with a random name, reached through a pool whose
// search_path is that schema, and dropped when the test ends, so tests run in
// parallel without seeing each other's rows. Migrations are kept apart too:
// the migration lock is per schema (internal/migrationlock).
//
// Import it only from _test.go files.
package postgrestest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/postgres"
)

// DSNVariable names the database the tests use.
const DSNVariable = "OPENPLAN_POSTGRES_TEST_DSN"

// Config returns a connection config for a fresh, empty schema of the test's
// own, for code that opens its own connections (internal/migrationlock). The
// schema is dropped when the test ends.
func Config(t *testing.T) *pgx.ConnConfig {
	t.Helper()
	dsn, schema := freshSchema(t)
	config, err := pgx.ParseConfig(dsn)
	require.NoError(t, err, "parse %s", DSNVariable)
	config.RuntimeParams["search_path"] = schema
	return config
}

// URL is the address of a fresh, empty schema of the test's own, for code that
// takes POSTGRES_URL. The public schema, where OpenFGA keeps its tables, is
// behind it.
func URL(t *testing.T) string {
	t.Helper()
	dsn, schema := freshSchema(t)
	address, err := url.Parse(dsn)
	require.NoError(t, err, "parse %s", DSNVariable)
	query := address.Query()
	query.Set("search_path", schema+",public")
	address.RawQuery = query.Encode()
	return address.String()
}

// freshSchema makes an empty schema in the test database, dropped when the
// test ends, and returns the database's address and the schema's name.
func freshSchema(t *testing.T) (dsn, schema string) {
	t.Helper()
	dsn = os.Getenv(DSNVariable)
	if dsn == "" {
		t.Skipf("needs Postgres: set %s (CI and `make check` do)", DSNVariable)
	}
	ctx := context.Background()

	admin, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err, "connect to the test database")
	defer admin.Close(ctx)

	// Lower case: search_path folds an unquoted name to it, and a random
	// name, unlike one built from the clock or the test's name, can't
	// collide across parallel tests or packages sharing the database.
	schema = "test_" + randomHex(t)
	quoted := pgx.Identifier{schema}.Sanitize()
	_, err = admin.Exec(ctx, "create schema "+quoted)
	require.NoError(t, err, "create the test schema")
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), dsn)
		if err != nil {
			t.Errorf("connect to drop test schema %s: %v", schema, err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), "drop schema "+quoted+" cascade"); err != nil {
			t.Errorf("drop test schema %s: %v", schema, err)
		}
	})
	return dsn, schema
}

// Pool returns a pool on a fresh, empty schema of the test's own.
func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	config := Config(t)
	poolConfig, err := pgxpool.ParseConfig("")
	require.NoError(t, err)
	poolConfig.ConnConfig = config
	pool, err := pgxpool.NewWithConfig(context.Background(), poolConfig)
	require.NoError(t, err, "open the test pool")
	t.Cleanup(pool.Close)
	return pool
}

// MigratedPool returns a pool on a schema of the test's own with the
// application's migrations applied, as the api applies them at startup.
func MigratedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := Pool(t)
	require.NoError(t, postgres.Migrate(context.Background(), pool), "migrate the test schema")
	return pool
}

func randomHex(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 8)
	_, err := rand.Read(raw)
	require.NoError(t, err)
	return hex.EncodeToString(raw)
}
