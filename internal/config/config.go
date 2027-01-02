package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/githubapp"
	"github.com/vishu42/openplan/internal/logging"
)

const (
	DefaultHTTPAddress = ":8081"
	// The paths every shipped deployment sets and the images create. Not
	// /tmp, which every local user shares and a cleaner may empty, taking a
	// saved plan before its apply.
	DefaultExecutorRunRoot             = "/var/lib/openplan/runs"
	DefaultArtifactStoreFilesystemRoot = "/var/lib/openplan/artifacts"
	DefaultExecutorMaxSessions         = 20
	DefaultExecutorSandboxRunsc        = "/usr/local/bin/runsc"
	DefaultExecutorSandboxRoot         = "/var/lib/openplan/sandboxes"
	DefaultExecutorSandboxMemoryMiB    = 2048
	DefaultExecutorSandboxCPUs         = 2
	DefaultExecutorSandboxPids         = 1024
	// DefaultExecutorSandboxSubnet is private and small, to stay clear of
	// the networks the executor itself reaches; EXECUTOR_SANDBOX_SUBNET
	// moves it where it collides.
	DefaultExecutorSandboxSubnet = "10.237.0.0/24"
)

var ErrInvalidConfig = errors.New("invalid config")

// configError is an ErrInvalidConfig that names the setting at fault, so every
// refusal reads the same way and still matches errors.Is.
func configError(format string, arguments ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidConfig, fmt.Sprintf(format, arguments...))
}

type APIConfig struct {
	// Environment is OPENPLAN_ENVIRONMENT. Production turns on the checks a
	// development install would fail: HTTPS URLs, secure cookies, and refusing
	// the keys and passwords published in the examples.
	Environment Environment
	PostgresURL string
	HTTPAddress string
	// MetricsAddress is OPENPLAN_METRICS_ADDRESS, where the api serves its
	// Prometheus metrics: a listener of its own, never a route on HTTPAddress,
	// so what is in front of the api never proxies them. Empty is off.
	MetricsAddress          string
	TemporalAddress         string
	TemporalNamespace       string
	ArtifactStore           ArtifactStoreConfig
	Security                SecurityConfig
	CredentialEncryptionKey Secret
	// ValkeyURL is the Valkey, as a redis:// or rediss:// URL, that the api
	// tails running commands' output from.
	ValkeyURL string
	// GitHubApp mints installation tokens for template sync, which runs on the
	// control plane.
	GitHubApp GitHubAppConfig
	// TerraformTimeout bounds each Terraform command a run issues. The control
	// plane owns it because the control plane is what schedules the command and
	// tells Temporal how long to wait; the executor never sees the value.
	TerraformTimeout time.Duration
	// TemplatePollInterval is how often the api asks GitHub whether a
	// template's branch moved, and syncs it when it did. Zero is off.
	TemplatePollInterval time.Duration
}

// ExecutorConfig is the whole of the executor's configuration. It runs next to
// tenant Terraform, so it carries no database URL and no key: anything added
// here is readable by every template that runs.
//
// ValkeyURL is a credential all the same, and acceptable here because what
// it grants is small: its Valkey user may only append to and expire runlog:*
// streams, never read one or touch another key. And tofu's environment is
// built from scratch, so the URL is not in a template's process to begin with.
type ExecutorConfig struct {
	TemporalAddress   string
	TemporalNamespace string
	// RunRoot is where each run's workspace is checked out.
	RunRoot string
	// WorkspaceMiB, when set, is the size of each run's workspace, a tmpfs of
	// its own, so a run that fills it fails alone (#505). A tmpfs is memory,
	// so every session's must fit in the executor's: see CheckWorkspacesFit.
	// That is why it is off, 0, unless an operator asks for it: the runs then
	// share the run root's space.
	WorkspaceMiB  int64
	ArtifactStore ArtifactStoreConfig
	// ValkeyURL is the Valkey, as a redis:// or rediss:// URL, that the
	// executor streams running commands' output to.
	ValkeyURL string
	// MaxSessions caps the sessions, and so the runs, this executor holds at
	// once. Each runs its activities in sandboxes of their own.
	MaxSessions int
	Sandbox     SandboxConfig
}

// SandboxConfig is how the executor starts each activity's gVisor sandbox
// (#245).
type SandboxConfig struct {
	// Runsc is the runsc binary, with its gvisor-bin/ sidecars beside it.
	Runsc string
	// Root holds runsc's state and the sandboxes' bundles. It must be
	// ephemeral, as the run root is.
	Root string
	// MemoryMiB, CPUs and Pids are each sandbox's limits.
	MemoryMiB int64
	CPUs      int64
	Pids      int64
	// Subnet holds the bridge's gateway and one address per running
	// sandbox. Destinations inside it are unreachable from sandboxes.
	Subnet netip.Prefix
}

type ArtifactStoreKind string

const (
	ArtifactStoreFilesystem ArtifactStoreKind = "filesystem"
	ArtifactStoreS3         ArtifactStoreKind = "s3"
)

type ArtifactStoreConfig struct {
	Kind           ArtifactStoreKind
	FilesystemRoot string
	S3             S3Config
}

type S3Config struct {
	Bucket          string
	Region          string
	Endpoint        string
	AccessKeyID     Secret
	SecretAccessKey Secret
	ForcePathStyle  bool
}

// s3JSON is S3Config with its keys in the clear. The executor sends its
// artifact store's config to each storage sandbox as JSON, keys and all,
// since that sandbox is what writes to the store. A Secret has no JSON of its
// own, so no other secret can be encoded by accident; S3Config carries its
// keys across on purpose.
type s3JSON struct {
	Bucket          string
	Region          string
	Endpoint        string
	AccessKeyID     string
	SecretAccessKey string
	ForcePathStyle  bool
}

func (cfg S3Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(s3JSON{
		Bucket: cfg.Bucket, Region: cfg.Region, Endpoint: cfg.Endpoint,
		AccessKeyID: cfg.AccessKeyID.Value(), SecretAccessKey: cfg.SecretAccessKey.Value(), ForcePathStyle: cfg.ForcePathStyle,
	})
}

func (cfg *S3Config) UnmarshalJSON(data []byte) error {
	var wire s3JSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*cfg = S3Config{
		Bucket: wire.Bucket, Region: wire.Region, Endpoint: wire.Endpoint,
		AccessKeyID: NewSecret(wire.AccessKeyID), SecretAccessKey: NewSecret(wire.SecretAccessKey), ForcePathStyle: wire.ForcePathStyle,
	}
	return nil
}

// Environment is the kind of install the api runs as.
type Environment string

const (
	EnvironmentDevelopment Environment = "development"
	EnvironmentProduction  Environment = "production"
)

func parseEnvironment(raw string) (Environment, error) {
	switch strings.TrimSpace(raw) {
	case "", string(EnvironmentDevelopment):
		return EnvironmentDevelopment, nil
	case string(EnvironmentProduction):
		return EnvironmentProduction, nil
	default:
		return "", configError("OPENPLAN_ENVIRONMENT must be development or production")
	}
}

// LoadLogOptions reads how a binary logs: JSON in production, text
// otherwise, and debug lines when OPENPLAN_DEBUG is set. It cannot fail,
// because it runs before there is a logger to report a failure with: an
// OPENPLAN_ENVIRONMENT it can't read logs as text, and loading the binary's
// config refuses it straight after.
func LoadLogOptions(getenv func(string) string) logging.Options {
	environment, _ := parseEnvironment(getenv("OPENPLAN_ENVIRONMENT"))
	return logging.Options{JSON: environment == EnvironmentProduction, Debug: parseBool(getenv("OPENPLAN_DEBUG"))}
}

func LoadAPIConfig(getenv func(string) string) (APIConfig, error) {
	environment, err := parseEnvironment(getenv("OPENPLAN_ENVIRONMENT"))
	if err != nil {
		return APIConfig{}, err
	}
	security, err := loadSecurityConfig(getenv, environment)
	if err != nil {
		return APIConfig{}, err
	}
	artifactStore, err := loadArtifactStoreConfig(getenv)
	if err != nil {
		return APIConfig{}, err
	}

	httpAddress, err := listenAddress(getenv, "HTTP_ADDRESS", DefaultHTTPAddress)
	if err != nil {
		return APIConfig{}, err
	}
	metricsAddress, err := listenAddress(getenv, "OPENPLAN_METRICS_ADDRESS", "")
	if err != nil {
		return APIConfig{}, err
	}

	cfg := APIConfig{
		PostgresURL:       strings.TrimSpace(getenv("POSTGRES_URL")),
		HTTPAddress:       httpAddress,
		MetricsAddress:    metricsAddress,
		TemporalAddress:   strings.TrimSpace(getenv("TEMPORAL_ADDRESS")),
		TemporalNamespace: strings.TrimSpace(getenv("TEMPORAL_NAMESPACE")),
		ArtifactStore:     artifactStore,
		ValkeyURL:         strings.TrimSpace(getenv("VALKEY_URL")),
		Environment:       environment,
		Security:          security,
	}
	credentialKey, err := optionalEncryptionKey(getenv, "CREDENTIAL_ENCRYPTION_KEY")
	if err != nil {
		return APIConfig{}, err
	}
	cfg.CredentialEncryptionKey = credentialKey

	gitHubApp, err := loadGitHubAppConfig(getenv)
	if err != nil {
		return APIConfig{}, err
	}
	cfg.GitHubApp = gitHubApp

	// OPENPLAN_TERRAFORM_TIMEOUT is the ceiling on a single Terraform command.
	// It is a Go duration ("90m", "1h30m") rather than a bare number, because
	// a bare number here is the kind of setting where minutes and seconds are
	// confused once and the mistake is found by an apply that dies. Anything
	// unparseable or non-positive fails at startup: a deployment that meant to
	// raise the ceiling should not silently fall back to the default it was
	// trying to replace.
	terraformTimeout, err := optionalPositiveDuration(getenv, "OPENPLAN_TERRAFORM_TIMEOUT", domain.DefaultTerraformTimeout)
	if err != nil {
		return APIConfig{}, err
	}
	cfg.TerraformTimeout = terraformTimeout

	// OPENPLAN_TEMPLATE_POLL_INTERVAL is a Go duration like the timeout above,
	// with 0 for off. Below a minute it would ask GitHub about every
	// repository that often, so it fails startup instead.
	templatePollInterval, err := templatePollInterval(getenv)
	if err != nil {
		return APIConfig{}, err
	}
	cfg.TemplatePollInterval = templatePollInterval

	if err := requireAll(setting{"POSTGRES_URL", cfg.PostgresURL}, setting{"TEMPORAL_ADDRESS", cfg.TemporalAddress}, setting{"VALKEY_URL", cfg.ValkeyURL}); err != nil {
		return APIConfig{}, err
	}
	if environment == EnvironmentProduction {
		if err := refusePublished(cfg); err != nil {
			return APIConfig{}, err
		}
	}

	return cfg, nil
}

func LoadExecutorConfig(getenv func(string) string) (ExecutorConfig, error) {
	environment, err := parseEnvironment(getenv("OPENPLAN_ENVIRONMENT"))
	if err != nil {
		return ExecutorConfig{}, err
	}
	artifactStore, err := loadArtifactStoreConfig(getenv)
	if err != nil {
		return ExecutorConfig{}, err
	}

	cfg := ExecutorConfig{
		TemporalAddress:   strings.TrimSpace(getenv("TEMPORAL_ADDRESS")),
		TemporalNamespace: strings.TrimSpace(getenv("TEMPORAL_NAMESPACE")),
		RunRoot:           optionalString(getenv, "EXECUTOR_RUN_ROOT", DefaultExecutorRunRoot),
		ArtifactStore:     artifactStore,
		ValkeyURL:         strings.TrimSpace(getenv("VALKEY_URL")),
	}
	maxSessions, err := optionalPositiveInt(getenv, "EXECUTOR_MAX_SESSIONS", DefaultExecutorMaxSessions)
	if err != nil {
		return ExecutorConfig{}, err
	}
	cfg.MaxSessions = int(maxSessions)
	cfg.Sandbox = SandboxConfig{
		Runsc:     optionalString(getenv, "EXECUTOR_SANDBOX_RUNSC", DefaultExecutorSandboxRunsc),
		Root:      optionalString(getenv, "EXECUTOR_SANDBOX_ROOT", DefaultExecutorSandboxRoot),
		MemoryMiB: DefaultExecutorSandboxMemoryMiB, CPUs: DefaultExecutorSandboxCPUs, Pids: DefaultExecutorSandboxPids,
		Subnet: netip.MustParsePrefix(DefaultExecutorSandboxSubnet),
	}
	if raw := strings.TrimSpace(getenv("EXECUTOR_SANDBOX_SUBNET")); raw != "" {
		subnet, err := netip.ParsePrefix(raw)
		// /29 at most: the network, the gateway and broadcast leave five.
		if err != nil || !subnet.Addr().Is4() || subnet.Bits() > 29 {
			return ExecutorConfig{}, configError("EXECUTOR_SANDBOX_SUBNET must be an IPv4 subnet of /29 or larger, got %q", raw)
		}
		cfg.Sandbox.Subnet = subnet.Masked()
	}
	for _, setting := range []struct {
		name  string
		value *int64
	}{
		{"EXECUTOR_SANDBOX_MEMORY_MIB", &cfg.Sandbox.MemoryMiB},
		{"EXECUTOR_SANDBOX_CPUS", &cfg.Sandbox.CPUs},
		{"EXECUTOR_SANDBOX_PIDS", &cfg.Sandbox.Pids},
	} {
		if *setting.value, err = optionalPositiveInt(getenv, setting.name, *setting.value); err != nil {
			return ExecutorConfig{}, err
		}
	}
	if raw := strings.TrimSpace(getenv("EXECUTOR_WORKSPACE_MIB")); raw != "" {
		if cfg.WorkspaceMiB, err = strconv.ParseInt(raw, 10, 64); err != nil || cfg.WorkspaceMiB < 0 {
			return ExecutorConfig{}, configError("EXECUTOR_WORKSPACE_MIB must be 0 (off) or a positive integer, got %q", raw)
		}
	}
	// Every running sandbox holds one of the subnet's addresses, and every
	// session can be running one. Too few, and activities would fail to start
	// once the addresses ran out, rather than the executor refuse its config.
	if hosts := sandboxAddresses(cfg.Sandbox.Subnet); hosts < cfg.MaxSessions {
		return ExecutorConfig{}, configError("EXECUTOR_SANDBOX_SUBNET %s holds %d sandbox addresses, fewer than EXECUTOR_MAX_SESSIONS (%d)", cfg.Sandbox.Subnet, hosts, cfg.MaxSessions)
	}
	if err := requireAll(setting{"TEMPORAL_ADDRESS", cfg.TemporalAddress}, setting{"VALKEY_URL", cfg.ValkeyURL}); err != nil {
		return ExecutorConfig{}, err
	}
	if environment == EnvironmentProduction {
		if err := refusePublishedExecutor(cfg); err != nil {
			return ExecutorConfig{}, err
		}
	}

	return cfg, nil
}

// CheckWorkspacesFit refuses a configuration whose sessions' workspaces,
// every one full at once, outgrow memoryMiB, the memory the executor may use.
// A workspace is a tmpfs, and what a sandbox writes there is charged to its
// cgroup and, once it exits, to the executor's (measured for #505), so past
// that the runs filling theirs would run the executor out of memory before
// any met its quota. It counts the workspaces only, as #505 asks: the
// sandboxes' memory limits are ceilings a deployment may overcommit.
func (cfg ExecutorConfig) CheckWorkspacesFit(memoryMiB int64) error {
	// Divided rather than multiplied, so no setting can overflow it.
	if cfg.WorkspaceMiB > memoryMiB/int64(cfg.MaxSessions) {
		return configError("EXECUTOR_MAX_SESSIONS (%d) workspaces of EXECUTOR_WORKSPACE_MIB (%d MiB) don't fit in the %d MiB of memory this executor has: a workspace is held in memory, so lower one of them or give the executor more", cfg.MaxSessions, cfg.WorkspaceMiB, memoryMiB)
	}
	return nil
}

// sandboxAddresses is how many sandboxes subnet can address at once: all of
// it but the network address, the gateway and broadcast, as the executor's
// address pool hands them out. The subnet is IPv4 and /29 or larger.
func sandboxAddresses(subnet netip.Prefix) int {
	return 1<<(32-subnet.Bits()) - 3
}

// optionalEncryptionKey validates a key by constructing the cipher it backs,
// so a value that is present and malformed fails at startup rather than at
// first use. An empty value is returned as is: CREDENTIAL_ENCRYPTION_KEY may be
// unset, which means credential encryption is unavailable, not misconfigured,
// while SESSION_ENCRYPTION_KEY's caller refuses it.
func optionalEncryptionKey(getenv func(string) string, name string) (Secret, error) {
	key := NewSecret(strings.TrimSpace(getenv(name)))
	if key.Empty() {
		return key, nil
	}
	if _, err := encryption.NewCipher(key.Value()); err != nil {
		return Secret{}, configError("%s must be a 32-byte raw, base64, or hex key", name)
	}
	return key, nil
}

// GitHubAppConfig identifies the GitHub App whose installations grant access to
// private template repositories.
//
// It lives on the API alone: the control plane mints installation tokens and
// seals them to the executor, which never holds the signing key.
type GitHubAppConfig struct {
	AppID      string
	PrivateKey Secret
}

// Enabled reports whether a GitHub App is configured. When it is not, source
// fetches stay unauthenticated and only public repositories are reachable.
func (cfg GitHubAppConfig) Enabled() bool {
	return cfg.AppID != "" && !cfg.PrivateKey.Empty()
}

// loadGitHubAppConfig validates GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY the
// same way optionalEncryptionKey validates its key: by constructing the
// thing it backs, so a malformed value fails at startup rather than at the
// first clone.
//
// Both absent means the App is not configured, which is a supported deployment
// and not an error. Exactly one present is always a mistake -- and one that
// would otherwise surface much later as an unexplained authentication failure.
func loadGitHubAppConfig(getenv func(string) string) (GitHubAppConfig, error) {
	appID := strings.TrimSpace(getenv("GITHUB_APP_ID"))
	privateKey := NewSecret(strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY")))

	if appID == "" && privateKey.Empty() {
		return GitHubAppConfig{}, nil
	}
	if appID == "" {
		return GitHubAppConfig{}, configError("GITHUB_APP_ID is required when GITHUB_APP_PRIVATE_KEY is set")
	}
	if privateKey.Empty() {
		return GitHubAppConfig{}, configError("GITHUB_APP_PRIVATE_KEY is required when GITHUB_APP_ID is set")
	}
	if _, err := strconv.ParseInt(appID, 10, 64); err != nil {
		return GitHubAppConfig{}, configError("GITHUB_APP_ID must be the App's numeric id")
	}
	if _, err := githubapp.ParsePrivateKey(privateKey.Value()); err != nil {
		return GitHubAppConfig{}, configError("GITHUB_APP_PRIVATE_KEY must be an RSA private key as PEM or base64-encoded PEM")
	}
	return GitHubAppConfig{AppID: appID, PrivateKey: privateKey}, nil
}

func loadArtifactStoreConfig(getenv func(string) string) (ArtifactStoreConfig, error) {
	cfg := ArtifactStoreConfig{
		Kind:           ArtifactStoreKind(optionalString(getenv, "ARTIFACT_STORE_KIND", string(ArtifactStoreFilesystem))),
		FilesystemRoot: optionalString(getenv, "ARTIFACT_STORE_FILESYSTEM_ROOT", DefaultArtifactStoreFilesystemRoot),
		S3: S3Config{
			Bucket:          strings.TrimSpace(getenv("S3_BUCKET")),
			Region:          strings.TrimSpace(getenv("S3_REGION")),
			Endpoint:        strings.TrimSpace(getenv("S3_ENDPOINT")),
			AccessKeyID:     NewSecret(strings.TrimSpace(getenv("S3_ACCESS_KEY_ID"))),
			SecretAccessKey: NewSecret(strings.TrimSpace(getenv("S3_SECRET_ACCESS_KEY"))),
			ForcePathStyle:  parseBool(getenv("S3_FORCE_PATH_STYLE")),
		},
	}
	switch cfg.Kind {
	case ArtifactStoreFilesystem:
		return cfg, nil
	case ArtifactStoreS3:
		if err := requireAll(
			setting{"S3_BUCKET", cfg.S3.Bucket},
			setting{"S3_REGION", cfg.S3.Region},
			setting{"S3_ACCESS_KEY_ID", cfg.S3.AccessKeyID.Value()},
			setting{"S3_SECRET_ACCESS_KEY", cfg.S3.SecretAccessKey.Value()},
		); err != nil {
			return ArtifactStoreConfig{}, err
		}
		return cfg, nil
	default:
		return ArtifactStoreConfig{}, configError("ARTIFACT_STORE_KIND must be filesystem or s3")
	}
}

func parseBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "y", "on":
		return true
	default:
		return false
	}
}
