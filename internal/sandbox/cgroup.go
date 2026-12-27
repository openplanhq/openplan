package sandbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// sandboxCgroup is the cgroup, under the executor container's own, that
// every sandbox's cgroup is created in.
const sandboxCgroup = "sandboxes"

// executorCgroup is the leaf, under the container's own cgroup, that the
// container's processes move to.
const executorCgroup = "executor"

// controllers are the ones Limits sets.
const controllers = "+memory +pids +cpu"

// DelegateCgroups readies root, the container's own cgroup2 mount, for runsc
// to create one cgroup per sandbox in, and returns their parent. A
// container's cgroupfs is mounted read-only, and cgroup v2 lets a cgroup give
// controllers to children only once it holds no process itself, so it
// remounts root read-write, moves the container's processes into a leaf, and
// enables the controllers for sandboxCgroup, once checkCgroupNamespace has
// made sure root is the container's and not the host's. The executor calls it
// once at startup and refuses to start if it fails.
func DelegateCgroups(root string) (string, error) {
	self, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	if err := checkCgroupNamespace(string(self)); err != nil {
		return "", err
	}
	if err := unix.Mount("", root, "", unix.MS_REMOUNT|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_RELATIME, ""); err != nil {
		return "", fmt.Errorf("remount %s read-write: %w", root, err)
	}
	return delegate(root)
}

func delegate(root string) (string, error) {
	leaf := filepath.Join(root, executorCgroup)
	if err := os.Mkdir(leaf, 0o755); err != nil && !errors.Is(err, fs.ErrExist) { //nolint:gosec // a cgroup directory
		return "", fmt.Errorf("create the executor's leaf cgroup: %w", err)
	}
	pids, err := os.ReadFile(filepath.Join(root, "cgroup.procs"))
	if err != nil {
		return "", err
	}
	// O_CREATE: cgroupfs makes the file itself; a test's plain directory does
	// not.
	procs, err := os.OpenFile(filepath.Join(leaf, "cgroup.procs"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644) //nolint:gosec // a cgroup file
	if err != nil {
		return "", err
	}
	for pid := range strings.FieldsSeq(string(pids)) {
		// One pid per write: that is how cgroupfs moves a process. One that
		// exited meanwhile is gone already.
		if _, err := procs.WriteString(pid + "\n"); err != nil && !errors.Is(err, syscall.ESRCH) {
			_ = procs.Close()
			return "", fmt.Errorf("move process %s out of the root cgroup: %w", pid, err)
		}
	}
	if err := procs.Close(); err != nil {
		return "", err
	}
	parent := filepath.Join(root, sandboxCgroup)
	if err := os.WriteFile(filepath.Join(root, "cgroup.subtree_control"), []byte(controllers), 0o644); err != nil { //nolint:gosec // a cgroup file
		return "", fmt.Errorf("enable %s: %w", controllers, err)
	}
	if err := os.Mkdir(parent, 0o755); err != nil && !errors.Is(err, fs.ErrExist) { //nolint:gosec // a cgroup directory
		return "", err
	}
	if err := os.WriteFile(filepath.Join(parent, "cgroup.subtree_control"), []byte(controllers), 0o644); err != nil { //nolint:gosec // a cgroup file
		return "", fmt.Errorf("enable %s for sandboxes: %w", controllers, err)
	}
	return "/" + sandboxCgroup, nil
}

// checkCgroupNamespace refuses delegation unless the executor has a cgroup
// namespace of its own, where /proc/self/cgroup names its namespace's root,
// or the leaf delegate moved it to. In the host's namespace the cgroup mount
// is the host's whole hierarchy: delegating would move the host's processes
// into the executor's leaf, and put every sandbox outside the container's
// limits.
func checkCgroupNamespace(procSelfCgroup string) error {
	for line := range strings.SplitSeq(procSelfCgroup, "\n") {
		if cgroup, ok := strings.CutPrefix(line, "0::"); ok {
			if cgroup == "/" || cgroup == "/"+executorCgroup {
				return nil
			}
			return fmt.Errorf("the executor is in cgroup %s, not at the root of a cgroup namespace of its own: give it a private one (Compose: cgroup: private)", cgroup)
		}
	}
	return errors.New("the executor sees no cgroup v2 hierarchy: it needs cgroup v2, in a private cgroup namespace")
}

// MemoryMiB is the memory the executor may use: its cgroup's memory.max, at
// cgroupFS's root, or the machine's memory where that is unlimited, as
// Compose leaves it, or absent, as in a host's own root cgroup.
func MemoryMiB(cgroupFS string) (int64, error) {
	meminfo, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	total, err := memTotalMiB(string(meminfo))
	if err != nil {
		return 0, err
	}
	limit, err := os.ReadFile(filepath.Join(cgroupFS, "memory.max"))
	if errors.Is(err, fs.ErrNotExist) {
		return total, nil
	}
	if err != nil {
		return 0, err
	}
	value := strings.TrimSpace(string(limit))
	if value == "max" {
		return total, nil
	}
	bytes, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("read the executor's memory.max: %w", err)
	}
	// A limit above the machine's memory is no more memory.
	return min(bytes>>20, total), nil
}

// memTotalMiB reads MemTotal, in KiB, from /proc/meminfo's text.
func memTotalMiB(meminfo string) (int64, error) {
	for line := range strings.SplitSeq(meminfo, "\n") {
		if value, ok := strings.CutPrefix(line, "MemTotal:"); ok {
			kib, err := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(value, "kB")), 10, 64)
			if err != nil {
				return 0, fmt.Errorf("read MemTotal: %w", err)
			}
			return kib >> 10, nil
		}
	}
	return 0, errors.New("/proc/meminfo has no MemTotal")
}
