package authorization_test

import (
	"net/url"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// pool_max_conns and the rest of pgxpool's settings go on the URL an operator
// gives the api, and Postgres refuses a connection that sends it one.
func TestMigrateTakesAURLThatSizesThePool(t *testing.T) {
	testPool(t) // skips without a database
	sized, err := url.Parse(os.Getenv("OPENPLAN_POSTGRES_TEST_DSN"))
	require.NoError(t, err)
	query := sized.Query()
	query.Set("pool_max_conns", "3")
	query.Set("pool_max_conn_idle_time", "1m")
	sized.RawQuery = query.Encode()

	require.NoError(t, authorization.Migrate(t.Context(), sized.String()))
}

// A space in a setting's value has to reach Postgres as a space, whether or
// not a pool setting is taken out beside it.
func TestMigrateLeavesTheRestOfTheURLAsWritten(t *testing.T) {
	testPool(t) // skips without a database
	dsn := os.Getenv("OPENPLAN_POSTGRES_TEST_DSN")
	for name, settings := range map[string]string{
		"with no pool setting":  "&options=-c%20statement_timeout%3D60000",
		"between pool settings": "&pool_max_conns=3&options=-c%20statement_timeout%3D60000&pool_min_conns=1",
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, authorization.Migrate(t.Context(), dsn+settings))
		})
	}
}

func TestMigrateDoesNotShowThePasswordOfAURLItCannotRead(t *testing.T) {
	for name, databaseURL := range map[string]string{
		"a bad pool size":     "postgres://openplan:hunter2@localhost/openplan?pool_max_conns=many",
		"a bad port":          "postgres://openplan:hunter2@localhost:port/openplan",
		"not a URL but a DSN": "host=localhost user=openplan password=hunter2%zz",
	} {
		t.Run(name, func(t *testing.T) {
			err := authorization.Migrate(t.Context(), databaseURL)

			require.Error(t, err)
			require.NotContains(t, err.Error(), "hunter2")
		})
	}
}
