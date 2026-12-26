package config

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/strval"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

// DefaultOpenFGAStoreName is the store the embedded server adopts when
// OPENFGA_STORE_NAME names none. Bootstrap reconciles against this name, so it
// is configuration rather than an identifier anyone has to record.
const DefaultOpenFGAStoreName = "openplan"

// defaultTenant is the one tenant every install serves. openplan is
// single-tenant by the owner's decision, so the id is built in rather than
// configured; it still goes into every row, path and workflow id, so a hosted,
// multi-tenant openplan later needs no data migration.
const defaultTenant domain.TenantID = "default"

type SecurityConfig struct {
	TenantID domain.TenantID
	// OIDC is the identity provider, and the only way in: openplan holds no
	// credentials of its own.
	OIDC OIDCConfig
	// Root is the identity a fresh install is administered from. It is not
	// optional: seeding is what makes an install administrable at all, since
	// granting admin requires already being one.
	Root RootConfig
	// FirstAdminIDs are the subs made admins at a start where nobody is one
	// yet. Usually none: people run openplan-api make-admin.
	FirstAdminIDs []string

	PublicURL *url.URL
	// WorkloadIdentityIssuer is the OIDC issuer template runs' tokens name:
	// openplan's own /oidc unless the operator publishes the documents
	// somewhere a cloud can reach, such as a public bucket. Every trust
	// policy names it, so it is chosen once.
	WorkloadIdentityIssuer *url.URL
	SessionEncryptionKey   Secret
	SessionAbsoluteTTL     time.Duration
	SessionIdleTTL         time.Duration

	OpenFGA OpenFGAConfig
}

// RootConfig is the seeded bootstrap administrators.
type RootConfig struct {
	// Subjects are the OIDC subs the identity provider issues for root, at
	// least one. More than one lets an install start with, say, an SSO root and
	// a break-glass password root. openplan seeds only their root tuples; the
	// identities themselves live in the provider.
	Subjects []string
}

type OIDCConfig struct {
	IssuerURL    *url.URL
	ClientID     string
	ClientSecret Secret
}

// OpenFGAConfig is what is left once OpenFGA runs in process: the name of the
// store to adopt, and nothing else.
type OpenFGAConfig struct {
	StoreName string
}

// Secret is a configuration value that never formats: String and GoString
// print [REDACTED], so a config logged with %v or %#v keeps it out. Only
// where fmt can call them: behind an unexported field it prints the value.
type Secret struct {
	value string
}

func NewSecret(value string) Secret {
	return Secret{value: value}
}

func (secret Secret) Empty() bool {
	return secret.value == ""
}

func (secret Secret) Value() string {
	return secret.value
}

func (Secret) String() string {
	return "[REDACTED]"
}

func (Secret) GoString() string {
	return "[REDACTED]"
}

func (cfg OpenFGAConfig) String() string {
	return fmt.Sprintf("OpenFGAConfig{StoreName:%q}", cfg.StoreName)
}

func (cfg OpenFGAConfig) GoString() string {
	return cfg.String()
}

func (cfg SecurityConfig) String() string {
	return fmt.Sprintf(
		"SecurityConfig{TenantID:%q OIDC:{IssuerURL:%v ClientID:%q ClientSecret:%s} Root:{Subjects:%q} FirstAdminIDs:%q PublicURL:%v WorkloadIdentityIssuer:%v SessionEncryptionKey:%s SessionAbsoluteTTL:%s SessionIdleTTL:%s OpenFGA:%s}",
		cfg.TenantID,
		cfg.OIDC.IssuerURL,
		cfg.OIDC.ClientID,
		cfg.OIDC.ClientSecret,
		cfg.Root.Subjects,
		cfg.FirstAdminIDs,
		cfg.PublicURL,
		cfg.WorkloadIdentityIssuer,
		cfg.SessionEncryptionKey,
		cfg.SessionAbsoluteTTL,
		cfg.SessionIdleTTL,
		cfg.OpenFGA,
	)
}

func (cfg SecurityConfig) GoString() string {
	return cfg.String()
}

func loadSecurityConfig(getenv func(string) string, environment Environment) (SecurityConfig, error) {
	oidc, err := loadOIDCConfig(getenv)
	if err != nil {
		return SecurityConfig{}, err
	}

	root, err := loadRootConfig(getenv)
	if err != nil {
		return SecurityConfig{}, err
	}

	firstAdminIDs, err := loadFirstAdminIDs(getenv)
	if err != nil {
		return SecurityConfig{}, err
	}

	publicURL, err := parseConfigURL("OPENPLAN_PUBLIC_URL", getenv("OPENPLAN_PUBLIC_URL"))
	if err != nil {
		return SecurityConfig{}, err
	}
	publicURL.Path = strings.TrimRight(publicURL.Path, "/")

	defaultIssuer := *publicURL
	defaultIssuer.Path += workloadidentity.DefaultIssuerPath
	issuer, err := optionalConfigURL("OPENPLAN_WORKLOAD_IDENTITY_ISSUER", getenv("OPENPLAN_WORKLOAD_IDENTITY_ISSUER"), &defaultIssuer)
	if err != nil {
		return SecurityConfig{}, err
	}
	// STS compares a token's iss with the issuer byte for byte, so the
	// issuer has one spelling.
	issuer.Path = strings.TrimRight(issuer.Path, "/")

	sessionKey, err := optionalEncryptionKey(getenv, "SESSION_ENCRYPTION_KEY")
	if err != nil {
		return SecurityConfig{}, err
	}
	if sessionKey.Empty() {
		return SecurityConfig{}, configError("SESSION_ENCRYPTION_KEY is required")
	}

	sessionAbsoluteTTL, err := optionalPositiveDuration(getenv, "OPENPLAN_SESSION_ABSOLUTE_TTL", authentication.DefaultSessionAbsoluteTTL)
	if err != nil {
		return SecurityConfig{}, err
	}
	sessionIdleTTL, err := optionalPositiveDuration(getenv, "OPENPLAN_SESSION_IDLE_TTL", authentication.DefaultSessionIdleTTL)
	if err != nil {
		return SecurityConfig{}, err
	}
	// An idle bound past the absolute cap can never be reached, so it is a
	// configuration mistake rather than a permissive setting.
	if sessionIdleTTL > sessionAbsoluteTTL {
		return SecurityConfig{}, configError("OPENPLAN_SESSION_IDLE_TTL must not exceed OPENPLAN_SESSION_ABSOLUTE_TTL")
	}
	// The cookie path only writes LastSeenAt back once every
	// authentication.SessionTouchInterval (authentication/middleware.go), and IsLive is
	// evaluated before that write on every request. An idle bound at or below
	// the interval expires the session before it can ever be observed as
	// touched, so it can never slide — a silent hard cap rather than the
	// sliding window the setting promises.
	if sessionIdleTTL <= authentication.SessionTouchInterval {
		return SecurityConfig{}, configError("OPENPLAN_SESSION_IDLE_TTL must exceed the %s session touch interval, or an idle session expires before it can ever slide", authentication.SessionTouchInterval)
	}

	openFGA, err := loadOpenFGAConfig(getenv)
	if err != nil {
		return SecurityConfig{}, err
	}
	if environment == EnvironmentProduction {
		if oidc.IssuerURL.Scheme != "https" {
			return SecurityConfig{}, configError("OIDC_ISSUER_URL must use HTTPS in production")
		}
		if publicURL.Scheme != "https" {
			return SecurityConfig{}, configError("OPENPLAN_PUBLIC_URL must use HTTPS in production")
		}
		if issuer.Scheme != "https" {
			return SecurityConfig{}, configError("OPENPLAN_WORKLOAD_IDENTITY_ISSUER must use HTTPS in production")
		}
	}

	// No provider-specific configuration is read here. Identity reaches the
	// API as an OIDC token from whatever provider OIDC_ISSUER_URL names, and
	// display names come from the local projection rather than a vendor admin
	// API.

	return SecurityConfig{
		TenantID: defaultTenant,
		OIDC:     oidc,
		Root:     root,

		FirstAdminIDs: firstAdminIDs,

		PublicURL:              publicURL,
		WorkloadIdentityIssuer: issuer,
		SessionEncryptionKey:   sessionKey,
		SessionAbsoluteTTL:     sessionAbsoluteTTL,
		SessionIdleTTL:         sessionIdleTTL,

		OpenFGA: openFGA,
	}, nil
}

// loadRootConfig reads the seeded bootstrap administrators: one or more subs,
// separated by whitespace, which no sub can contain, so a single sub reads as
// it always did.
//
// A sub, never an email or a username. An upstream connector can assert any
// email address, while the sub Dex issues is derived from the connector as
// well as the user, so no other connector can produce it.
//
// The retired local-account settings are refused by name. openplan holds no
// passwords now, and a root password left in an environment would be a secret
// that protects nothing while looking as if it does.
func loadRootConfig(getenv func(string) string) (RootConfig, error) {
	for _, retired := range []string{"OPENPLAN_ROOT_PASSWORD", "OPENPLAN_ROOT_USERNAME"} {
		if getenv(retired) != "" {
			return RootConfig{}, configError("%s is retired: root is an identity-provider user, named by OPENPLAN_ROOT_SUBJECT", retired)
		}
	}

	subjects := strings.Fields(getenv("OPENPLAN_ROOT_SUBJECT"))
	if len(subjects) == 0 {
		return RootConfig{}, configError("OPENPLAN_ROOT_SUBJECT is required: it names the identity-provider user a fresh install is administered from")
	}
	for _, subject := range subjects {
		if err := safeOpaque("OPENPLAN_ROOT_SUBJECT", subject); err != nil {
			return RootConfig{}, err
		}
	}
	return RootConfig{Subjects: subjects}, nil
}

// dexID matches the subs Dex issues: base64url, no longer than a role can name
// ("user:" makes 507 OpenFGA's 512). An id Dex can't issue is one nobody can
// sign in with, and naming it would use the setting up.
var dexID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,507}$`)

// loadFirstAdminIDs reads OPENPLAN_FIRST_ADMIN_IDS, subs separated by
// whitespace, each once.
//
//	"CiQ3 Cgg0 CiQ3" → ["CiQ3", "Cgg0"]
//	"CiQ3,Cgg0"      → refused
func loadFirstAdminIDs(getenv func(string) string) ([]string, error) {
	const name = "OPENPLAN_FIRST_ADMIN_IDS"
	var ids []string
	for id := range strings.FieldsSeq(getenv(name)) {
		if !dexID.MatchString(id) {
			return nil, configError("%s has %q, which can't be someone's id. Use the id openplan shows them, not an email, and put a space between ids.", name, id)
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// loadOIDCConfig reads the identity provider. All three settings are required:
// the provider is the only way in.
func loadOIDCConfig(getenv func(string) string) (OIDCConfig, error) {
	if strings.TrimSpace(getenv("OIDC_AUDIENCE")) != "" {
		return OIDCConfig{}, configError("OIDC_AUDIENCE is retired: set OIDC_CLIENT_ID to the OAuth client ID instead")
	}

	rawIssuer := strings.TrimSpace(getenv("OIDC_ISSUER_URL"))
	clientID := strings.TrimSpace(getenv("OIDC_CLIENT_ID"))
	clientSecret := NewSecret(strings.TrimSpace(getenv("OIDC_CLIENT_SECRET")))

	issuerURL, err := parseConfigURL("OIDC_ISSUER_URL", rawIssuer)
	if err != nil {
		return OIDCConfig{}, err
	}
	if err := requireAll(setting{"OIDC_CLIENT_ID", clientID}); err != nil {
		return OIDCConfig{}, err
	}
	if err := safeOpaque("OIDC_CLIENT_ID", clientID); err != nil {
		return OIDCConfig{}, err
	}
	if err := requireAll(setting{"OIDC_CLIENT_SECRET", clientSecret.Value()}); err != nil {
		return OIDCConfig{}, err
	}
	return OIDCConfig{IssuerURL: issuerURL, ClientID: clientID, ClientSecret: clientSecret}, nil
}

// loadOpenFGAConfig reads the one setting an embedded OpenFGA still has.
//
// OPENFGA_API_URL, OPENFGA_STORE_ID, OPENFGA_MODEL_ID, OPENFGA_API_TOKEN and
// OPENFGA_HTTP_TIMEOUT are all gone. There is no service to address, no token
// to present, and no timeout to tune; the store and model are resolved in
// process from the model in this repository, so there is nothing for an
// operator to record between two startup phases and paste into an environment.
//
//	""        → StoreName "openplan"
//	"  acme " → StoreName "acme"
func loadOpenFGAConfig(getenv func(string) string) (OpenFGAConfig, error) {
	storeName := optionalString(getenv, "OPENFGA_STORE_NAME", DefaultOpenFGAStoreName)
	if err := safeOpaque("OPENFGA_STORE_NAME", storeName); err != nil {
		return OpenFGAConfig{}, err
	}
	return OpenFGAConfig{StoreName: storeName}, nil
}

func parseConfigURL(name, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, configError("%s is required", name)
	}
	return parseAbsoluteURL(name, raw)
}

// optionalConfigURL is parseConfigURL for a setting that may be left unset,
// in which case it is fallback.
func optionalConfigURL(name, raw string, fallback *url.URL) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	return parseAbsoluteURL(name, raw)
}

func parseAbsoluteURL(name, raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, configError("%s must be an absolute HTTP or HTTPS URL", name)
	}
	if parsed.User != nil {
		return nil, configError("%s must not include user information", name)
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return nil, configError("%s must not include a query", name)
	}
	if parsed.Fragment != "" || strings.Contains(raw, "#") {
		return nil, configError("%s must not include a fragment", name)
	}
	return parsed, nil
}

// setting is a configured value under the name an operator set it by.
type setting struct{ name, value string }

// requireAll refuses the first setting, in order, that is empty.
func requireAll(settings ...setting) error {
	for _, s := range settings {
		if s.value == "" {
			return configError("%s is required", s.name)
		}
	}
	return nil
}

// safeOpaque refuses an identifier strval.SafeOpaque would not transmit
// uninterpreted.
func safeOpaque(name, value string) error {
	if !strval.SafeOpaque(value) {
		return configError("%s must not contain whitespace or control characters", name)
	}
	return nil
}

func optionalString(getenv func(string) string, name, fallback string) string {
	if value := strings.TrimSpace(getenv(name)); value != "" {
		return value
	}
	return fallback
}

func optionalPositiveDuration(getenv func(string) string, name string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, configError("%s must be a positive duration such as 45m or 2h", name)
	}
	return value, nil
}

func templatePollInterval(getenv func(string) string) (time.Duration, error) {
	const name = "OPENPLAN_TEMPLATE_POLL_INTERVAL"
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return domain.DefaultTemplatePollInterval, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || (value != 0 && value < time.Minute) {
		return 0, configError("%s must be 0 (off) or at least 1m, got %q", name, raw)
	}
	return value, nil
}

func optionalPositiveInt(getenv func(string) string, name string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 1 {
		return 0, configError("%s must be a positive integer, got %q", name, raw)
	}
	return value, nil
}
