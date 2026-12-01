package runner_test

import (
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// call is one subprocess the runner asked for: for this package the command
// line, its directory and its environment are the whole contract with tofu
// and git, so they are what the tests assert on.
type call struct {
	Dir  string
	Env  []string
	Name string
	Args []string
}

// step answers one call: it may write to the call's streams and returns what
// the subprocess would have.
type step func(stdout, stderr io.Writer, args []string) error

// fakeExecutor stands in for the subprocess boundary. It records every call,
// and the context it came with, and answers call i with steps[i]; calls past
// the last step succeed with no output.
type fakeExecutor struct {
	steps    []step
	calls    []call
	contexts []context.Context
}

func newFakeExecutor(steps ...step) *fakeExecutor {
	return &fakeExecutor{steps: steps}
}

func (f *fakeExecutor) Run(ctx context.Context, dir string, env []string, stdout io.Writer, stderr io.Writer, name string, args ...string) error {
	index := len(f.calls)
	f.calls = append(f.calls, call{Dir: dir, Env: env, Name: name, Args: args})
	f.contexts = append(f.contexts, ctx)
	if index >= len(f.steps) {
		return nil
	}
	return f.steps[index](stdout, stderr, args)
}

func succeed() step {
	return func(io.Writer, io.Writer, []string) error { return nil }
}

// succeedTimes scripts n calls that all succeed.
func succeedTimes(n int) []step {
	steps := make([]step, n)
	for i := range steps {
		steps[i] = succeed()
	}
	return steps
}

func fail(err error) step {
	return func(io.Writer, io.Writer, []string) error { return err }
}

// printing writes stdout and stderr, then returns err (nil for success).
func printing(stdout, stderr string, err error) step {
	return func(out, errOut io.Writer, _ []string) error {
		_, _ = io.WriteString(out, stdout)
		_, _ = io.WriteString(errOut, stderr)
		return err
	}
}

// exitError is what os/exec returns for a command that exited non-zero,
// reduced to the ExitCode method the runner reads through errors.As.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

func (e exitError) ExitCode() int { return e.code }

// cancelled is a context already cancelled, as an activity's is once
// Temporal cancels it or its heartbeat times out.
func cancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// assertEveryCallCouldBeCancelled checks that each subprocess got the
// caller's cancelled context, so cancelling the activity stops it, rather
// than one of its own that nothing cancels.
func assertEveryCallCouldBeCancelled(t *testing.T, executor *fakeExecutor) {
	t.Helper()
	require.NotEmpty(t, executor.contexts)
	for i, ctx := range executor.contexts {
		assert.ErrorIs(t, ctx.Err(), context.Canceled, "call %d: %v", i, executor.calls[i].Args)
	}
}
