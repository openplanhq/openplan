package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// SandboxUID is the unprivileged user every sandbox's process runs as, and so
// the owner of everything a sandbox writes.
const SandboxUID = 70000

// Workspaces lays out each run's directory under Root: workspace/, which the
// run's sandboxes share, and logs/ beside it, where the worker spools output
// that no sandbox running tofu mounts. Root is ephemeral storage, so an
// executor that restarts starts with none.
type Workspaces struct {
	Root string
	// SizeMiB is each workspace's size: Prepare mounts a tmpfs of its own
	// there, so a run that fills its workspace gets ENOSPC and the runs
	// beside it notice nothing (#505). Zero leaves the workspace a plain
	// directory under Root, the current user's, as tests off root need.
	SizeMiB int64
}

func (w Workspaces) runDir(tenant, run string) (string, error) {
	if strings.TrimSpace(w.Root) == "" {
		return "", errors.New("run root is required")
	}
	if err := checkName(tenant); err != nil {
		return "", fmt.Errorf("tenant: %w", err)
	}
	if err := checkName(run); err != nil {
		return "", fmt.Errorf("run: %w", err)
	}
	return filepath.Join(w.Root, tenant, run), nil
}

// Workspace is the run's workspace, derived from its identity alone.
func (w Workspaces) Workspace(tenant, run string) (string, error) {
	dir, err := w.runDir(tenant, run)
	return filepath.Join(dir, "workspace"), err
}

// LogsDir is where the worker spools the run's command output. It is outside
// the workspace's quota, so a run that fills its workspace still logs why.
func (w Workspaces) LogsDir(tenant, run string) (string, error) {
	dir, err := w.runDir(tenant, run)
	return filepath.Join(dir, "logs"), err
}

// inodesPerMiB is ext4's default ratio, an inode per 16 KiB. A tmpfs's inodes
// are kernel memory its size doesn't count, about 1 KiB each through gVisor
// (measured for #505), so without a bound a run making millions of empty
// files would hold memory past its quota.
const inodesPerMiB = 64

// Prepare lays out a fresh run directory, removing whatever an earlier
// attempt left, and gives the workspace to SandboxUID, on a tmpfs of SizeMiB.
func (w Workspaces) Prepare(tenant, run string) (string, error) {
	if err := w.Remove(tenant, run); err != nil {
		return "", err
	}
	dir, err := w.runDir(tenant, run)
	if err != nil {
		return "", err
	}
	// 0711: SandboxUID walks down to its own workspace, but lists no one's.
	if err := os.MkdirAll(dir, 0o711); err != nil { //nolint:gosec // see above
		return "", fmt.Errorf("create the run directory: %w", err)
	}
	workspace := filepath.Join(dir, "workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		return "", fmt.Errorf("create the workspace: %w", err)
	}
	// 0755: UploadLog's sandbox reads the spool as SandboxUID.
	if err := os.Mkdir(filepath.Join(dir, "logs"), 0o755); err != nil { //nolint:gosec // see above
		return "", fmt.Errorf("create the log spool: %w", err)
	}
	if w.SizeMiB == 0 {
		return workspace, nil
	}
	// Not noexec: providers are programs tofu installs here. The owner and
	// mode are the mount's own root's, so nothing needs chowning.
	options := fmt.Sprintf("size=%dm,nr_inodes=%d,mode=0700,uid=%d,gid=%d", w.SizeMiB, w.SizeMiB*inodesPerMiB, SandboxUID, SandboxUID)
	if err := unix.Mount("tmpfs", workspace, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, options); err != nil {
		return "", fmt.Errorf("mount the workspace's %d MiB: %w", w.SizeMiB, err)
	}
	return workspace, nil
}

// Remove deletes a run's directory. Unmounting the workspace drops everything
// the run wrote at once, whatever it did to the modes, which root could not
// delete file by file without the capabilities the executor doesn't keep.
func (w Workspaces) Remove(tenant, run string) error {
	dir, err := w.runDir(tenant, run)
	if err != nil {
		return err
	}
	if w.SizeMiB > 0 {
		// Detached, so a sandbox still holding a file can't keep the run
		// directory; the memory goes with the last file. EINVAL and ENOENT:
		// Prepare never got as far as mounting it.
		err := unix.Unmount(filepath.Join(dir, "workspace"), unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW)
		if err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("unmount the workspace: %w", err)
		}
	}
	return os.RemoveAll(dir)
}

// Explain is err, from a sandbox that wrote to the run's workspace, saying
// the workspace ran out of space when it did. What a command meeting its
// quota prints is "no space left on device" at best, and a bare "I/O error"
// from some (busybox's head, measured for #505).
func (w Workspaces) Explain(tenant, run string, err error) error {
	workspace, pathErr := w.Workspace(tenant, run)
	var stat unix.Statfs_t
	if err == nil || w.SizeMiB == 0 || pathErr != nil || unix.Statfs(workspace, &stat) != nil || !full(stat) {
		return err
	}
	return fmt.Errorf("the run's workspace ran out of space (limit %d MiB): %w", w.SizeMiB, err)
}

// full reports whether a workspace has no room for another file. A write
// refused at the quota can leave a block or an inode free (measured), so
// full is under 1 MiB or 64 inodes left, about what one more file needs.
func full(stat unix.Statfs_t) bool {
	free := stat.Bavail * uint64(stat.Bsize) //nolint:gosec // a block size is positive
	return free < 1<<20 || stat.Ffree < 64
}
