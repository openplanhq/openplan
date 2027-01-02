package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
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
// @openspec backend/auth/visibility#a-stack-from-an-older-version
func TestRun_TemplatesAreReadableOnceStarted(t *testing.T) {
	auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
	require.NoError(t, err)
	stack, err := authorization.ObjectFromID(authorization.TypeStack, "stack-1")
	require.NoError(t, err)
	give(t, auth, "vera", stack, authorization.RelationViewer)
	give(t, auth, "pat", authorization.Platform, authorization.RelationViewer)

	readers := map[string]bool{}
	deps := startOver(auth, oldInstall{Store: apptest.NewStore()})
	deps.dialTemporal = func(ctx context.Context, _ temporal.Config) (client.Client, error) {
		catalog, err := authorization.CatalogOf("default")
		require.NoError(t, err)
		for _, sub := range []string{"vera", "pat", "nobody"} {
			readers[sub], err = auth.Can(ctx, sub, authorization.RelationCanView, catalog)
			require.NoError(t, err)
		}
		return nil, errFarEnough
	}

	err = runWithDependencies(t.Context(), developmentEnv.get, "v9.8.7", deps)

	require.ErrorIs(t, err, errFarEnough)
	assert.Equal(t, map[string]bool{"vera": true, "pat": true, "nobody": false}, readers)
}

// Who is an admin is settled, and said in the log, before the api serves.
// @openspec backend/auth/first-admin#nobody-is-named
// @openspec backend/auth/first-admin#named-and-nobody-is-an-admin
// @openspec backend/auth/first-admin#someone-is-an-admin-already
func TestRun_SaysWhoTheFirstAdminsAre(t *testing.T) {
	cases := map[string]struct {
		admins []string // already, when the api starts
		named  string
		logged []string
	}{
		"nobody is one and two are named": {
			named: "ada pat",
			logged: []string{
				"INFO Made ada an admin: nobody was one yet, and OPENPLAN_FIRST_ADMIN_IDS names them.",
				"INFO Made pat an admin: nobody was one yet, and OPENPLAN_FIRST_ADMIN_IDS names them.",
			},
		},
		"nobody is one and nobody is named": {
			logged: []string{
				`WARN Nobody is an admin yet. Sign in to openplan, open "I run the server openplan is on" on the page you get, and paste the line it shows into a terminal.`,
			},
		},
		"someone is one and another is named": {
			admins: []string{"ada"}, named: "ada pat",
			logged: []string{
				`INFO OPENPLAN_FIRST_ADMIN_IDS names pat, who isn't an admin. The setting is ignored because openplan already has an admin. To make them an admin, use the Access page, or run "openplan-api make-admin pat" inside the api container.`,
			},
		},
		"everyone named is one":              {admins: []string{"ada", "pat"}, named: "ada pat"},
		"someone is one and nobody is named": {admins: []string{"ada"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
			require.NoError(t, err)
			for _, sub := range tc.admins {
				give(t, auth, sub, authorization.Platform, authorization.RelationAdmin)
			}
			logged := captureLog(t)
			deps := startOver(auth, oldInstall{Store: apptest.NewStore()})
			deps.dialTemporal = func(context.Context, temporal.Config) (client.Client, error) { return nil, errFarEnough }

			err = runWithDependencies(t.Context(), developmentEnv.with("OPENPLAN_FIRST_ADMIN_IDS", tc.named), "v9.8.7", deps)

			require.ErrorIs(t, err, errFarEnough)
			assert.Equal(t, tc.logged, logged())
		})
	}
}

// @openspec backend/auth/first-admin#it-cant-be-saved
func TestRun_StopsWhenTheFirstAdminsCannotBeSaved(t *testing.T) {
	auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
	require.NoError(t, err)
	store := apptest.NewStore()
	store.RefuseAudit = errors.New("disk full")
	deps := startOver(auth, oldInstall{Store: store})
	deps.dialTemporal = func(context.Context, temporal.Config) (client.Client, error) { return nil, errFarEnough }

	err = runWithDependencies(t.Context(), developmentEnv.with("OPENPLAN_FIRST_ADMIN_IDS", "ada"), "v9.8.7", deps)

	require.ErrorIs(t, err, store.RefuseAudit)
	assert.NotErrorIs(t, err, errFarEnough)
}

// @openspec backend/auth/first-admin#something-that-cant-be-an-id
func TestRun_StopsBeforeTheDatabaseWhereAFirstAdminCannotBeAnID(t *testing.T) {
	deps := startOver(nil, oldInstall{Store: apptest.NewStore()})
	deps.newPostgresPool = func(context.Context, string) (postgresPool, error) { return nil, errFarEnough }

	err := runWithDependencies(t.Context(), developmentEnv.with("OPENPLAN_FIRST_ADMIN_IDS", "CiQ3YzRi ada@example.com"), "v9.8.7", deps)

	require.ErrorContains(t, err, `OPENPLAN_FIRST_ADMIN_IDS has "ada@example.com"`)
}

// The upgrade stops before anything changes, so the version from before can
// still run with root in charge.
// @openspec backend/auth/first-admin#the-setting-that-named-root
func TestRun_StopsBeforeTheDatabaseWhereRootIsStillSet(t *testing.T) {
	deps := startOver(nil, oldInstall{Store: apptest.NewStore()})
	opened := false
	deps.newPostgresPool = func(context.Context, string) (postgresPool, error) { opened = true; return noPostgres{}, nil }

	err := runWithDependencies(t.Context(), developmentEnv.with("OPENPLAN_ROOT_SUBJECT", "CiQ3YzRi"), "v9.8.7", deps)

	require.ErrorContains(t, err, "OPENPLAN_ROOT_SUBJECT is no longer used")
	assert.False(t, opened)
}

// captureLog collects the log of the api, as "LEVEL message", until the test
// ends.
func captureLog(t *testing.T) (lines func() []string) {
	t.Helper()
	var buffer bytes.Buffer
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.SetDefault(newLogger(&buffer, production))
	return func() []string {
		var lines []string
		for entry := range strings.Lines(buffer.String()) {
			var line struct{ Level, Msg string }
			require.NoError(t, json.Unmarshal([]byte(entry), &line))
			lines = append(lines, line.Level+" "+line.Msg)
		}
		return lines
	}
}

var errFarEnough = errors.New("started as far as this test goes")

func give(t *testing.T, auth *authorization.Authorization, sub string, object authorization.Object, role authorization.Relation) {
	t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(t, err)
	grant, err := authorization.NewGrant(subject, object, role)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(t.Context(), grant))
}

type env map[string]string

func (e env) get(name string) string { return e[name] }

// with is e's getenv with one setting changed.
func (e env) with(name, value string) func(string) string {
	return func(asked string) string {
		if asked == name {
			return value
		}
		return e[asked]
	}
}

// developmentEnv is the least an api starts with.
var developmentEnv = env{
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
	"SESSION_ENCRYPTION_KEY": strings.Repeat("ab", 32),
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
	*apptest.Store
	unasked
}

// unasked is what a start needs the store to have and never calls.
type unasked struct {
	appRepositories
	authentication.SessionStore
}

func (oldInstall) ListStacks(context.Context, domain.TenantID, []domain.StackID) ([]domain.Stack, error) {
	return []domain.Stack{{ID: "stack-1"}}, nil
}
