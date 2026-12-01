package postgrestest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

func TestEachPoolSeesOnlyItsOwnSchemasRows(t *testing.T) {
	writer := postgrestest.Pool(t)
	reader := postgrestest.Pool(t)
	_, err := writer.Exec(t.Context(), "create table marker (id int)")
	require.NoError(t, err)

	var visible bool
	require.NoError(t, reader.QueryRow(t.Context(), "select to_regclass('marker') is not null").Scan(&visible))

	assert.False(t, visible)
}

func TestTheTestsSchemaIsDroppedWhenItEnds(t *testing.T) {
	var schema string
	t.Run("holder", func(t *testing.T) {
		require.NoError(t, postgrestest.Pool(t).QueryRow(t.Context(), "select current_schema()").Scan(&schema))
	})
	// The holder's cleanup has run once t.Run returns.
	observer := postgrestest.Pool(t)

	var exists bool
	require.NoError(t, observer.QueryRow(t.Context(),
		"select exists (select 1 from information_schema.schemata where schema_name = $1)", schema).Scan(&exists))

	assert.False(t, exists, "schema %s outlived its test", schema)
}

func TestMigratedPoolHasTheApplicationsTables(t *testing.T) {
	pool := postgrestest.MigratedPool(t)

	// stacks comes from migration 0004, so its presence says the migrations
	// ran in this test's schema, past the first few.
	var exists bool
	require.NoError(t, pool.QueryRow(t.Context(), "select to_regclass('stacks') is not null").Scan(&exists))

	assert.True(t, exists)
}
