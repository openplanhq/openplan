package config

import (
	"strings"

	"github.com/vishu42/openplan/internal/domain"
)

// MakeAdminConfig is what openplan-api make-admin needs, and all it asks for:
// it has to run where the api's other settings aren't, such as a Kubernetes
// Job.
type MakeAdminConfig struct {
	PostgresURL      string
	OpenFGAStoreName string
	TenantID         domain.TenantID
}

// LoadMakeAdminConfig reads POSTGRES_URL and OPENFGA_STORE_NAME.
func LoadMakeAdminConfig(getenv func(string) string) (MakeAdminConfig, error) {
	postgresURL := strings.TrimSpace(getenv("POSTGRES_URL"))
	if err := requireAll(setting{"POSTGRES_URL", postgresURL}); err != nil {
		return MakeAdminConfig{}, err
	}
	openFGA, err := loadOpenFGAConfig(getenv)
	if err != nil {
		return MakeAdminConfig{}, err
	}
	return MakeAdminConfig{PostgresURL: postgresURL, OpenFGAStoreName: openFGA.StoreName, TenantID: defaultTenant}, nil
}
