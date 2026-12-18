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
// published keys are accepted.
func TestLoadAPIConfigInDevelopmentAcceptsThePublishedEncryptionKeys(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().
		with("SESSION_ENCRYPTION_KEY", publishedSessionKeyBase64).
		with("CREDENTIAL_ENCRYPTION_KEY", publishedCredentialKeyHex).getenv)

	require.NoError(t, err)
	assert.Equal(t, publishedSessionKeyBase64, cfg.Security.SessionEncryptionKey.Value())
	assert.Equal(t, publishedCredentialKeyHex, cfg.CredentialEncryptionKey.Value())
}

// Either published Valkey password is refused on the api: the executor's
// would be as public there as the api's own. The refusal must not quote the
// URL, which carries the password into the startup log.
func TestLoadAPIConfigInProductionRefusesAPublishedValkeyPassword(t *testing.T) {
	cases := []struct {
		claim, url, password string
	}{
		{"api password", "rediss://api:api-local-only@valkey.example.com:6379/0", "api-local-only"},
		{"executor password", "rediss://executor:executor-local-only@valkey.example.com:6379/0", "executor-local-only"},
		{"password without a user", "rediss://:api-local-only@valkey.example.com:6379/0", "api-local-only"},
	}
	for _, tc := range cases {
		t.Run(tc.claim, func(t *testing.T) {
			_, err := config.LoadAPIConfig(productionAPIEnv().with("VALKEY_URL", tc.url).getenv)

			assertRefused(t, err, "VALKEY_URL signs in with an example password published in the openplan repository")
			assert.NotContains(t, err.Error(), tc.password)
		})
	}
}

// The published name with a password of its own is fine: only the password
// is public.
func TestLoadAPIConfigInProductionAcceptsAPublishedValkeyUserWithAFreshPassword(t *testing.T) {
	cfg, err := config.LoadAPIConfig(productionAPIEnv().with("VALKEY_URL", "rediss://api:a-fresh-password@valkey.example.com:6379/0").getenv)

	require.NoError(t, err)
	assert.Equal(t, "rediss://api:a-fresh-password@valkey.example.com:6379/0", cfg.ValkeyURL)
}
