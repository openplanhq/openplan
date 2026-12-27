package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// SandboxUID is the unprivileged user every sandbox's process runs as, and so
// the owner of everything a sandbox writes. Nothing outside a sandbox runs as
// it except the cleanup that deletes what it wrote.
const SandboxUID = 70000

// Workspaces lays out each run's directory under Root: workspace/, which the
// run's sandboxes share, and logs/ beside it, where the worker spools output
// that no sandbox running tofu mounts. Root is ephemeral storage, so an
// executor that restarts starts with none.
type Workspaces struct {
	Root string
	// SizeMiB, when set, is each workspace's own size: Prepare mounts a tmpfs
	// there, so a run that fills its workspace gets ENOSPC and the runs beside
	// it notice nothing (#505). Zero leaves the workspace a plain directory,
	// which shares Root's space with every other run.
	SizeMiB int64
}

// inodesPerMiB is ext4's default ratio, an inode per 16 KiB. A tmpfs's inodes
// are kernel memory its size doesn't count, about 1 KiB each through gVisor
// (measured for #505), so without a bound a run making millions of empty
// files would hold memory past its size.
const inodesPerMiB = 64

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

// Check makes the run root and refuses one mounted noexec, as Docker mounts
// a tmpfs by default. Providers are programs tofu installs in the workspace,
// and gVisor can't map a program from a noexec mount, so every provider would
// segfault as it starts. The executor calls it once at startup.
func (w Workspaces) Check() error {
	if err := os.MkdirAll(w.Root, 0o755); err != nil { //nolint:gosec // run directories below are 0711
		return err
	}
	var stat unix.Statfs_t
	if err := unix.Statfs(w.Root, &stat); err != nil {
		return err
	}
	if noexec(stat.Flags) {
		return fmt.Errorf("%s is mounted noexec, so providers can't run there: mount it with exec (Compose tmpfs: add exec to its options)", w.Root)
	}
	return nil
}

func noexec(flags int64) bool { return flags&unix.ST_NOEXEC != 0 }

// Workspace is the run's workspace, derived from its identity alone.
func (w Workspaces) Workspace(tenant, run string) (string, error) {
	dir, err := w.runDir(tenant, run)
	return filepath.Join(dir, "workspace"), err
}

// LogsDir is where the worker spools the run's command output. It is outside
// a sized workspace, so a run that fills its own still logs why.
func (w Workspaces) LogsDir(tenant, run string) (string, error) {
	dir, err := w.runDir(tenant, run)
	return filepath.Join(dir, "logs"), err
}

// Prepare lays out a fresh run directory, removing whatever an earlier
// attempt left, and hands the workspace to SandboxUID.
func (w Workspaces) Prepare(ctx context.Context, tenant, run string) (string, error) {
	if err := w.Remove(ctx, tenant, run); err != nil {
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
	if w.SizeMiB > 0 {
		// Not noexec: providers are programs tofu installs here. The owner and
		// mode are the mount's own root's; the directory under it stays root's.
		options := fmt.Sprintf("size=%dm,nr_inodes=%d,mode=0700,uid=%d,gid=%d", w.SizeMiB, w.SizeMiB*inodesPerMiB, SandboxUID, SandboxUID)
		if err := unix.Mount("tmpfs", workspace, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, options); err != nil {
			return "", fmt.Errorf("mount the workspace's %d MiB: %w", w.SizeMiB, err)
		}
		return workspace, nil
	}
	// Off root, in tests, the workspace stays the current user's.
	if os.Geteuid() == 0 {
		if err := os.Chown(workspace, SandboxUID, SandboxUID); err != nil {
			return "", fmt.Errorf("hand the workspace to the sandbox user: %w", err)
		}
	}
	return workspace, nil
}

// Remove deletes a run's directory. The workspace's contents are SandboxUID's,
// in a directory root cannot enter without capabilities the executor doesn't
// keep, so they are deleted as SandboxUID first.
func (w Workspaces) Remove(ctx context.Context, tenant, run string) error {
	dir, err := w.runDir(tenant, run)
	if err != nil {
		return err
	}
	workspace := filepath.Join(dir, "workspace")
	if w.SizeMiB > 0 {
		// Unmounting drops everything the run wrote at once, whatever it did to
		// the modes, and leaves root's own empty directory. Detached, so a
		// sandbox still holding a file can't keep the run directory; the memory
		// goes with the last file. EINVAL and ENOENT: Prepare never got as far
		// as mounting it.
		err := unix.Unmount(workspace, unix.MNT_DETACH|unix.UMOUNT_NOFOLLOW)
		if err != nil && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("unmount the workspace: %w", err)
		}
		return os.RemoveAll(dir)
	}
	if _, err := os.Lstat(workspace); err == nil {
		// Tenant code owns every directory here, the workspace included, so it
		// can take away the write or search access deleting their entries
		// needs. Give it back first: one directory at a time (\;) and before
		// find descends into it, which a single pass can't do, since -delete
		// makes find work depth first. Symlinks aren't directories to find, so
		// nothing outside the workspace is touched.
		if err := asSandboxUser(ctx, "find", workspace, "-type", "d", "!", "-perm", "-0700", "-exec", "chmod", "u+rwx", "{}", ";"); err != nil {
			return fmt.Errorf("unlock the workspace: %w", err)
		}
		if err := asSandboxUser(ctx, "find", workspace, "-mindepth", "1", "-delete"); err != nil {
			return fmt.Errorf("empty the workspace: %w", err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.RemoveAll(dir)
}

// asSandboxUser runs a command on a workspace as SandboxUID, its owner. Off
// root, in tests, it runs as the current user, who owns the workspace there.
func asSandboxUser(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // our own find and chmod, on a workspace derived from checked IDs under the run root
	if os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: SandboxUID, Gid: SandboxUID}}
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

// Explain is err, from a sandbox that wrote to the run's workspace, saying
// the workspace ran out of its own size when it did. What a command meeting
// that size prints is "no space left on device" at best, and a bare "I/O
// error" from some (busybox's head, measured for #505).
func (w Workspaces) Explain(tenant, run string, err error) error {
	workspace, pathErr := w.Workspace(tenant, run)
	var stat unix.Statfs_t
	if err == nil || w.SizeMiB == 0 || pathErr != nil || unix.Statfs(workspace, &stat) != nil || !full(stat) {
		return err
	}
	return fmt.Errorf("the run's workspace ran out of space (limit %d MiB): %w", w.SizeMiB, err)
}

// full reports whether a sized workspace has no room for another file. A write
// refused at the limit can leave a block or an inode free (measured), so full
// is under 1 MiB or 64 inodes left, about what one more file needs.
func full(stat unix.Statfs_t) bool {
	free := stat.Bavail * uint64(stat.Bsize) //nolint:gosec // a block size is positive
	return free < 1<<20 || stat.Ffree < 64
}
