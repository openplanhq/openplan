package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/config"
)

// The example keys .env.example and both compose files ship, as they ship
// them (hex), and the same 32 bytes in the other encodings a key is accepted
// in. The padded base64 forms are those 32 bytes in standard base64, as
// `xxd -r -p | base64` prints them; the base64 forms drop the trailing "=".
const (
	publishedCredentialKeyHex          = "717cb4d0fd1db07a30442806c2987599580f6d7c6e63b9bddf509bc183a086d3"
	publishedCredentialKeyUpperHex     = "717CB4D0FD1DB07A30442806C2987599580F6D7C6E63B9BDDF509BC183A086D3"
	publishedCredentialKeyBase64       = "cXy00P0dsHowRCgGwph1mVgPbXxuY7m931CbwYOghtM"
	publishedCredentialKeyPaddedBase64 = "cXy00P0dsHowRCgGwph1mVgPbXxuY7m931CbwYOghtM="

	publishedSessionKeyHex          = "b6f1d2c4a8e0937516243b8c5d7e9f0a1b2c3d4e5f60718293a4b5c6d7e8f9a0"
	publishedSessionKeyUpperHex     = "B6F1D2C4A8E0937516243B8C5D7E9F0A1B2C3D4E5F60718293A4B5C6D7E8F9A0"
	publishedSessionKeyBase64       = "tvHSxKjgk3UWJDuMXX6fChssPU5fYHGCk6S1xtfo+aA"
	publishedSessionKeyPaddedBase64 = "tvHSxKjgk3UWJDuMXX6fChssPU5fYHGCk6S1xtfo+aA="
)

// Anyone can read the published keys, so in production they seal nothing.
// Keys compare as bytes: writing one in another encoding does not get it
// past, and neither does swapping the two between variables.
func TestLoadAPIConfigInProductionRefusesAPublishedEncryptionKey(t *testing.T) {
	cases := []struct {
		claim, name, value string
	}{
		{"session key as shipped", "SESSION_ENCRYPTION_KEY", publishedSessionKeyHex},
		{"session key in upper-case hex", "SESSION_ENCRYPTION_KEY", publishedSessionKeyUpperHex},
		{"session key in base64", "SESSION_ENCRYPTION_KEY", publishedSessionKeyBase64},
		{"session key in padded base64", "SESSION_ENCRYPTION_KEY", publishedSessionKeyPaddedBase64},
		{"credential key as the session key", "SESSION_ENCRYPTION_KEY", publishedCredentialKeyHex},
		{"credential key as shipped", "CREDENTIAL_ENCRYPTION_KEY", publishedCredentialKeyHex},
		{"credential key in upper-case hex", "CREDENTIAL_ENCRYPTION_KEY", publishedCredentialKeyUpperHex},
		{"credential key in base64", "CREDENTIAL_ENCRYPTION_KEY", publishedCredentialKeyBase64},
		{"credential key in padded base64", "CREDENTIAL_ENCRYPTION_KEY", publishedCredentialKeyPaddedBase64},
		{"session key as the credential key", "CREDENTIAL_ENCRYPTION_KEY", publishedSessionKeyBase64},
	}
	for _, tc := range cases {
		t.Run(tc.claim, func(t *testing.T) {
			_, err := config.LoadAPIConfig(productionAPIEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.name+" is an example key published in the openplan repository")
		})
	}
}

// The example stack has to start without setup, so outside production the
// published keys and passwords are accepted.
func TestLoadAPIConfigInDevelopmentAcceptsThePublishedKeysAndPasswords(t *testing.T) {
	cfg, err := config.LoadAPIConfig(s3Env().
		with("SESSION_ENCRYPTION_KEY", publishedSessionKeyBase64).
		with("CREDENTIAL_ENCRYPTION_KEY", publishedCredentialKeyHex).
		with("S3_SECRET_ACCESS_KEY", "openplan-secret").getenv)

	require.NoError(t, err)
	assert.Equal(t, publishedSessionKeyBase64, cfg.Security.SessionEncryptionKey.Value())
	assert.Equal(t, publishedCredentialKeyHex, cfg.CredentialEncryptionKey.Value())
	assert.Equal(t, "openplan-secret", cfg.ArtifactStore.S3.SecretAccessKey.Value())
}

// Every password the examples ship is public, in whichever setting it turns
// up: one published for Dex's database is as public as openplan's own, and
// the executor's Valkey password as public as the api's. The refusal never
// quotes the value, since a URL carries the password into the startup log.
//
// Where each comes from: openplan, dex-local-only and temporal are the
// Postgres passwords of .env.example, both compose files and
// deploy/release/init-databases.sh; api-local-only and executor-local-only
// are Valkey's; openplan-api-local-only is the OIDC client secret Dex
// registers; openplan-secret is MinIO's root password, which the example S3
// store signs in with.
func TestLoadAPIConfigInProductionRefusesAPublishedPassword(t *testing.T) {
	cases := []struct {
		claim, name, value, message string
	}{
		{"application database password", "POSTGRES_URL", "postgres://openplan:openplan@db.example.com:5432/openplan", "POSTGRES_URL signs in with"},
		{"Dex's database password", "POSTGRES_URL", "postgres://openplan:dex-local-only@db.example.com:5432/openplan", "POSTGRES_URL signs in with"},
		{"Temporal's database password", "POSTGRES_URL", "postgres://openplan:temporal@db.example.com:5432/openplan", "POSTGRES_URL signs in with"},
		{"Valkey api password", "VALKEY_URL", "rediss://api:api-local-only@valkey.example.com:6379/0", "VALKEY_URL signs in with"},
		{"Valkey executor password", "VALKEY_URL", "rediss://executor:executor-local-only@valkey.example.com:6379/0", "VALKEY_URL signs in with"},
		{"Valkey password without a user", "VALKEY_URL", "rediss://:api-local-only@valkey.example.com:6379/0", "VALKEY_URL signs in with"},
		{"OIDC client secret", "OIDC_CLIENT_SECRET", "openplan-api-local-only", "OIDC_CLIENT_SECRET is"},
		{"a database password as the client secret", "OIDC_CLIENT_SECRET", "dex-local-only", "OIDC_CLIENT_SECRET is"},
		{"MinIO root password", "S3_SECRET_ACCESS_KEY", "openplan-secret", "S3_SECRET_ACCESS_KEY is"},
	}
	for _, tc := range cases {
		t.Run(tc.claim, func(t *testing.T) {
			_, err := config.LoadAPIConfig(productionAPIEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.message+" an example password published in the openplan repository")
			assert.NotContains(t, err.Error(), tc.value)
		})
	}
}

// Only the passwords are public. The user names and the S3 access key ID the
// examples ship are identifiers, and the chart's Docker Desktop and Proxmox
// installs keep them (MinIO's root user openplan is their S3 access key ID)
// with fresh passwords.
func TestLoadAPIConfigInProductionAcceptsPublishedNamesWithFreshPasswords(t *testing.T) {
	_, err := config.LoadAPIConfig(productionAPIEnv().
		with("POSTGRES_URL", "postgres://openplan:a-fresh-db-password@db.example.com:5432/openplan").
		with("VALKEY_URL", "rediss://api:a-fresh-password@valkey.example.com:6379/0").
		with("OIDC_CLIENT_ID", "openplan-api").
		with("S3_ACCESS_KEY_ID", "openplan").getenv)

	require.NoError(t, err)
}

// The filesystem store never signs in to S3, so a published S3 key left over
// from .env.example protects nothing and must not stop the install.
func TestLoadAPIConfigInProductionIgnoresAnS3SecretKeyTheStoreDoesNotUse(t *testing.T) {
	_, err := config.LoadAPIConfig(productionAPIEnv().
		with("ARTIFACT_STORE_KIND", "filesystem").
		with("S3_SECRET_ACCESS_KEY", "openplan-secret").getenv)

	require.NoError(t, err)
}

// An install copied from the examples hears about every published value in
// one start, not one per restart.
func TestLoadAPIConfigInProductionNamesEveryPublishedValueAtOnce(t *testing.T) {
	_, err := config.LoadAPIConfig(productionAPIEnv().
		with("CREDENTIAL_ENCRYPTION_KEY", publishedCredentialKeyHex).
		with("OIDC_CLIENT_SECRET", "openplan-api-local-only").getenv)

	assertRefused(t, err, "CREDENTIAL_ENCRYPTION_KEY is an example key")
	assert.ErrorContains(t, err, "OIDC_CLIENT_SECRET is an example password")
}

// productionExecutorEnv is the executor of a production install that passes
// every production check: no password from the repository. Its artifacts
// are in S3, which the chart requires.
func productionExecutorEnv() env {
	return executorEnv().
		with("OPENPLAN_ENVIRONMENT", "production").
		with("VALKEY_URL", "rediss://executor:a-fresh-password@valkey.example.com:6379/0").
		with("ARTIFACT_STORE_KIND", "s3").
		with("S3_BUCKET", "openplan-artifacts").
		with("S3_REGION", "eu-west-1").
		with("S3_ACCESS_KEY_ID", "AKIAEXAMPLE").
		with("S3_SECRET_ACCESS_KEY", "a-fresh-secret-key")
}

// The executor holds two of the published passwords' settings: its Valkey
// user's, which the api never sees, and the S3 secret key. Production refuses
// them there as it does on the api, without quoting the value.
func TestLoadExecutorConfigInProductionRefusesAPublishedPassword(t *testing.T) {
	cases := []struct {
		claim, name, value, message string
	}{
		{"Valkey executor password", "VALKEY_URL", "rediss://executor:executor-local-only@valkey.example.com:6379/0", "VALKEY_URL signs in with"},
		{"Valkey api password", "VALKEY_URL", "rediss://executor:api-local-only@valkey.example.com:6379/0", "VALKEY_URL signs in with"},
		{"MinIO root password", "S3_SECRET_ACCESS_KEY", "openplan-secret", "S3_SECRET_ACCESS_KEY is"},
	}
	for _, tc := range cases {
		t.Run(tc.claim, func(t *testing.T) {
			_, err := config.LoadExecutorConfig(productionExecutorEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.message+" an example password published in the openplan repository")
			assert.NotContains(t, err.Error(), tc.value)
		})
	}
}

func TestLoadExecutorConfigInProductionAcceptsFreshPasswords(t *testing.T) {
	_, err := config.LoadExecutorConfig(productionExecutorEnv().getenv)

	require.NoError(t, err)
}
