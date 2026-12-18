package activities

// Internal: the cap is 64 MiB in production, too much to write through
// RunTerraform in a test, so the writer is tested with a limit of its own.

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCappedWriterPassesWritesThroughUpToTheLimit(t *testing.T) {
	log := &logBuffer{}
	writer := newCappedWriter(log, 10)

	_, err := writer.Write([]byte("0123456789"))

	require.NoError(t, err)
	assert.Equal(t, "0123456789", log.String())
}

func TestCappedWriterCutsTheWriteThatCrossesTheLimitAndMarksItOnce(t *testing.T) {
	log := &logBuffer{}
	writer := newCappedWriter(log, 10)

	_, errFirst := writer.Write([]byte("0123456789abc"))
	_, errSecond := writer.Write([]byte("dropped"))

	require.NoError(t, errFirst)
	require.NoError(t, errSecond)
	assert.Equal(t, "0123456789"+truncatedMarker, log.String())
}

// The sandbox's stream must keep draining past the cap, or a command that
// writes without end blocks instead of finishing.
func TestCappedWriterReportsDroppedWritesAsComplete(t *testing.T) {
	writer := newCappedWriter(&logBuffer{}, 4)
	_, err := writer.Write([]byte("0123 past the cap"))
	require.NoError(t, err)

	n, err := writer.Write([]byte("dropped"))

	require.NoError(t, err)
	assert.Equal(t, len("dropped"), n)
}

// failingLog is a destination whose disk is full.
type failingLog struct{}

func (failingLog) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }
func (failingLog) Close() error              { return nil }

func TestCappedWriterReportsAFailedWrite(t *testing.T) {
	writer := newCappedWriter(failingLog{}, 10)

	_, err := writer.Write([]byte("0123"))

	require.ErrorContains(t, err, "no space left on device")
}

// A spool cut inside an error ends with the cap's marker, which is ours, not
// what the command said (#538).
func TestCommandErrorEndsBeforeTheTruncationMarker(t *testing.T) {
	log := &logBuffer{}
	writer := newCappedWriter(log, 20)
	_, err := writer.Write([]byte("Error: quota exceeded for the account\n"))
	require.NoError(t, err)

	assert.Equal(t, "Error: quota exceede", commandError(log.Bytes()))
}
