package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/postgres"
)

// Opening a pool connects to nothing, so these need no database.

func TestAPoolTakesItsSizeFromTheURL(t *testing.T) {
	for name, pool := range map[string]struct {
		url  string
		want int32
	}{
		"which sets one":  {"postgres://openplan@localhost/openplan?pool_max_conns=3", 3},
		"which sets none": {"postgres://openplan@localhost/openplan", 10},
	} {
		t.Run(name, func(t *testing.T) {
			opened, err := postgres.NewPool(t.Context(), pool.url)

			require.NoError(t, err)
			defer opened.Close()
			assert.Equal(t, pool.want, opened.Config().MaxConns)
		})
	}
}

func TestAPoolURLThatCannotBeReadDoesNotShowItsPassword(t *testing.T) {
	_, err := postgres.NewPool(t.Context(), "postgres://openplan:hunter2@localhost/openplan?pool_max_conns=many")

	require.ErrorContains(t, err, "pool_max_conns")
	assert.NotContains(t, err.Error(), "hunter2")
}
