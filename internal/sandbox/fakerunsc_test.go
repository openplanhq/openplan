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
// (the exact bundle runsc would boot), and plays a sandbox from files the
// test leaves in its directory: create writes "frames" to the sandbox's stdout
// and "stderr" to its log, and copies "memory.events" into the sandbox's
// cgroup; wait prints "wait". A real runsc keeps the pipes in the sandbox
// after create returns; written by create itself, the frames sit in the pipe
// until Run reads them, so a test needs no timing. Keep them under the pipe's
// 64 KiB buffer, which nothing reads until create returns. It sets its own
// PATH: tests give this process an executor's.
const fakeRunscScript = `#!/bin/sh
PATH=/usr/bin:/bin
dir='%s'
printf '%%s\n' "$*" >> "$dir/calls"
for id; do :; done
while [ $# -gt 0 ]; do
	case "$1" in
	--root|--platform|--overlay2|--network) shift 2 ;;
	*) break ;;
	esac
done
case "$1" in
create)
	cp "$3/config.json" "$dir/config.json"
	if [ -f "$dir/stderr" ]; then cat "$dir/stderr" >&2; fi
	if [ -f "$dir/memory.events" ]; then
		mkdir -p "$dir/cgroup/sandboxes/$id"
		cp "$dir/memory.events" "$dir/cgroup/sandboxes/$id/memory.events"
	fi
	if [ -f "$dir/frames" ]; then cat "$dir/frames"; fi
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
	calls, err := os.ReadFile(filepath.Join(f.dir, "calls"))
	require.NoError(t, err)
	return strings.Split(strings.TrimRight(string(calls), "\n"), "\n")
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
	config, err := os.ReadFile(filepath.Join(f.dir, "config.json"))
	require.NoError(t, err)
	var spec specs.Spec
	require.NoError(t, json.Unmarshal(config, &spec))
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
	var stdout strings.Builder
	sandbox.Serve(context.Background(), map[string]sandbox.Handler{"plan": handler}, []string{"plan"}, strings.NewReader(`{}`), &stdout)
	return []byte(stdout.String())
}

// writes is a handler that writes output and returns data.
func writes(output string, data any) sandbox.Handler {
	return func(_ context.Context, _ json.RawMessage, w io.Writer) (any, error) {
		_, err := io.WriteString(w, output)
		return data, err
	}
}
