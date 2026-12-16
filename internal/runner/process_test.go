package runner_test

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/runner"
)

// These tests start a real `env` subprocess. That is deliberate: what they
// guard is what os/exec hands a child, and a mistake there (cmd.Env left nil,
// or built on os.Environ) fails silently in production, passing the api's
// DATABASE_URL and keys to every git command its template sync runs. Only a
// real child shows what a child gets.

// hostWithSecrets sets the variables a host process holds beside the ones a
// subprocess may take: the api's own secret, host-level tofu settings that
// would reach every tenant's run, a git trace that prints Authorization
// headers, and the allowlisted egress and home settings.
func hostWithSecrets(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://openplan:secret@db/openplan")
	t.Setenv("TF_VAR_region", "us-east-1")
	t.Setenv("TF_CLI_ARGS", "-lock=false")
	t.Setenv("GIT_TRACE_CURL", "1")
	t.Setenv("HTTPS_PROXY", "http://proxy.corp:3128")
	t.Setenv("HOME", "/home/openplan")
}

// childEnvironment runs `env` through ProcessExecutor with callerEnv and
// returns the child's environment, one NAME=value per entry.
func childEnvironment(t *testing.T, callerEnv []string) []string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := runner.ProcessExecutor{}.Run(context.Background(), t.TempDir(), callerEnv, &stdout, &stderr, "env")
	require.NoError(t, err, stderr.String())
	return strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n")
}

func TestSubprocessGetsNoneOfTheHostsOtherVariables(t *testing.T) {
	hostWithSecrets(t)

	env := childEnvironment(t, nil)

	assert.NotContains(t, env, "DATABASE_URL=postgres://openplan:secret@db/openplan")
	assert.NotContains(t, env, "TF_VAR_region=us-east-1")
	assert.NotContains(t, env, "TF_CLI_ARGS=-lock=false")
	assert.NotContains(t, env, "GIT_TRACE_CURL=1")
}

func TestSubprocessGetsTheAllowlistedHostVariablesAndRunsTofuInAutomation(t *testing.T) {
	// The egress proxy is how providers and modules download; without it a
	// run in a restricted network fails.
	hostWithSecrets(t)

	env := childEnvironment(t, nil)

	assert.Contains(t, env, "HTTPS_PROXY=http://proxy.corp:3128")
	assert.Contains(t, env, "HOME=/home/openplan")
	assert.Contains(t, env, "TF_IN_AUTOMATION=1")
}

func TestSubprocessTakesTheCallersValueOverTheHosts(t *testing.T) {
	hostWithSecrets(t)

	env := childEnvironment(t, []string{"HOME=/sandbox/home", "AWS_ACCESS_KEY_ID=AKIAEXAMPLE"})

	assert.Contains(t, env, "HOME=/sandbox/home")
	assert.NotContains(t, env, "HOME=/home/openplan")
	assert.Contains(t, env, "AWS_ACCESS_KEY_ID=AKIAEXAMPLE")
}

func TestSubprocessKeepsASetButEmptyVariableAndLeavesAnUnsetOneOut(t *testing.T) {
	// Some readers treat an empty proxy differently from none. t.Setenv
	// before the unset restores SSL_CERT_DIR after the test.
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("SSL_CERT_DIR", "unset-below")
	require.NoError(t, os.Unsetenv("SSL_CERT_DIR"))

	env := childEnvironment(t, nil)

	assert.Contains(t, env, "HTTP_PROXY=")
	assert.NotContains(t, strings.Join(env, "\n"), "SSL_CERT_DIR=")
}

func TestSubprocessIsGivenTheHostsCAFileAsGitsCABundle(t *testing.T) {
	// git's libcurl ignores SSL_CERT_FILE, so without GIT_SSL_CAINFO a fetch
	// through a TLS-inspecting proxy fails on the proxy's certificate.
	t.Setenv("SSL_CERT_FILE", "/etc/openplan/proxy-ca.pem")

	env := childEnvironment(t, nil)

	assert.Contains(t, env, "GIT_SSL_CAINFO=/etc/openplan/proxy-ca.pem")
}

func TestSubprocessIsGivenTheHostsCADirectoriesAsGitsCAPath(t *testing.T) {
	t.Setenv("SSL_CERT_DIR", "/etc/openplan/trusted-ca:/etc/ssl/certs")

	env := childEnvironment(t, nil)

	assert.Contains(t, env, "GIT_SSL_CAPATH=/etc/openplan/trusted-ca:/etc/ssl/certs")
}

func TestSubprocessGetsNoGitCAVariableWhenTheHostNamesNoCA(t *testing.T) {
	// Unset or empty, git keeps its own bundle. The host's own GIT_SSL_*
	// isn't a substitute: only the CA the sandbox mounts is passed on.
	tests := []struct {
		name string
		set  func(t *testing.T)
	}{
		{name: "unset", set: func(t *testing.T) {
			// t.Setenv before the unset restores them after the test.
			t.Setenv("SSL_CERT_FILE", "unset-below")
			t.Setenv("SSL_CERT_DIR", "unset-below")
			require.NoError(t, os.Unsetenv("SSL_CERT_FILE"))
			require.NoError(t, os.Unsetenv("SSL_CERT_DIR"))
		}},
		{name: "empty", set: func(t *testing.T) {
			t.Setenv("SSL_CERT_FILE", "")
			t.Setenv("SSL_CERT_DIR", "")
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			test.set(t)
			t.Setenv("GIT_SSL_CAINFO", "/host/other-ca.pem")
			t.Setenv("GIT_SSL_CAPATH", "/host/other-certs")

			env := childEnvironment(t, nil)

			assert.NotContains(t, strings.Join(env, "\n"), "GIT_SSL_")
		})
	}
}

func TestSubprocessTakesTheCallersGitCABundleOverTheHostsCAFile(t *testing.T) {
	t.Setenv("SSL_CERT_FILE", "/etc/openplan/proxy-ca.pem")

	env := childEnvironment(t, []string{"GIT_SSL_CAINFO=/work/ca.pem"})

	// exec.Cmd keeps the last of duplicate names, and env prints what's kept.
	assert.Contains(t, env, "GIT_SSL_CAINFO=/work/ca.pem")
	assert.NotContains(t, env, "GIT_SSL_CAINFO=/etc/openplan/proxy-ca.pem")
}
