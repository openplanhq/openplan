package sandbox_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestASandboxThatEndsWithoutAResultSaysHowItEndedAndWhatItPrinted(t *testing.T) {
	// runsc wait prints the status rather than exiting with it; 137 is 128 +
	// SIGKILL. The body's stderr went to create's log.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "wait", []byte(`{"exitStatus":137}`))
	runsc.sandboxWill(t, "stderr", []byte("panic: boom\n"))

	got := run(runsc.runtime(t), planJob)

	assert.EqualError(t, got.err, "the activity's sandbox exited without a result (exit status 137): panic: boom")
}

func TestASandboxThatEndsWithoutAResultOrAWaitReportHasAnUnknownStatus(t *testing.T) {
	runsc := newFakeRunsc(t)

	got := run(runsc.runtime(t), planJob)

	assert.EqualError(t, got.err, "the activity's sandbox exited without a result (exit status unknown)")
}

func TestOnlyTheFirstFourKiBOfASandboxsStderrReachTheError(t *testing.T) {
	// The sandbox wrote it, so it is bounded: 4096 bytes, and nothing past.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "stderr", []byte(strings.Repeat("a", 4096)+"PAST-THE-HEAD"))

	got := run(runsc.runtime(t), planJob)

	assert.ErrorContains(t, got.err, ": "+strings.Repeat("a", 4096))
	assert.NotContains(t, got.err.Error(), "PAST-THE-HEAD")
}

func TestASandboxKilledForMemoryFailsWithItsLimit(t *testing.T) {
	// The cgroup's memory.events counts the kernel's OOM kills; the limit is
	// the runtime's 512 MiB.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "memory.events", []byte("low 0\nhigh 0\nmax 12\noom 3\noom_kill 1\n"))

	got := run(runsc.runtime(t), planJob)

	assert.EqualError(t, got.err, "the activity's sandbox ran out of memory (limit 512 MiB)")
}

func TestASandboxThatHitItsMemoryLimitWithoutAKillIsNotReportedAsOutOfMemory(t *testing.T) {
	// oom counts reclaim failures, oom_kill the kills; only a kill fails the
	// run for memory.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "memory.events", []byte("low 0\nhigh 0\nmax 12\noom 3\noom_kill 0\n"))

	got := run(runsc.runtime(t), planJob)

	assert.EqualError(t, got.err, "the activity's sandbox exited without a result (exit status unknown)")
}
