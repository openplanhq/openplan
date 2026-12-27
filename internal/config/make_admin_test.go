package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
)

// openplan-api make-admin has to run where the api's other settings aren't,
// such as a Kubernetes Job, so it asks for the database alone.

func TestLoadMakeAdminConfigNeedsOnlyTheDatabase(t *testing.T) {
	cfg, err := config.LoadMakeAdminConfig(env{"POSTGRES_URL": " postgres://openplan@db/openplan "}.getenv)

	require.NoError(t, err)
	assert.Equal(t, config.MakeAdminConfig{
		PostgresURL:      "postgres://openplan@db/openplan",
		OpenFGAStoreName: "openplan",
		TenantID:         domain.TenantID("default"),
	}, cfg)
}

func TestLoadMakeAdminConfigTakesTheStoresName(t *testing.T) {
	cfg, err := config.LoadMakeAdminConfig(env{"POSTGRES_URL": "postgres://openplan@db/openplan", "OPENFGA_STORE_NAME": "acme"}.getenv)

	require.NoError(t, err)
	assert.Equal(t, "acme", cfg.OpenFGAStoreName)
}

func TestLoadMakeAdminConfigRequiresTheDatabase(t *testing.T) {
	_, err := config.LoadMakeAdminConfig(env{}.getenv)

	assertRefused(t, err, "POSTGRES_URL is required")
}
