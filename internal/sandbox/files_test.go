package sandbox_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// Tenant code made everything in a workspace, so these tests make the
// workspace hostile on a real filesystem: what os.Root and open(2) do with a
// symlink or a FIFO is the behaviour under test, and no fake has it. A
// regression to following or blocking on a FIFO would hang; go test's
// -timeout ends it with every goroutine's stack.

// workspaceWith makes a workspace holding files, and returns it.
func workspaceWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return dir
}

// outsideSecret is a file outside any workspace, as /proc/self/environ is.
func outsideSecret(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "environ")
	require.NoError(t, os.WriteFile(path, []byte("S3_SECRET_ACCESS_KEY=worker-secret-9c1e"), 0o600))
	return path
}

func TestReadFilesReadsTheNamedFilesAndSkipsMissingOnes(t *testing.T) {
	dir := workspaceWith(t, map[string]string{"tfplan": "plan bytes", "other": "unasked"})

	files, err := sandbox.ReadFiles(dir, []string{"tfplan", "missing.lock.hcl"})

	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"tfplan": []byte("plan bytes")}, files)
}

func TestReadFilesRefusesASymlinkOutOfTheWorkspace(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Symlink(outsideSecret(t), filepath.Join(dir, "tfplan")))

	files, err := sandbox.ReadFiles(dir, []string{"tfplan"})

	assert.ErrorContains(t, err, "read tfplan")
	assert.Nil(t, files)
}

func TestReadFilesRefusesAFIFOWithoutWaitingForAWriter(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "tfplan"), 0o600))

	_, err := sandbox.ReadFiles(dir, []string{"tfplan"})

	assert.EqualError(t, err, "read tfplan: not a regular file")
}

func TestReadFilesRefusesADirectory(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "tfplan"), 0o700))

	_, err := sandbox.ReadFiles(dir, []string{"tfplan"})

	assert.EqualError(t, err, "read tfplan: not a regular file")
}

func TestReadFilesRefusesANameThatIsNotOnePathComponent(t *testing.T) {
	t.Run("parent", readFilesRefuses("../tfplan"))
	t.Run("nested", readFilesRefuses("sub/tfplan"))
	t.Run("dot dot", readFilesRefuses(".."))
	t.Run("dot", readFilesRefuses("."))
	t.Run("empty", readFilesRefuses(""))
	t.Run("absolute", readFilesRefuses("/etc/passwd"))
}

// readFilesRefuses is a test that ReadFiles refuses name in a workspace
// holding tfplan.
func readFilesRefuses(name string) func(*testing.T) {
	return func(t *testing.T) {
		dir := workspaceWith(t, map[string]string{"tfplan": "plan bytes"})

		_, err := sandbox.ReadFiles(dir, []string{name})

		assert.ErrorContains(t, err, "is not a single path component")
	}
}

func TestWriteFilesReplacesWhatIsThere(t *testing.T) {
	// The old content is longer, so a write that didn't truncate would
	// leave its tail.
	dir := workspaceWith(t, map[string]string{"tfplan": "an older, longer plan"})

	err := sandbox.WriteFiles(dir, map[string][]byte{"tfplan": []byte("new plan")})

	require.NoError(t, err)
	written, err := os.ReadFile(filepath.Join(dir, "tfplan"))
	require.NoError(t, err)
	assert.Equal(t, "new plan", string(written))
}

func TestWriteFilesCreatesFilesOnlyTheirOwnerCanRead(t *testing.T) {
	// 0600: a plan holds the run's resolved variables, secrets among them.
	dir := t.TempDir()

	err := sandbox.WriteFiles(dir, map[string][]byte{"tfplan": []byte("plan bytes")})

	require.NoError(t, err)
	info, err := os.Stat(filepath.Join(dir, "tfplan"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWriteFilesDoesNotWriteThroughASymlinkOutOfTheWorkspace(t *testing.T) {
	dir := t.TempDir()
	secret := outsideSecret(t)
	require.NoError(t, os.Symlink(secret, filepath.Join(dir, "tfplan")))

	err := sandbox.WriteFiles(dir, map[string][]byte{"tfplan": []byte("overwritten")})

	assert.ErrorContains(t, err, "write tfplan")
	written, err := os.ReadFile(secret)
	require.NoError(t, err)
	assert.Equal(t, "S3_SECRET_ACCESS_KEY=worker-secret-9c1e", string(written))
}

func TestWriteFilesDoesNotCreateAFileThroughADanglingSymlinkOutOfTheWorkspace(t *testing.T) {
	// O_CREATE would otherwise make the link's target, wherever it points.
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "planted")
	require.NoError(t, os.Symlink(target, filepath.Join(dir, "tfplan")))

	err := sandbox.WriteFiles(dir, map[string][]byte{"tfplan": []byte("plan bytes")})

	assert.ErrorContains(t, err, "write tfplan")
	assert.NoFileExists(t, target)
}

func TestWriteFilesRefusesAFIFOWithoutWaitingForAReader(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, syscall.Mkfifo(filepath.Join(dir, "tfplan"), 0o600))

	err := sandbox.WriteFiles(dir, map[string][]byte{"tfplan": []byte("plan bytes")})

	assert.ErrorContains(t, err, "write tfplan")
}

func TestWriteFilesRefusesAFIFOThatHasAReader(t *testing.T) {
	// With a reader, as tenant code could keep one, the open succeeds, so
	// only the file's type stops the write going to that reader.
	dir := t.TempDir()
	fifo := filepath.Join(dir, "tfplan")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	reader, err := os.OpenFile(fifo, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })

	err = sandbox.WriteFiles(dir, map[string][]byte{"tfplan": []byte("plan bytes")})

	assert.EqualError(t, err, "write tfplan: not a regular file")
}

func TestWriteFilesRefusesANameOutsideTheWorkspace(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "workspace")
	require.NoError(t, os.Mkdir(dir, 0o700))

	err := sandbox.WriteFiles(dir, map[string][]byte{"../escaped": []byte("plan bytes")})

	assert.ErrorContains(t, err, "is not a single path component")
	assert.NoFileExists(t, filepath.Join(parent, "escaped"))
}
