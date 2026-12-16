package runner

import (
	"context"
	"io"
	"os"
	"os/exec"
	"time"
)

// EgressVariables are the host's corporate-egress settings every command
// needs: provider and module downloads and git fetches go through the proxy
// and trust its CA. Both cases, because Go reads either and curl reads only
// the lowercase http_proxy. The sandbox forwards these same names into its
// environment, and processEnvironment then filters that through this list
// again, so they are one list: a name in only one would be dropped silently.
//
// SSL_CERT_FILE and SSL_CERT_DIR are what Go programs read, tofu among them.
// git does not: gitTrustVariables carries the same CA to it.
var EgressVariables = []string{
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"no_proxy",
	"SSL_CERT_FILE",
	"SSL_CERT_DIR",
}

// processEnvironmentAllowlist names the only variables a subprocess takes from
// this process's environment. On the api that environment holds the
// database URL and keys; inside a sandbox it is the sandbox's own scratch
// environment. What a command needs beyond these arrives through Run's env.
// PATH, HOME and TMPDIR find executables and where tofu and git keep config
// and scratch files.
//
// Names, not prefixes: TF_* would forward a TF_VAR_* or TF_CLI_ARGS set on
// the host into every tenant's run.
var processEnvironmentAllowlist = append([]string{"PATH", "HOME", "TMPDIR"}, EgressVariables...)

// gitTrustVariables maps each CA variable Go reads to the one git reads for
// the same thing. git's HTTPS transport is libcurl, which verifies against the
// bundle path compiled into it and ignores SSL_CERT_FILE and SSL_CERT_DIR, so
// behind a TLS-inspecting proxy a fetch fails on the proxy's certificate while
// tofu's downloads beside it succeed. Every subprocess gets these, not only
// the git commands this package starts: tofu runs git itself to fetch a
// module with a git source.
//
// The two are not exact twins. GIT_SSL_CAINFO replaces libcurl's bundle, as
// SSL_CERT_FILE replaces Go's. GIT_SSL_CAPATH takes the same colon-separated
// list, but OpenSSL finds a certificate in a directory only under its
// subject-hash name (what c_rehash writes), where Go reads every file.
var gitTrustVariables = []struct{ from, to string }{
	{"SSL_CERT_FILE", "GIT_SSL_CAINFO"},
	{"SSL_CERT_DIR", "GIT_SSL_CAPATH"},
}

// processEnvironment returns a subprocess's whole environment: the
// allowlisted variables that are set, git's CA variables for the CA those
// name, TF_IN_AUTOMATION, then env. env comes last so a caller's value wins;
// exec.Cmd keeps the last of duplicate names.
func processEnvironment(lookup func(string) (string, bool), env []string) []string {
	base := make([]string, 0, len(processEnvironmentAllowlist)+len(gitTrustVariables)+1+len(env))
	for _, name := range processEnvironmentAllowlist {
		// Unset stays unset rather than becoming empty, which some readers
		// treat differently.
		if value, ok := lookup(name); ok {
			base = append(base, name+"="+value)
		}
	}
	for _, trust := range gitTrustVariables {
		// Empty is unset, as Go reads them; to git an empty GIT_SSL_CAINFO
		// would be a bundle that isn't there.
		if value, _ := lookup(trust.from); value != "" {
			base = append(base, trust.to+"="+value)
		}
	}
	// Drops tofu's suggestions of commands to run next, written for a person
	// at a terminal rather than a run log.
	base = append(base, "TF_IN_AUTOMATION=1")
	return append(base, env...)
}

// processWaitDelay bounds how long Run waits, once a command has exited or
// been cancelled, for anything it left holding its output.
const processWaitDelay = 10 * time.Second

// ProcessExecutor starts subprocesses as this process's own user with only the
// allowlisted environment. The api's template sync uses it for git, and every
// activity body uses it inside its sandbox: the sandbox, not this type, is
// what keeps tenant code apart.
type ProcessExecutor struct{}

// Run starts one subprocess in dir and connects its output streams; ctx
// cancels it.
func (ProcessExecutor) Run(ctx context.Context, dir string, env []string, stdout io.Writer, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // generic by design: callers build the command
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// Always set: os/exec hands a nil Env the whole environment.
	cmd.Env = processEnvironment(os.LookupEnv, env)
	cmd.WaitDelay = processWaitDelay
	return cmd.Run()
}
