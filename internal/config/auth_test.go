package config_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/config"
)

// A retired setting left in an environment is refused by name, so it is
// removed rather than trusted: a root password would protect nothing while
// looking as if it does.
func TestLoadAPIConfigRefusesARetiredSetting(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{"OIDC_AUDIENCE", "OIDC_AUDIENCE is retired"},
		{"OPENPLAN_ROOT_PASSWORD", "OPENPLAN_ROOT_PASSWORD is retired"},
		{"OPENPLAN_ROOT_USERNAME", "OPENPLAN_ROOT_USERNAME is retired"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, "root").getenv)

			assertRefused(t, err, tc.message)
		})
	}
}

// The full set of URLs runs against the issuer; the public URL gets one row
// to show it goes through the same check.
func TestLoadAPIConfigRefusesAnUnsafeURL(t *testing.T) {
	cases := []struct {
		claim, name, value, message string
	}{
		{"relative", "OIDC_ISSUER_URL", "/dex", "must be an absolute HTTP or HTTPS URL"},
		{"not HTTP", "OIDC_ISSUER_URL", "ftp://dex.example.com/dex", "must be an absolute HTTP or HTTPS URL"},
		{"no host", "OIDC_ISSUER_URL", "https:///dex", "must be an absolute HTTP or HTTPS URL"},
		{"user information", "OIDC_ISSUER_URL", "https://admin:hunter2@dex.example.com/dex", "must not include user information"},
		{"query", "OIDC_ISSUER_URL", "https://dex.example.com/dex?tenant=a", "must not include a query"},
		{"empty query", "OIDC_ISSUER_URL", "https://dex.example.com/dex?", "must not include a query"},
		{"fragment", "OIDC_ISSUER_URL", "https://dex.example.com/dex#top", "must not include a fragment"},
		{"empty fragment", "OIDC_ISSUER_URL", "https://dex.example.com/dex#", "must not include a fragment"},
		{"relative", "OPENPLAN_PUBLIC_URL", "/app", "must be an absolute HTTP or HTTPS URL"},
		{"query", "OPENPLAN_WORKLOAD_IDENTITY_ISSUER", "https://keys.example.com/oidc?v=1", "must not include a query"},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/"+tc.claim, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.name+" "+tc.message)
		})
	}
}

// The redirect and post-logout URIs are built by appending to the public
// URL, so a trailing slash would double up.
func TestLoadAPIConfigDropsTheTrailingSlashFromThePublicURL(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_PUBLIC_URL", "https://openplan.example.com/base/").getenv)

	require.NoError(t, err)
	assert.Equal(t, "https://openplan.example.com/base", cfg.Security.PublicURL.String())
}

// The workload identity issuer is a contract every cloud trust policy names,
// and STS compares a token's iss with it byte for byte, so it has one
// spelling: no trailing slash.
func TestLoadAPIConfigDerivesTheIssuerFromThePublicURL(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_PUBLIC_URL", "https://openplan.example.com/").getenv)

	require.NoError(t, err)
	assert.Equal(t, "https://openplan.example.com/oidc", cfg.Security.WorkloadIdentityIssuer.String())
}

func TestLoadAPIConfigKeepsAPublicURLPathInTheIssuer(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_PUBLIC_URL", "https://example.com/openplan").getenv)

	require.NoError(t, err)
	assert.Equal(t, "https://example.com/openplan/oidc", cfg.Security.WorkloadIdentityIssuer.String())
}

// A firewalled install publishes its issuer documents from a public bucket.
func TestLoadAPIConfigLetsTheIssuerBeSetToABucket(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_WORKLOAD_IDENTITY_ISSUER", "https://my-bucket.s3.eu-west-1.amazonaws.com/").getenv)

	require.NoError(t, err)
	assert.Equal(t, "https://my-bucket.s3.eu-west-1.amazonaws.com", cfg.Security.WorkloadIdentityIssuer.String())
}

func TestLoadAPIConfigLoadsAProductionInstall(t *testing.T) {
	cfg, err := config.LoadAPIConfig(productionAPIEnv().getenv)

	require.NoError(t, err)
	assert.Equal(t, config.EnvironmentProduction, cfg.Environment)
	assert.Equal(t, "https://id.example.com/dex", cfg.Security.OIDC.IssuerURL.String())
	assert.Equal(t, "https://openplan.example.com", cfg.Security.PublicURL.String())
}

// Development permits the loopback HTTP issuer the local stack uses;
// production must not.
func TestLoadAPIConfigInProductionRefusesAnHTTPURL(t *testing.T) {
	cases := []struct {
		name, value string
	}{
		{"OIDC_ISSUER_URL", "http://id.example.com/dex"},
		{"OPENPLAN_PUBLIC_URL", "http://openplan.example.com"},
		{"OPENPLAN_WORKLOAD_IDENTITY_ISSUER", "http://keys.example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.LoadAPIConfig(productionAPIEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.name+" must use HTTPS in production")
		})
	}
}

// These identifiers go to the identity provider and OpenFGA uninterpreted,
// so one that whitespace or a control character could split or disguise is
// refused at startup. Which characters count is strval's contract, tested
// there; here each setting is shown to go through the check.
func TestLoadAPIConfigRefusesAnIdentifierThatIsNotSafeOpaque(t *testing.T) {
	cases := []struct {
		name, value string
	}{
		{"OIDC_CLIENT_ID", "openplan api"},
		{"OPENPLAN_ROOT_SUBJECT", "CiQ3\tYzRi"},
		{"OPENFGA_STORE_NAME", "openplan\x1bstore"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.name+" must not contain whitespace or control characters")
		})
	}
}

// Whitespace around an identifier is how an env file or YAML carries it,
// not part of it, so it is trimmed rather than refused.
func TestLoadAPIConfigTrimsWhitespaceAroundIdentifiers(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().
		with("OIDC_CLIENT_ID", " openplan-api\n").
		with("OPENPLAN_ROOT_SUBJECT", "\tCiQ3YzRi ").
		with("OPENFGA_STORE_NAME", "  acme ").getenv)

	require.NoError(t, err)
	assert.Equal(t, "openplan-api", cfg.Security.OIDC.ClientID)
	assert.Equal(t, "CiQ3YzRi", cfg.Security.Root.Subject)
	assert.Equal(t, "acme", cfg.Security.OpenFGA.StoreName)
}

func TestLoadAPIConfigReadsTheSessionLifetimes(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().
		with("OPENPLAN_SESSION_ABSOLUTE_TTL", "12h").
		with("OPENPLAN_SESSION_IDLE_TTL", "30m").getenv)

	require.NoError(t, err)
	assert.Equal(t, 12*time.Hour, cfg.Security.SessionAbsoluteTTL)
	assert.Equal(t, 30*time.Minute, cfg.Security.SessionIdleTTL)
}

func TestLoadAPIConfigReadsTheCommandLineSessionLifetimes(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().
		with("OPENPLAN_CLI_SESSION_ABSOLUTE_TTL", "240h").
		with("OPENPLAN_CLI_SESSION_IDLE_TTL", "24h").getenv)

	require.NoError(t, err)
	assert.Equal(t, 240*time.Hour, cfg.Security.CLISessionAbsoluteTTL)
	assert.Equal(t, 24*time.Hour, cfg.Security.CLISessionIdleTTL)
}

func TestLoadAPIConfigRefusesACommandLineIdleLifetimePastItsAbsoluteOne(t *testing.T) {
	_, err := config.LoadAPIConfig(developmentAPIEnv().
		with("OPENPLAN_CLI_SESSION_ABSOLUTE_TTL", "24h").
		with("OPENPLAN_CLI_SESSION_IDLE_TTL", "24h1s").getenv)

	assertRefused(t, err, "OPENPLAN_CLI_SESSION_IDLE_TTL must not exceed OPENPLAN_CLI_SESSION_ABSOLUTE_TTL")
}

// The default idle bound is 7 days, so an absolute one set below it alone is
// the same mistake, and is refused rather than quietly shortening the idle.
func TestLoadAPIConfigRefusesACommandLineAbsoluteLifetimeBelowTheDefaultIdleOne(t *testing.T) {
	_, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_CLI_SESSION_ABSOLUTE_TTL", "24h").getenv)

	assertRefused(t, err, "OPENPLAN_CLI_SESSION_IDLE_TTL must not exceed OPENPLAN_CLI_SESSION_ABSOLUTE_TTL")
}

func TestLoadAPIConfigRefusesACommandLineIdleLifetimeNoLongerThanTheTouchInterval(t *testing.T) {
	_, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_CLI_SESSION_IDLE_TTL", "5m").getenv)

	assertRefused(t, err, "OPENPLAN_CLI_SESSION_IDLE_TTL must exceed the 5m0s session touch interval")
}

// The values run against the Terraform timeout, where a bare number is the
// mistake that matters: minutes and seconds confused once is found by an
// apply that dies, so it is refused rather than read as some unit. Each
// session lifetime gets one row to show it goes through the same check.
func TestLoadAPIConfigRefusesADurationThatIsNotAPositiveDuration(t *testing.T) {
	cases := []struct {
		name, value string
	}{
		{"OPENPLAN_TERRAFORM_TIMEOUT", "90"},
		{"OPENPLAN_TERRAFORM_TIMEOUT", "0s"},
		{"OPENPLAN_SESSION_ABSOLUTE_TTL", "0s"},
		{"OPENPLAN_SESSION_IDLE_TTL", "0s"},
		{"OPENPLAN_CLI_SESSION_ABSOLUTE_TTL", "0s"},
		{"OPENPLAN_CLI_SESSION_IDLE_TTL", "30"},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/"+tc.value, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with(tc.name, tc.value).getenv)

			assertRefused(t, err, tc.name+" must be a positive duration")
		})
	}
}

// An idle bound past the absolute cap can never be reached; equal to it is
// the largest that can.
func TestLoadAPIConfigRefusesAnIdleLifetimePastTheAbsoluteOne(t *testing.T) {
	_, err := config.LoadAPIConfig(developmentAPIEnv().
		with("OPENPLAN_SESSION_ABSOLUTE_TTL", "2h").
		with("OPENPLAN_SESSION_IDLE_TTL", "2h1s").getenv)

	assertRefused(t, err, "OPENPLAN_SESSION_IDLE_TTL must not exceed OPENPLAN_SESSION_ABSOLUTE_TTL")
}

func TestLoadAPIConfigAcceptsAnIdleLifetimeEqualToTheAbsoluteOne(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().
		with("OPENPLAN_SESSION_ABSOLUTE_TTL", "2h").
		with("OPENPLAN_SESSION_IDLE_TTL", "2h").getenv)

	require.NoError(t, err)
	assert.Equal(t, 2*time.Hour, cfg.Security.SessionIdleTTL)
}

// A session's last-seen time is written back at most every 5 minutes (the
// session touch interval), so an idle bound at or below it expires a
// session before it can ever slide.
func TestLoadAPIConfigRefusesAnIdleLifetimeNoLongerThanTheTouchInterval(t *testing.T) {
	for _, value := range []string{"5m", "1m"} {
		t.Run(value, func(t *testing.T) {
			_, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_SESSION_IDLE_TTL", value).getenv)

			assertRefused(t, err, "OPENPLAN_SESSION_IDLE_TTL must exceed the 5m0s session touch interval")
		})
	}
}

func TestLoadAPIConfigAcceptsAnIdleLifetimeJustPastTheTouchInterval(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().with("OPENPLAN_SESSION_IDLE_TTL", "5m1s").getenv)

	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute+time.Second, cfg.Security.SessionIdleTTL)
}

// The security config reaches startup logs; its secrets must not. %v and
// %#v are the two paths (String and GoString); %+v and %s go through String.
func TestSecurityConfigFormatsWithoutItsSecrets(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().getenv)
	require.NoError(t, err)

	for _, verb := range []string{"%v", "%#v"} {
		t.Run(verb, func(t *testing.T) {
			formatted := fmt.Sprintf(verb, cfg.Security)

			assert.NotContains(t, formatted, "b6f1d2c4a8e0937516243b8c5d7e9f0a1b2c3d4e5f60718293a4b5c6d7e8f9a0")
			assert.NotContains(t, formatted, "openplan-api-local-only")
			assert.Contains(t, formatted, "[REDACTED]")
			assert.Contains(t, formatted, "WorkloadIdentityIssuer:http://localhost:5173/oidc")
		})
	}
}

func TestSecretFormatsRedacted(t *testing.T) {
	cfg, err := config.LoadAPIConfig(developmentAPIEnv().getenv)
	require.NoError(t, err)

	for _, verb := range []string{"%v", "%#v"} {
		t.Run(verb, func(t *testing.T) {
			assert.Equal(t, "[REDACTED]", fmt.Sprintf(verb, cfg.CredentialEncryptionKey))
		})
	}
}
