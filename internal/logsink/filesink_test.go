package logsink_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/logsink"
)

// The filesystem is FileSink's contract: the spool file it opens is what the
// flusher tails and UploadLog uploads, so these tests use a real directory.

func TestFileNameIsTheLogNameWithTheLogExtension(t *testing.T) {
	assert.Equal(t, "plan-1.log", logsink.FileName("plan-1"))
}

func TestOpenWritesTheLogInsideTheSinksDirectory(t *testing.T) {
	dir := t.TempDir()

	file, err := logsink.NewFileSink(dir).Open("plan-1.log")
	require.NoError(t, err)
	_, err = file.Write([]byte("Plan: 1 to add\n"))
	require.NoError(t, err)
	require.NoError(t, file.Close())

	content, err := os.ReadFile(filepath.Join(dir, "plan-1.log"))
	require.NoError(t, err)
	assert.Equal(t, "Plan: 1 to add\n", string(content))
}

func TestOpenAppendsToALogThatAlreadyHasOutput(t *testing.T) {
	// Reopening must never truncate: the flusher's offset into the file, and
	// the stream it has published, assume the bytes before it stay put.
	dir := t.TempDir()
	sink := logsink.NewFileSink(dir)
	first, err := sink.Open("plan-1.log")
	require.NoError(t, err)
	_, err = first.Write([]byte("first\n"))
	require.NoError(t, err)
	require.NoError(t, first.Close())

	second, err := sink.Open("plan-1.log")
	require.NoError(t, err)
	_, err = second.Write([]byte("second\n"))
	require.NoError(t, err)
	require.NoError(t, second.Close())

	content, err := os.ReadFile(filepath.Join(dir, "plan-1.log"))
	require.NoError(t, err)
	assert.Equal(t, "first\nsecond\n", string(content))
}

func TestOpenRefusesANameThatClimbsOutOfTheDirectory(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "logs")
	require.NoError(t, os.Mkdir(dir, 0o755))

	_, err := logsink.NewFileSink(dir).Open("../escape.log")

	require.Error(t, err)
	assert.NoFileExists(t, filepath.Join(parent, "escape.log"))
}

func TestOpenRefusesANameThatIsNotOnePathSegment(t *testing.T) {
	// Each of these names a file other than <dir>/<name>, or no file at all.
	tests := []struct {
		name     string
		fileName string
	}{
		{"empty", ""},
		{"blank", "  "},
		{"current directory", "."},
		{"parent directory", ".."},
		{"absolute path", "/etc/passwd"},
		{"subdirectory", "nested/plan-1.log"},
		{"climbs out after a subdirectory", "nested/../../plan-1.log"},
		{"leading dot segment", "./plan-1.log"},
		{"trailing separator", "plan-1.log/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := logsink.NewFileSink(t.TempDir()).Open(tt.fileName)

			assert.Error(t, err)
		})
	}
}

func TestOpenRefusesASinkWithNoDirectory(t *testing.T) {
	// An empty dir would put the log in the process's working directory.
	_, err := logsink.NewFileSink("").Open("plan-1.log")

	assert.Error(t, err)
}
