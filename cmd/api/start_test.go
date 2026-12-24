package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/queue"
	"github.com/vishu42/openplan/internal/temporal"
)

// The install is from before the template catalog: vera views its one stack and
// pat views the platform, and nothing says where templates are. By the time the
// api would serve, after it dials Temporal, both have to be able to read them.
func TestRun_TemplatesAreReadableOnceStarted(t *testing.T) {
	auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
	require.NoError(t, err)
	stack, err := authorization.ObjectFromID(authorization.TypeStack, "stack-1")
	require.NoError(t, err)
	give(t, auth, "vera", stack)
	give(t, auth, "pat", authorization.Platform)

	readers := map[string]bool{}
	deps := startOver(auth, oldInstall{})
	deps.dialTemporal = func(ctx context.Context, _ temporal.Config) (client.Client, error) {
		catalog, err := authorization.CatalogOf("default")
		require.NoError(t, err)
		for _, sub := range []string{"vera", "pat", "nobody"} {
			readers[sub], err = auth.Can(ctx, sub, authorization.RelationCanView, catalog)
			require.NoError(t, err)
		}
		return nil, errFarEnough
	}

	err = runWithDependencies(t.Context(), developmentEnv, "v9.8.7", deps)

	require.ErrorIs(t, err, errFarEnough)
	assert.Equal(t, map[string]bool{"vera": true, "pat": true, "nobody": false}, readers)
}

var errFarEnough = errors.New("started as far as this test goes")

func give(t *testing.T, auth *authorization.Authorization, sub string, object authorization.Object) {
	t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(t, err)
	grant, err := authorization.NewGrant(subject, object, authorization.RelationViewer)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(t.Context(), grant))
}

// developmentEnv is the least an api starts with.
func developmentEnv(name string) string {
	return map[string]string{
		"POSTGRES_URL":           "postgres://openplan@localhost/openplan",
		"TEMPORAL_ADDRESS":       "localhost:7233",
		"TEMPORAL_NAMESPACE":     "default",
		"VALKEY_URL":             "redis://localhost:6379/0",
		"ARTIFACT_STORE_KIND":    "filesystem",
		"ARTIFACT_ROOT":          "/tmp/openplan-artifacts",
		"OIDC_ISSUER_URL":        "http://dex.localhost:5556/dex",
		"OIDC_CLIENT_ID":         "openplan-api",
		"OIDC_CLIENT_SECRET":     "local-only",
		"OPENPLAN_PUBLIC_URL":    "http://localhost:5173",
		"OPENPLAN_ROOT_SUBJECT":  "root-sub",
		"SESSION_ENCRYPTION_KEY": strings.Repeat("ab", 32),
	}[name]
}

// startOver is the api's dependencies with auth, store and nothing outside the
// process.
func startOver(auth *authorization.Authorization, store appRepositories) apiDependencies {
	deps := defaultAPIDependencies()
	deps.newVerifier = func(context.Context, authentication.OIDCVerifierConfig) (tokenVerifier, error) {
		return noProvider{}, nil
	}
	deps.newPostgresPool = func(context.Context, string) (postgresPool, error) { return noPostgres{}, nil }
	deps.migratePostgres = func(context.Context, postgresPool) error { return nil }
	deps.migrateAuthorization = func(context.Context, string) error { return nil }
	deps.newAuthorization = func(context.Context, postgresPool, string) (*authorization.Authorization, error) { return auth, nil }
	deps.newStore = func(postgresPool, *queue.SpecRegistry, *encryption.Cipher, *encryption.Cipher) (appRepositories, error) {
		return store, nil
	}
	deps.newLogReader = func(config.ArtifactStoreConfig) (app.TemplateRunLogReader, error) { return artifacts.LogStore{}, nil }
	unconnected := func(context.Context, string) (*redis.Client, error) { return redis.NewClient(&redis.Options{}), nil }
	deps.dialLiveLogs, deps.dialLiveLogReaders = unconnected, unconnected
	return deps
}

type noPostgres struct{}

func (noPostgres) Ping(context.Context) error { return nil }
func (noPostgres) Close()                     {}

type noProvider struct{ tokenVerifier }

func (noProvider) Close(context.Context) error { return nil }

// oldInstall is a store that holds stack-1, for what a start asks of it.
type oldInstall struct {
	appRepositories
	authentication.SessionStore
}

func (oldInstall) ListStacks(context.Context, domain.TenantID) ([]domain.Stack, error) {
	return []domain.Stack{{ID: "stack-1"}}, nil
}
