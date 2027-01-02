package config_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"maps"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/config"
	"github.com/vishu42/openplan/internal/logging"
)

// env is a process environment as the loaders read it: an absent name and
// an empty value look the same through getenv, as they do through os.Getenv.
type env map[string]string

func (e env) getenv(name string) string { return e[name] }

// with returns a copy of e with name set to value; "" unsets it.
func (e env) with(name, value string) env {
	copied := maps.Clone(e)
	copied[name] = value
	return copied
}

// developmentAPIEnv is the api's required settings, with the values
// .env.example gives them (published keys and passwords included), and every
// optional setting unset so it takes its default.
func developmentAPIEnv() env {
	return env{
		"OPENPLAN_ENVIRONMENT":      "development",
		"POSTGRES_URL":              "postgres://openplan:openplan@localhost:55432/openplan?sslmode=disable",
		"TEMPORAL_ADDRESS":          "localhost:7233",
		"VALKEY_URL":                "redis://api:api-local-only@localhost:56379/0",
		"CREDENTIAL_ENCRYPTION_KEY": "717cb4d0fd1db07a30442806c2987599580f6d7c6e63b9bddf509bc183a086d3",
		"OIDC_ISSUER_URL":           "http://dex.localhost:5556/dex",
		"OPENPLAN_PUBLIC_URL":       "http://localhost:5173",
		"OIDC_CLIENT_ID":            "openplan-api",
		"OIDC_CLIENT_SECRET":        "openplan-api-local-only",
		"SESSION_ENCRYPTION_KEY":    "b6f1d2c4a8e0937516243b8c5d7e9f0a1b2c3d4e5f60718293a4b5c6d7e8f9a0",
	}
}

// Fresh keys: valid 32-byte hex, and neither is a published one.
const (
	freshSessionKey    = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	freshCredentialKey = "202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f"
)

// productionAPIEnv is a production install that passes every production
// check: HTTPS URLs, and no key or password from the repository. Its
// artifacts are in S3, which the chart requires.
func productionAPIEnv() env {
	return developmentAPIEnv().
		with("OPENPLAN_ENVIRONMENT", "production").
		with("POSTGRES_URL", "postgres://openplan:a-fresh-db-password@db.example.com:5432/openplan").
		with("OIDC_CLIENT_SECRET", "a-fresh-client-secret").
		with("OIDC_ISSUER_URL", "https://id.example.com/dex").
		with("OPENPLAN_PUBLIC_URL", "https://openplan.example.com").
		with("SESSION_ENCRYPTION_KEY", freshSessionKey).
		with("CREDENTIAL_ENCRYPTION_KEY", freshCredentialKey).
		with("VALKEY_URL", "rediss://api:a-fresh-password@valkey.example.com:6379/0").
		with("ARTIFACT_STORE_KIND", "s3").
		with("S3_BUCKET", "openplan-artifacts").
		with("S3_REGION", "eu-west-1").
		with("S3_ACCESS_KEY_ID", "AKIAEXAMPLE").
		with("S3_SECRET_ACCESS_KEY", "a-fresh-secret-key")
}

// executorEnv is the least an executor starts with.
func executorEnv() env {
	return env{
		"TEMPORAL_ADDRESS": "localhost:7233",
		"VALKEY_URL":       "redis://executor:executor-local-only@localhost:56379/0",
	}
}

// assertRefused checks the refusal is an ErrInvalidConfig, which is what
// callers match on, and that it names what is wrong.
func assertRefused(t *testing.T, err error, message string) {
	t.Helper()
	require.ErrorIs(t, err, config.ErrInvalidConfig)
	assert.ErrorContains(t, err, message)
}

// rsaPrivateKeyPEM is a PKCS#1 key as GitHub issues them. 1024 bits is the
// smallest Go's x509 parses; the size is irrelevant to the config.
func rsaPrivateKeyPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

// The example's keys and Valkey password are the published ones; outside
// production they must still load, or the example stack would not start.
func TestLoadAPIConfigLoadsTheDevelopmentExample(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().getenv)

	require.NoError(t, err)
	assert.Equal(t, config.EnvironmentDevelopment, cfg.Environment)
	assert.Equal(t, "postgres://openplan:openplan@localhost:55432/openplan?sslmode=disable", cfg.PostgresURL)
	assert.Equal(t, "localhost:7233", cfg.TemporalAddress)
	assert.Equal(t, "redis://api:api-local-only@localhost:56379/0", cfg.ValkeyURL)
	assert.Equal(t, "openplan-api", cfg.Security.OIDC.ClientID)
	assert.Equal(t, "openplan-api-local-only", cfg.Security.OIDC.ClientSecret.Value())
	assert.Equal(t, "http://dex.localhost:5556/dex", cfg.Security.OIDC.IssuerURL.String())
}

// The defaults are spelled out rather than taken from the constants, so a
// changed default shows up here as a failing test.
// @openspec backend/auth/sign-in-and-sessions#left-idle
// @openspec backend/auth/sign-in-and-sessions#in-use-all-day
func TestLoadAPIConfigAppliesDefaultsToUnsetOptionalSettings(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().getenv)

	require.NoError(t, err)
	assert.Equal(t, ":8081", cfg.HTTPAddress)
	assert.Equal(t, "", cfg.MetricsAddress, "metrics are off unless asked for")
	assert.Equal(t, 45*time.Minute, cfg.TerraformTimeout)
	assert.Equal(t, 8*time.Hour, cfg.Security.SessionAbsoluteTTL)
	assert.Equal(t, time.Hour, cfg.Security.SessionIdleTTL)
	assert.Equal(t, "openplan", cfg.Security.OpenFGA.StoreName)
	assert.Equal(t, config.ArtifactStoreFilesystem, cfg.ArtifactStore.Kind)
	assert.Equal(t, "/var/lib/openplan/artifacts", cfg.ArtifactStore.FilesystemRoot)
	assert.False(t, cfg.GitHubApp.Enabled())
}

func TestLoadAPIConfigLetsAnOptionalSettingOverrideItsDefault(t *testing.T) {
	cases := []struct {
		name, value string
		field       func(config.APIConfig) string
	}{
		{"HTTP_ADDRESS", ":9090", func(cfg config.APIConfig) string { return cfg.HTTPAddress }},
		{"OPENPLAN_METRICS_ADDRESS", "127.0.0.1:9464", func(cfg config.APIConfig) string { return cfg.MetricsAddress }},
		{"TEMPORAL_NAMESPACE", "openplan-prod", func(cfg config.APIConfig) string { return cfg.TemporalNamespace }},
		{"ARTIFACT_STORE_FILESYSTEM_ROOT", "/srv/openplan/artifacts", func(cfg config.APIConfig) string { return cfg.ArtifactStore.FilesystemRoot }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, tc.value).getenv)

			require.NoError(t, err)
			assert.Equal(t, tc.value, tc.field(cfg))
		})
	}
}

// An address that isn't host:port is refused by name at startup, not found out
// from the listener's error after everything before it has started.
// @openspec backend/operations/metrics#not-an-address
func TestLoadAPIConfigRefusesAnAddressThatIsNotHostPort(t *testing.T) {
	for _, name := range []string{"HTTP_ADDRESS", "OPENPLAN_METRICS_ADDRESS"} {
		for _, value := range []string{"9464", "localhost", "http://localhost:9464"} {
			t.Run(name+"="+value, func(t *testing.T) {
				_, err := config.LoadAPIConfig(developmentAPIEnv().with(name, value).getenv)

				assertRefused(t, err, name+" must be an address to listen on")
			})
		}
	}
}

func TestLoadAPIConfigServesTheDefaultTenant(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().getenv)

	require.NoError(t, err)
	assert.EqualValues(t, "default", cfg.Security.TenantID)
}

func TestLoadAPIConfigTreatsAnEmptyEnvironmentAsDevelopment(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_ENVIRONMENT", "").getenv)

	require.NoError(t, err)
	assert.Equal(t, config.EnvironmentDevelopment, cfg.Environment)
}

func TestLoadAPIConfigTrimsWhitespaceAroundTheEnvironment(t *testing.T) {
	cfg, err := config.LoadAPIConfig(productionAPIEnv().with("OPENPLAN_ENVIRONMENT", " production ").getenv)

	require.NoError(t, err)
	assert.Equal(t, config.EnvironmentProduction, cfg.Environment)
}

// An unknown mode must stop startup: falling back to development would
// switch off every production check on a typo.
func TestLoadAPIConfigRefusesAnUnknownEnvironment(t *testing.T) {
	for _, value := range []string{"staging", "prod", "Production"} {
		t.Run(value, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_ENVIRONMENT", value).getenv)

			assertRefused(t, err, "OPENPLAN_ENVIRONMENT must be development or production")
		})
	}
}

func TestLoadAPIConfigRefusesAMissingRequiredSetting(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{"POSTGRES_URL", "POSTGRES_URL is required"},
		{"TEMPORAL_ADDRESS", "TEMPORAL_ADDRESS is required"},
		{"VALKEY_URL", "VALKEY_URL is required"},
		{"OIDC_ISSUER_URL", "OIDC_ISSUER_URL is required"},
		{"OIDC_CLIENT_ID", "OIDC_CLIENT_ID is required"},
		{"OIDC_CLIENT_SECRET", "OIDC_CLIENT_SECRET is required"},
		{"OPENPLAN_PUBLIC_URL", "OPENPLAN_PUBLIC_URL is required"},
		{"SESSION_ENCRYPTION_KEY", "SESSION_ENCRYPTION_KEY is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, "").getenv)

			assertRefused(t, err, tc.message)
		})
	}
}

// Values are trimmed, so a setting holding only whitespace is as missing as
// an unset one rather than a one-space identifier.
func TestLoadAPIConfigRefusesAWhitespaceOnlyRequiredSetting(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{"POSTGRES_URL", "POSTGRES_URL is required"},
		{"OIDC_CLIENT_ID", "OIDC_CLIENT_ID is required"},
		{"OIDC_CLIENT_SECRET", "OIDC_CLIENT_SECRET is required"},
		{"SESSION_ENCRYPTION_KEY", "SESSION_ENCRYPTION_KEY is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, " \t ").getenv)

			assertRefused(t, err, tc.message)
		})
	}
}

func TestLoadAPIConfigReadsTheTerraformTimeout(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_TERRAFORM_TIMEOUT", "1h30m").getenv)

	require.NoError(t, err)
	assert.Equal(t, 90*time.Minute, cfg.TerraformTimeout)
}

func TestLoadAPIConfigPollsTemplatesEveryFiveMinutesByDefault(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().getenv)

	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, cfg.TemplatePollInterval)
}

func TestLoadAPIConfigReadsTheTemplatePollInterval(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_TEMPLATE_POLL_INTERVAL", "90s").getenv)

	require.NoError(t, err)
	assert.Equal(t, 90*time.Second, cfg.TemplatePollInterval)
}

func TestLoadAPIConfigReadsAZeroTemplatePollIntervalAsOff(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_TEMPLATE_POLL_INTERVAL", "0").getenv)

	require.NoError(t, err)
	assert.Zero(t, cfg.TemplatePollInterval)
}

func TestLoadAPIConfigRefusesATemplatePollIntervalThatIsNotOffOrAMinute(t *testing.T) {
	// Polling every few seconds would ask GitHub about every repository that
	// often; a typo should fail startup, not hammer it.
	for _, value := range []string{"30s", "-5m", "soon"} {
		_, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_TEMPLATE_POLL_INTERVAL", value).getenv)

		assert.ErrorContains(t, err, "OPENPLAN_TEMPLATE_POLL_INTERVAL must be 0 (off) or at least 1m", value)
	}
}

// docs/operations.md, "Logs": JSON in production, text anywhere else.
func TestLoadLogOptionsIsJSONInProduction(t *testing.T) {
	options := config.LoadLogOptions(env{"OPENPLAN_ENVIRONMENT": "production"}.getenv)

	assert.True(t, options.JSON)
}

func TestLoadLogOptionsIsTextWithNoEnvironmentSet(t *testing.T) {
	options := config.LoadLogOptions(env{}.getenv)

	assert.Equal(t, logging.Options{}, options)
}

// It runs before the config is loaded, so it cannot refuse an environment;
// LoadAPIConfig and LoadExecutorConfig do, straight after.
func TestLoadLogOptionsIsTextForAnEnvironmentItCannotRead(t *testing.T) {
	options := config.LoadLogOptions(env{"OPENPLAN_ENVIRONMENT": "staging"}.getenv)

	assert.False(t, options.JSON)
}

func TestLoadLogOptionsReadsDebugAsABoolean(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{" yes ", true},
		{"y", true},
		{"on", true},
		{"false", false},
		{"enabled", false},
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			options := config.LoadLogOptions(env{"OPENPLAN_DEBUG": tc.value}.getenv)

			assert.Equal(t, tc.want, options.Debug)
		})
	}
}

// CREDENTIAL_ENCRYPTION_KEY may be unset: credential encryption is then
// unavailable, not misconfigured.
func TestLoadAPIConfigAcceptsAnUnsetCredentialKey(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("CREDENTIAL_ENCRYPTION_KEY", "").getenv)

	require.NoError(t, err)
	assert.True(t, cfg.CredentialEncryptionKey.Empty())
}

// A key that is present must build a cipher at startup, not at first use.
// Neither value is 32-byte base64, 32-byte hex or 32 characters long: the
// second is a 15-byte key in hex.
func TestLoadAPIConfigRefusesAMalformedEncryptionKey(t *testing.T) {
	cases := []struct {
		name, value string
	}{
		{"SESSION_ENCRYPTION_KEY", "too-short"},
		{"SESSION_ENCRYPTION_KEY", "000102030405060708090a0b0c0d0e"},
		{"CREDENTIAL_ENCRYPTION_KEY", "too-short"},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/"+tc.value, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.name+" must be a 32-byte raw, base64, or hex key")
		})
	}
}

func TestLoadAPIConfigReadsAGitHubApp(t *testing.T) {
	privateKey := rsaPrivateKeyPEM(t)

	cfg, err := config.LoadAPIConfig(developmentAPIEnv().
		with("GITHUB_APP_ID", "123456").
		with("GITHUB_APP_PRIVATE_KEY", privateKey).getenv)

	require.NoError(t, err)
	assert.True(t, cfg.GitHubApp.Enabled())
	assert.Equal(t, "123456", cfg.GitHubApp.AppID)
}

// Exactly one of the pair set is always a mistake, and one that would
// otherwise surface later as an unexplained authentication failure.
func TestLoadAPIConfigRefusesHalfAGitHubApp(t *testing.T) {
	t.Run("id without key", func(t *testing.T) {
		_, err := config.LoadAPIConfig(developmentAPIEnv().with("GITHUB_APP_ID", "123456").getenv)

		assertRefused(t, err, "GITHUB_APP_PRIVATE_KEY is required when GITHUB_APP_ID is set")
	})
	t.Run("key without id", func(t *testing.T) {
		_, err := config.LoadAPIConfig(developmentAPIEnv().with("GITHUB_APP_PRIVATE_KEY", rsaPrivateKeyPEM(t)).getenv)

		assertRefused(t, err, "GITHUB_APP_ID is required when GITHUB_APP_PRIVATE_KEY is set")
	})
}

func TestLoadAPIConfigRefusesANonNumericGitHubAppID(t *testing.T) {
	_, err := config.LoadAPIConfig(developmentAPIEnv().
		with("GITHUB_APP_ID", "openplan-app").
		with("GITHUB_APP_PRIVATE_KEY", rsaPrivateKeyPEM(t)).getenv)

	assertRefused(t, err, "GITHUB_APP_ID must be the App's numeric id")
}

func TestLoadAPIConfigRefusesAGitHubAppKeyThatIsNotAnRSAKey(t *testing.T) {
	_, err := config.LoadAPIConfig(developmentAPIEnv().
		with("GITHUB_APP_ID", "123456").
		with("GITHUB_APP_PRIVATE_KEY", "not-a-key").getenv)

	assertRefused(t, err, "GITHUB_APP_PRIVATE_KEY must be an RSA private key")
}

func s3Env() env {
	return developmentAPIEnv().
		with("ARTIFACT_STORE_KIND", "s3").
		with("S3_BUCKET", "openplan-artifacts").
		with("S3_REGION", "eu-west-1").
		with("S3_ACCESS_KEY_ID", "AKIAEXAMPLE").
		with("S3_SECRET_ACCESS_KEY", "secret-example")
}

func TestLoadAPIConfigReadsAnS3ArtifactStore(t *testing.T) {
	cfg, err := config.LoadAPIConfig(s3Env().
		with("S3_ENDPOINT", "http://minio:9000").
		with("S3_FORCE_PATH_STYLE", "true").getenv)

	require.NoError(t, err)
	assert.Equal(t, config.ArtifactStoreConfig{
		Kind:           config.ArtifactStoreS3,
		FilesystemRoot: "/var/lib/openplan/artifacts",
		S3: config.S3Config{
			Bucket:          "openplan-artifacts",
			Region:          "eu-west-1",
			Endpoint:        "http://minio:9000",
			AccessKeyID:     config.NewSecret("AKIAEXAMPLE"),
			SecretAccessKey: config.NewSecret("secret-example"),
			ForcePathStyle:  true,
		},
	}, cfg.ArtifactStore)
}

// The S3 keys must not reach a log that formats the config, as the other
// secrets don't (issue #47).
func TestS3ArtifactStoreFormatsWithoutItsKeys(t *testing.T) {
	cfg, err := config.LoadAPIConfig(s3Env().getenv)
	require.NoError(t, err)

	for _, verb := range []string{"%v", "%+v", "%#v"} {
		t.Run(verb, func(t *testing.T) {
			formatted := fmt.Sprintf(verb, cfg.ArtifactStore)

			assert.NotContains(t, formatted, "AKIAEXAMPLE")
			assert.NotContains(t, formatted, "secret-example")
			assert.Contains(t, formatted, "[REDACTED]")
		})
	}
}

func TestLoadAPIConfigRefusesAnS3ArtifactStoreMissingASetting(t *testing.T) {
	for _, name := range []string{"S3_BUCKET", "S3_REGION", "S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY"} {
		t.Run(name, func(t *testing.T) {
			_, err := config.LoadAPIConfig(s3Env().with(name, "").getenv)

			assertRefused(t, err, name+" is required")
		})
	}
}

func TestLoadAPIConfigRefusesAnUnknownArtifactStoreKind(t *testing.T) {
	_, err := config.LoadAPIConfig(developmentAPIEnv().with("ARTIFACT_STORE_KIND", "gcs").getenv)

	assertRefused(t, err, "ARTIFACT_STORE_KIND must be filesystem or s3")
}

// The defaults are spelled out rather than taken from the constants, so a
// changed default shows up here as a failing test.
func TestLoadExecutorConfigAppliesDefaultsToUnsetOptionalSettings(t *testing.T) {
	cfg, err := config.LoadExecutorConfig(executorEnv().getenv)

	require.NoError(t, err)
	assert.Equal(t, config.ExecutorConfig{
		TemporalAddress: "localhost:7233",
		RunRoot:         "/var/lib/openplan/runs",
		ArtifactStore: config.ArtifactStoreConfig{
			Kind:           config.ArtifactStoreFilesystem,
			FilesystemRoot: "/var/lib/openplan/artifacts",
		},
		ValkeyURL:   "redis://executor:executor-local-only@localhost:56379/0",
		MaxSessions: 20,
		Sandbox: config.SandboxConfig{
			Runsc:     "/usr/local/bin/runsc",
			Root:      "/var/lib/openplan/sandboxes",
			MemoryMiB: 2048,
			CPUs:      2,
			Pids:      1024,
			Subnet:    netip.MustParsePrefix("10.237.0.0/24"),
		},
	}, cfg)
}

// EXECUTOR_SANDBOX_ROOT among them: it must be ephemeral, so a setting
// read and then ignored would silently put sandbox state on the default path.
func TestLoadExecutorConfigLetsAnOptionalSettingOverrideItsDefault(t *testing.T) {
	cases := []struct {
		name, value string
		field       func(config.ExecutorConfig) string
	}{
		{"TEMPORAL_NAMESPACE", "openplan-prod", func(cfg config.ExecutorConfig) string { return cfg.TemporalNamespace }},
		{"EXECUTOR_RUN_ROOT", "/run/openplan/runs", func(cfg config.ExecutorConfig) string { return cfg.RunRoot }},
		{"EXECUTOR_SANDBOX_RUNSC", "/opt/gvisor/runsc", func(cfg config.ExecutorConfig) string { return cfg.Sandbox.Runsc }},
		{"EXECUTOR_SANDBOX_ROOT", "/run/openplan/sandboxes", func(cfg config.ExecutorConfig) string { return cfg.Sandbox.Root }},
		{"ARTIFACT_STORE_FILESYSTEM_ROOT", "/srv/openplan/artifacts", func(cfg config.ExecutorConfig) string { return cfg.ArtifactStore.FilesystemRoot }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := config.LoadExecutorConfig(executorEnv().with(tc.name, tc.value).getenv)

			require.NoError(t, err)
			assert.Equal(t, tc.value, tc.field(cfg))
		})
	}
}

func TestLoadExecutorConfigRefusesAMissingRequiredSetting(t *testing.T) {
	for _, name := range []string{"TEMPORAL_ADDRESS", "VALKEY_URL"} {
		t.Run(name, func(t *testing.T) {
			_, err := config.LoadExecutorConfig(executorEnv().with(name, "").getenv)

			assertRefused(t, err, name+" is required")
		})
	}
}

// As on the api: falling back to development on a typo would switch off the
// production checks.
func TestLoadExecutorConfigRefusesAnUnknownEnvironment(t *testing.T) {
	_, err := config.LoadExecutorConfig(executorEnv().with("OPENPLAN_ENVIRONMENT", "prod").getenv)

	assertRefused(t, err, "OPENPLAN_ENVIRONMENT must be development or production")
}

func TestLoadExecutorConfigRefusesAnUnknownArtifactStoreKind(t *testing.T) {
	_, err := config.LoadExecutorConfig(executorEnv().with("ARTIFACT_STORE_KIND", "gcs").getenv)

	assertRefused(t, err, "ARTIFACT_STORE_KIND must be filesystem or s3")
}

func TestLoadExecutorConfigReadsTheSandboxLimits(t *testing.T) {
	cfg, err := config.LoadExecutorConfig(executorEnv().
		with("EXECUTOR_SANDBOX_MEMORY_MIB", "4096").
		with("EXECUTOR_SANDBOX_CPUS", "4").
		with("EXECUTOR_SANDBOX_PIDS", "512").getenv)

	require.NoError(t, err)
	assert.Equal(t, int64(4096), cfg.Sandbox.MemoryMiB)
	assert.Equal(t, int64(4), cfg.Sandbox.CPUs)
	assert.Equal(t, int64(512), cfg.Sandbox.Pids)
}

func TestLoadExecutorConfigReadsTheWorkspaceSize(t *testing.T) {
	cfg, err := config.LoadExecutorConfig(executorEnv().with("EXECUTOR_WORKSPACE_MIB", "4096").getenv)

	require.NoError(t, err)
	assert.Equal(t, int64(4096), cfg.WorkspaceMiB)
}

// Written out, 0 is what unset means: workspaces have no size of their own.
func TestLoadExecutorConfigTakesAWorkspaceSizeOfZeroAsOff(t *testing.T) {
	cfg, err := config.LoadExecutorConfig(executorEnv().with("EXECUTOR_WORKSPACE_MIB", "0").getenv)

	require.NoError(t, err)
	assert.Zero(t, cfg.WorkspaceMiB)
}

// Read as off, a mistyped size would leave an operator who asked for the
// limit without one, and nothing saying so.
func TestLoadExecutorConfigRefusesAWorkspaceSizeThatIsNoSize(t *testing.T) {
	for _, value := range []string{"-1", "2Gi"} {
		t.Run(value, func(t *testing.T) {
			_, err := config.LoadExecutorConfig(executorEnv().with("EXECUTOR_WORKSPACE_MIB", value).getenv)

			assertRefused(t, err, `EXECUTOR_WORKSPACE_MIB must be 0 (off) or a positive integer, got "`+value+`"`)
		})
	}
}

// Each count must be a whole number of at least one; the refusal quotes the
// value so the operator sees what was read.
// The full set of values runs against one setting; each other count gets one
// row to show it goes through the same check.
func TestLoadExecutorConfigRefusesACountThatIsNotAPositiveInteger(t *testing.T) {
	cases := []struct {
		name, value string
	}{
		{"EXECUTOR_MAX_SESSIONS", "0"},
		{"EXECUTOR_MAX_SESSIONS", "-2"},
		{"EXECUTOR_MAX_SESSIONS", "1.5"},
		{"EXECUTOR_MAX_SESSIONS", "lots"},
		{"EXECUTOR_SANDBOX_MEMORY_MIB", "0"},
		{"EXECUTOR_SANDBOX_CPUS", "0"},
		{"EXECUTOR_SANDBOX_PIDS", "0"},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/"+tc.value, func(t *testing.T) {
			_, err := config.LoadExecutorConfig(executorEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.name+` must be a positive integer, got "`+tc.value+`"`)
		})
	}
}

// The sandboxes' addresses are the subnet's own, so a host address in the
// setting is masked to the network it names.
func TestLoadExecutorConfigMasksTheSandboxSubnet(t *testing.T) {
	cfg, err := config.LoadExecutorConfig(executorEnv().with("EXECUTOR_SANDBOX_SUBNET", "10.1.2.3/24").getenv)

	require.NoError(t, err)
	assert.Equal(t, netip.MustParsePrefix("10.1.2.0/24"), cfg.Sandbox.Subnet)
}

func TestLoadExecutorConfigRefusesASandboxSubnetThatIsNotIPv4SlashTwentyNineOrLarger(t *testing.T) {
	for _, value := range []string{"not-a-subnet", "10.237.0.0", "fd00::/64", "10.237.0.0/30"} {
		t.Run(value, func(t *testing.T) {
			_, err := config.LoadExecutorConfig(executorEnv().with("EXECUTOR_SANDBOX_SUBNET", value).getenv)

			assertRefused(t, err, "EXECUTOR_SANDBOX_SUBNET must be an IPv4 subnet of /29 or larger")
		})
	}
}

// Every running sandbox holds one address, and every session can be running
// one, so the subnet must address at least EXECUTOR_MAX_SESSIONS sandboxes.
// A /29 has 8 addresses; the network, the gateway and broadcast leave 5.
// A /24 has 256, leaving 253.
func TestLoadExecutorConfigAcceptsASubnetWithAnAddressForEverySession(t *testing.T) {
	cases := []struct {
		subnet, maxSessions string
	}{
		{"10.237.0.0/29", "5"},
		{"10.237.0.0/24", "253"},
	}
	for _, tc := range cases {
		t.Run(tc.subnet+" for "+tc.maxSessions, func(t *testing.T) {
			_, err := config.LoadExecutorConfig(executorEnv().
				with("EXECUTOR_SANDBOX_SUBNET", tc.subnet).
				with("EXECUTOR_MAX_SESSIONS", tc.maxSessions).getenv)

			require.NoError(t, err)
		})
	}
}

// One session past the subnet's addresses would fail activities once the
// addresses ran out, so the executor refuses its config instead.
func TestLoadExecutorConfigRefusesASubnetTooSmallForMaxSessions(t *testing.T) {
	cases := []struct {
		subnet, maxSessions, message string
	}{
		{"10.237.0.0/29", "6", "EXECUTOR_SANDBOX_SUBNET 10.237.0.0/29 holds 5 sandbox addresses, fewer than EXECUTOR_MAX_SESSIONS (6)"},
		{"10.237.0.0/24", "254", "EXECUTOR_SANDBOX_SUBNET 10.237.0.0/24 holds 253 sandbox addresses, fewer than EXECUTOR_MAX_SESSIONS (254)"},
		// The default 20 sessions do not fit a /28 (16 - 3 = 13).
		{"10.237.0.0/28", "", "EXECUTOR_SANDBOX_SUBNET 10.237.0.0/28 holds 13 sandbox addresses, fewer than EXECUTOR_MAX_SESSIONS (20)"},
	}
	for _, tc := range cases {
		t.Run(tc.subnet+" for "+tc.maxSessions, func(t *testing.T) {
			_, err := config.LoadExecutorConfig(executorEnv().
				with("EXECUTOR_SANDBOX_SUBNET", tc.subnet).
				with("EXECUTOR_MAX_SESSIONS", tc.maxSessions).getenv)

			assertRefused(t, err, tc.message)
		})
	}
}

// Two workspaces of 2048 MiB need 4096 MiB: they fit in 4096, exactly.
func TestEveryWorkspaceFullAtOnceFitsInTheExecutorsMemory(t *testing.T) {
	cfg := config.ExecutorConfig{MaxSessions: 2, WorkspaceMiB: 2048}

	err := cfg.CheckWorkspacesFit(4096)

	assert.NoError(t, err)
}

// One MiB short: a workspace is held in memory, so the runs filling theirs
// at once would run the executor out of memory before any reached its quota.
func TestWorkspacesThatOutgrowTheExecutorsMemoryAreRefused(t *testing.T) {
	cfg := config.ExecutorConfig{MaxSessions: 2, WorkspaceMiB: 2048}

	err := cfg.CheckWorkspacesFit(4095)

	assertRefused(t, err, "EXECUTOR_MAX_SESSIONS (2) workspaces of EXECUTOR_WORKSPACE_MIB (2048 MiB) don't fit in the 4095 MiB of memory this executor has")
}
