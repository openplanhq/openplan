package sandbox_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// runsc is the exec boundary Runtime drives, so these tests put a script in
// its place. It records every call, keeps the config.json create was handed
// (the exact bundle runsc would boot) and the modes of it and its bundle, and
// plays a sandbox from files the test leaves in its directory: create writes
// "stderr" to the sandbox's log and copies "memory.events" into its cgroup;
// wait prints "wait". As a real sandbox does, create leaves a body behind
// holding the sandbox's stdin and stdout: it reads the whole request to
// "stdin", then writes "frames". An asynchronous list's stdin is /dev/null
// unless redirected, hence fd 3. The script sets its own PATH: tests give
// this process an executor's.
const fakeRunscScript = `#!/bin/sh
PATH=/usr/bin:/bin
dir='%s'
printf '%%s\n' "$*" >> "$dir/calls"
for id; do :; done
while [ $# -gt 0 ]; do
	case "$1" in
	--root|--platform|--overlay2|--network) shift 2 ;;
	--ignore-cgroups) shift ;;
	*) break ;;
	esac
done
case "$1" in
create)
	cp "$3/config.json" "$dir/config.json"
	stat -c %%a "$3" "$3/config.json" > "$dir/modes"
	if [ -f "$dir/stderr" ]; then cat "$dir/stderr" >&2; fi
	if [ -f "$dir/memory.events" ]; then
		mkdir -p "$dir/cgroup/sandboxes/$id"
		cp "$dir/memory.events" "$dir/cgroup/sandboxes/$id/memory.events"
	fi
	exec 3<&0
	( cat <&3 > "$dir/stdin"; if [ -f "$dir/frames" ]; then cat "$dir/frames"; fi ) &
	;;
wait)
	if [ -f "$dir/wait" ]; then cat "$dir/wait"; fi
	;;
esac
exit 0
`

// fakeRunsc is one test's runsc stand-in and what it saw.
type fakeRunsc struct {
	dir string
}

func newFakeRunsc(t *testing.T) *fakeRunsc {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "runsc")
	require.NoError(t, os.WriteFile(script, fmt.Appendf(nil, fakeRunscScript, dir), 0o700)) //nolint:gosec // a script the test runs
	return &fakeRunsc{dir: dir}
}

// sandboxWill makes the next sandbox play file (frames, stderr, wait,
// memory.events) with content.
func (f *fakeRunsc) sandboxWill(t *testing.T, file string, content []byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, file), content, 0o600))
}

// runtime is a Runtime on this runsc with the limits and environment the
// spec tests assert: 512 MiB, 2 CPUs, 256 pids.
func (f *fakeRunsc) runtime(t *testing.T) *sandbox.Runtime {
	t.Helper()
	return &sandbox.Runtime{
		Runsc:     filepath.Join(f.dir, "runsc"),
		State:     t.TempDir(),
		GuestRoot: "/opt/openplan/guest",
		CgroupFS:  filepath.Join(f.dir, "cgroup"),
		Cgroups:   "/sandboxes",
		Limits:    sandbox.Limits{MemoryMiB: 512, CPUs: 2, Pids: 256},
		Env:       []string{"PATH=/usr/bin:/bin", "HOME=/tmp"},
	}
}

// calls are runsc's command lines, one per call, in order.
func (f *fakeRunsc) calls(t *testing.T) []string {
	t.Helper()
	return strings.Split(strings.TrimRight(f.read(t, "calls"), "\n"), "\n")
}

// subcommands are the runsc subcommands called, in order.
func (f *fakeRunsc) subcommands(t *testing.T) []string {
	t.Helper()
	var subcommands []string
	for _, call := range f.calls(t) {
		// Past the global flags: --root, --platform, --overlay2, --network
		// and their values.
		subcommands = append(subcommands, strings.Fields(call)[8])
	}
	return subcommands
}

// read is the file the sandbox left in the runsc stand-in's directory.
func (f *fakeRunsc) read(t *testing.T, file string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(f.dir, file))
	require.NoError(t, err)
	return string(content)
}

// sandboxID is the id the sandbox was created as: create's last argument.
func (f *fakeRunsc) sandboxID(t *testing.T) string {
	t.Helper()
	for _, call := range f.calls(t) {
		if strings.Contains(call, " create ") {
			fields := strings.Fields(call)
			return fields[len(fields)-1]
		}
	}
	t.Fatal("runsc create was never called")
	return ""
}

// spec is the bundle configuration create was handed.
func (f *fakeRunsc) spec(t *testing.T) specs.Spec {
	t.Helper()
	var spec specs.Spec
	require.NoError(t, json.Unmarshal([]byte(f.read(t, "config.json")), &spec))
	return spec
}

// result is what Run returned for one sandbox.
type result struct {
	data   json.RawMessage
	output string
	err    error
}

// run runs job on runtime and returns what Run returned and what it copied
// to the output.
func run(runtime *sandbox.Runtime, job sandbox.Job) result {
	var output strings.Builder
	data, err := runtime.Run(context.Background(), job, &output)
	return result{data: data, output: output.String(), err: err}
}

// served is the stream Serve writes for activity "plan" answered by handler:
// what a real body inside a sandbox writes to its stdout.
func served(t *testing.T, handler sandbox.Handler) []byte {
	t.Helper()
	return serve(map[string]sandbox.Handler{"plan": handler}, "plan").stdout
}

// serving is what Serve returned and wrote for one call.
type serving struct {
	code   int
	stdout []byte
}

// serve runs Serve for activity on a request of {}.
func serve(handlers map[string]sandbox.Handler, activity string) serving {
	var stdout strings.Builder
	code := sandbox.Serve(context.Background(), handlers, []string{activity}, strings.NewReader(`{}`), &stdout)
	return serving{code: code, stdout: []byte(stdout.String())}
}

// writes is a handler that writes output and returns data.
func writes(output string, data any) sandbox.Handler {
	return func(_ context.Context, _ json.RawMessage, w io.Writer) (any, error) {
		_, err := io.WriteString(w, output)
		return data, err
	}
}
