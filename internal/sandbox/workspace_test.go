package sandbox_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// These run as an ordinary user, who can't mount, so their workspaces have no
// quota: plain directories of that user's. sandboxtest checks the quota's
// tmpfs, as root in the executor image.

func TestAWorkspaceAndItsLogsAreDerivedFromTheRunsIdentityAlone(t *testing.T) {
	workspaces := sandbox.Workspaces{Root: "/var/lib/openplan/runs"}

	workspace, workspaceErr := workspaces.Workspace("tenant-1", "run-1")
	logs, logsErr := workspaces.LogsDir("tenant-1", "run-1")

	require.NoError(t, workspaceErr)
	require.NoError(t, logsErr)
	assert.Equal(t, "/var/lib/openplan/runs/tenant-1/run-1/workspace", workspace)
	assert.Equal(t, "/var/lib/openplan/runs/tenant-1/run-1/logs", logs)
}

func TestATenantThatIsNotOnePathComponentHasNoWorkspace(t *testing.T) {
	_, err := sandbox.Workspaces{Root: "/var/lib/openplan/runs"}.Workspace("..", "run-1")

	assert.EqualError(t, err, `tenant: name ".." is not a single path component`)
}

func TestARunThatIsNotOnePathComponentHasNoLogs(t *testing.T) {
	_, err := sandbox.Workspaces{Root: "/var/lib/openplan/runs"}.LogsDir("tenant-1", "../tenant-2/run-1")

	assert.EqualError(t, err, `run: name "../tenant-2/run-1" is not a single path component`)
}

func TestABlankRunRootHasNoWorkspace(t *testing.T) {
	// Joined onto nothing, a run's paths would be relative to wherever the
	// executor happens to run.
	_, err := sandbox.Workspaces{Root: "  "}.Workspace("tenant-1", "run-1")

	assert.EqualError(t, err, "run root is required")
}

func TestRemovingRunDotDotRemovesNoOtherRun(t *testing.T) {
	// Joined unchecked, tenant-1/.. is the run root, every tenant's runs.
	workspaces := sandbox.Workspaces{Root: t.TempDir()}
	other, err := workspaces.Prepare("tenant-2", "run-1")
	require.NoError(t, err)

	err = workspaces.Remove("tenant-1", "..")

	assert.Error(t, err)
	assert.DirExists(t, other)
}

func TestPrepareStartsFromAnEmptyWorkspace(t *testing.T) {
	workspaces := sandbox.Workspaces{Root: t.TempDir()}
	first, err := workspaces.Prepare("tenant-1", "run-1")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(first, "terraform.tfstate"), []byte("{}"), 0o600))

	second, err := workspaces.Prepare("tenant-1", "run-1")

	require.NoError(t, err)
	entries, err := os.ReadDir(second)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestPrepareKeepsTheWorkspacePrivateAndTheRunDirectoryUnlistable(t *testing.T) {
	// The umask is set so the modes are Prepare's own: 0711 lets the sandbox
	// user walk to its workspace without listing anyone's runs, 0700 keeps
	// the workspace its owner's, and 0755 lets a log upload's sandbox read
	// the spool. The umask is process-wide, so nothing here runs in
	// parallel.
	previous := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(previous) })
	root := t.TempDir()

	workspace, err := sandbox.Workspaces{Root: root}.Prepare("tenant-1", "run-1")

	require.NoError(t, err)
	assert.Equal(t, fs.FileMode(0o711), mode(t, filepath.Join(root, "tenant-1", "run-1")))
	assert.Equal(t, fs.FileMode(0o700), mode(t, workspace))
	assert.Equal(t, fs.FileMode(0o755), mode(t, filepath.Join(root, "tenant-1", "run-1", "logs")))
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err)
	return info.Mode().Perm()
}

func TestRemoveLeavesWhatASymlinkInTheWorkspacePointsAt(t *testing.T) {
	workspaces := sandbox.Workspaces{Root: t.TempDir()}
	workspace, err := workspaces.Prepare("tenant-1", "run-1")
	require.NoError(t, err)
	// 0500, so following the link would show in its mode as well as in its
	// file.
	outside := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(outside, "keep"), []byte("not the run's"), 0o600))
	require.NoError(t, os.Chmod(outside, 0o500))
	t.Cleanup(func() { _ = os.Chmod(outside, 0o700) })
	require.NoError(t, os.Symlink(outside, filepath.Join(workspace, "escape")))

	err = workspaces.Remove("tenant-1", "run-1")

	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(outside, "keep"))
	assert.Equal(t, fs.FileMode(0o500), mode(t, outside))
}

func TestRemovingARunNeverPreparedSucceeds(t *testing.T) {
	// Cleanup runs after a run whose prepare failed, or already ran.
	err := sandbox.Workspaces{Root: t.TempDir()}.Remove("tenant-1", "run-1")

	assert.NoError(t, err)
}
