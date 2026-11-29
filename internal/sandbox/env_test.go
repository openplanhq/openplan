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
// its storage key, its Temporal settings, host-level tofu settings, its own
// PATH and HOME, and one egress proxy. Every other egress variable is unset,
// so the test knows exactly which reach the sandbox.
func executorWithSecrets(t *testing.T) {
	t.Helper()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR"} {
		// t.Setenv first, so the unset is undone after the test.
		t.Setenv(name, "")
		require.NoError(t, os.Unsetenv(name))
	}
	t.Setenv("S3_SECRET_ACCESS_KEY", "worker-secret-9c1e")
	t.Setenv("TEMPORAL_ADDRESS", "temporal:7233")
	t.Setenv("TF_VAR_region", "us-east-1")
	t.Setenv("PATH", "/host/bin")
	t.Setenv("HOME", "/root")
	t.Setenv("HTTPS_PROXY", "http://proxy.corp:3128")
}

func newRuntime(t *testing.T, runsc string) (*sandbox.Runtime, error) {
	t.Helper()
	return sandbox.NewRuntime(runsc, t.TempDir(), "/opt/openplan/guest", t.TempDir(), "/sandboxes", sandbox.Limits{MemoryMiB: 512, CPUs: 2, Pids: 256}, nil)
}

func TestTheSandboxsEnvironmentIsTheGuestsOwnPlusOnlyTheExecutorsEgressSettings(t *testing.T) {
	// Checked in the bundle runsc boots, not only on the Runtime: that is
	// what tofu's process starts with.
	executorWithSecrets(t)
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", "planned")))
	runtime, err := newRuntime(t, filepath.Join(runsc.dir, "runsc"))
	require.NoError(t, err)
	require.NoError(t, run(runtime, planJob).err)

	assert.ElementsMatch(t, []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=/tmp", "TMPDIR=/tmp", "TF_IN_AUTOMATION=1",
		"HTTPS_PROXY=http://proxy.corp:3128",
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
