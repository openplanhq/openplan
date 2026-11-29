package sandbox_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// executorWithSecrets gives this process the environment an executor holds:
// every variable its configuration reads (storage keys, Temporal and Valkey
// addresses, encryption keys), the AWS SDK's own credentials, host-level tofu
// settings, and its own PATH and HOME. Every egress variable is unset, so
// each test knows exactly which it sets.
func executorWithSecrets(t *testing.T) {
	t.Helper()
	for _, name := range egressVariables {
		// t.Setenv first, so the unset is undone after the test.
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
	for _, name := range []string{
		"ARTIFACT_STORE_FILESYSTEM_ROOT", "ARTIFACT_STORE_KIND", "CREDENTIAL_ENCRYPTION_KEY",
		"EXECUTOR_MAX_SESSIONS", "EXECUTOR_RUN_ROOT", "EXECUTOR_SANDBOX_CPUS", "EXECUTOR_SANDBOX_MEMORY_MIB",
		"EXECUTOR_SANDBOX_PIDS", "EXECUTOR_SANDBOX_ROOT", "EXECUTOR_SANDBOX_RUNSC", "EXECUTOR_SANDBOX_SUBNET",
		"GITHUB_APP_ID", "GITHUB_APP_PRIVATE_KEY", "HTTP_ADDRESS", "OIDC_AUDIENCE", "OIDC_CLIENT_ID",
		"OIDC_CLIENT_SECRET", "OIDC_ISSUER_URL", "OPENFGA_STORE_NAME", "OPENPLAN_DEBUG", "OPENPLAN_ENVIRONMENT",
		"OPENPLAN_PUBLIC_URL", "OPENPLAN_ROOT_PASSWORD", "OPENPLAN_ROOT_SUBJECT", "OPENPLAN_ROOT_USERNAME",
		"OPENPLAN_SESSION_ABSOLUTE_TTL", "OPENPLAN_SESSION_IDLE_TTL", "OPENPLAN_TERRAFORM_TIMEOUT", "POSTGRES_URL",
		"S3_ACCESS_KEY_ID", "S3_BUCKET", "S3_ENDPOINT", "S3_FORCE_PATH_STYLE", "S3_REGION", "S3_SECRET_ACCESS_KEY",
		"SESSION_ENCRYPTION_KEY", "TEMPORAL_ADDRESS", "TEMPORAL_NAMESPACE", "VALKEY_URL",
		"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "TF_VAR_region", "TF_CLI_ARGS",
	} {
		t.Setenv(name, "executor-secret")
	}
	t.Setenv("PATH", "/host/bin")
	t.Setenv("HOME", "/root")
}

// egressVariables are the executor's corporate-egress settings, the only
// part of its environment a sandbox takes. Written out rather than read from
// runner.EgressVariables: a name added there must fail here.
var egressVariables = []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR"}

func newRuntime(t *testing.T, runsc string) (*sandbox.Runtime, error) {
	t.Helper()
	return sandbox.NewRuntime(runsc, t.TempDir(), "/opt/openplan/guest", t.TempDir(), "/sandboxes", sandbox.Limits{MemoryMiB: 512, CPUs: 2, Pids: 256}, nil)
}

func TestTheSandboxsEnvironmentIsTheGuestsOwnPlusOnlyTheExecutorsEgressSettings(t *testing.T) {
	// Every egress variable set beside every secret, so exactly the egress
	// ones must arrive. Checked in the bundle runsc boots, not only on the
	// Runtime: that is what tofu's process starts with.
	executorWithSecrets(t)
	ca, caDir := filepath.Join(t.TempDir(), "corp-ca.pem"), t.TempDir()
	require.NoError(t, os.WriteFile(ca, []byte("-----BEGIN CERTIFICATE-----\n"), 0o600))
	t.Setenv("HTTP_PROXY", "http://proxy.corp:3128")
	t.Setenv("HTTPS_PROXY", "http://proxy.corp:3129")
	t.Setenv("NO_PROXY", "corp.example")
	t.Setenv("http_proxy", "http://proxy.corp:3130")
	t.Setenv("https_proxy", "http://proxy.corp:3131")
	t.Setenv("no_proxy", "internal.example")
	t.Setenv("SSL_CERT_FILE", ca)
	t.Setenv("SSL_CERT_DIR", caDir)
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", "planned")))
	runtime, err := newRuntime(t, filepath.Join(runsc.dir, "runsc"))
	require.NoError(t, err)

	require.NoError(t, run(runtime, planJob).err)

	assert.ElementsMatch(t, []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/tmp", "TMPDIR=/tmp", "TF_IN_AUTOMATION=1",
		"HTTP_PROXY=http://proxy.corp:3128", "HTTPS_PROXY=http://proxy.corp:3129", "NO_PROXY=corp.example",
		"http_proxy=http://proxy.corp:3130", "https_proxy=http://proxy.corp:3131", "no_proxy=internal.example",
		"SSL_CERT_FILE=" + ca, "SSL_CERT_DIR=" + caDir,
	}, runsc.spec(t).Process.Env)
}

func TestTheExecutorsCAFileIsForwardedAndMountedReadOnly(t *testing.T) {
	// Forwarded alone, SSL_CERT_FILE would name a file the guest root lacks.
	executorWithSecrets(t)
	ca := filepath.Join(t.TempDir(), "corp-ca.pem")
	require.NoError(t, os.WriteFile(ca, []byte("-----BEGIN CERTIFICATE-----\n"), 0o600))
	t.Setenv("SSL_CERT_FILE", ca)

	runtime, err := newRuntime(t, "runsc")

	require.NoError(t, err)
	assert.Contains(t, runtime.Env, "SSL_CERT_FILE="+ca)
	assert.Equal(t, []sandbox.Mount{{Path: ca, ReadOnly: true}}, runtime.Mounts)
}

func TestEachOfTheExecutorsCADirectoriesIsMountedReadOnly(t *testing.T) {
	// A colon-separated list; the empty entry between the colons names
	// nothing.
	executorWithSecrets(t)
	first, second := t.TempDir(), t.TempDir()
	t.Setenv("SSL_CERT_DIR", first+"::"+second)

	runtime, err := newRuntime(t, "runsc")

	require.NoError(t, err)
	assert.Equal(t, []sandbox.Mount{{Path: first, ReadOnly: true}, {Path: second, ReadOnly: true}}, runtime.Mounts)
}

func TestAnEmptyCAFileMountsNothing(t *testing.T) {
	// Empty is unset, as Go's crypto/x509 reads it.
	executorWithSecrets(t)
	t.Setenv("SSL_CERT_FILE", "")

	runtime, err := newRuntime(t, "runsc")

	require.NoError(t, err)
	assert.Empty(t, runtime.Mounts)
}

func TestARelativeCAFileRefusesTheRuntime(t *testing.T) {
	// Relative to what? A bind mount needs an absolute path, and the
	// executor must fail at start, not every sandbox at create.
	executorWithSecrets(t)
	t.Setenv("SSL_CERT_FILE", "certs/ca.pem")

	_, err := newRuntime(t, "runsc")

	assert.ErrorContains(t, err, `SSL_CERT_FILE names "certs/ca.pem", which isn't an absolute path`)
}

func TestAMissingCADirectoryRefusesTheRuntime(t *testing.T) {
	executorWithSecrets(t)
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("SSL_CERT_DIR", missing)

	_, err := newRuntime(t, "runsc")

	assert.ErrorContains(t, err, "SSL_CERT_DIR names "+missing+", which a sandbox can't be given")
}
