package sandbox_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// cgroupWithMemoryMax is a cgroup2 directory whose memory.max reads limit.
func cgroupWithMemoryMax(t *testing.T, limit string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "memory.max"), []byte(limit+"\n"), 0o600))
	return dir
}

func TestTheExecutorsMemoryIsItsCgroupsLimit(t *testing.T) {
	// 1073741824 bytes is 1024 MiB, less than any machine that runs this.
	memory, err := sandbox.MemoryMiB(cgroupWithMemoryMax(t, "1073741824"))

	require.NoError(t, err)
	assert.Equal(t, int64(1024), memory)
}

// Compose sets no limit, so memory.max reads "max", and the executor may use
// the machine's memory, as where there is no memory.max at all.
func TestAnExecutorWithoutALimitHasTheMachinesMemory(t *testing.T) {
	unlimited, err := sandbox.MemoryMiB(cgroupWithMemoryMax(t, "max"))
	machine, machineErr := sandbox.MemoryMiB(t.TempDir())

	require.NoError(t, err)
	require.NoError(t, machineErr)
	assert.Equal(t, machine, unlimited)
}

func TestAMemoryMaxThatIsNoNumberIsAnError(t *testing.T) {
	_, err := sandbox.MemoryMiB(cgroupWithMemoryMax(t, "lots"))

	assert.ErrorContains(t, err, "memory.max")
}
