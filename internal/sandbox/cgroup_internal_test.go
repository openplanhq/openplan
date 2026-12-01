package sandbox

// Internal: DelegateCgroups reads this process's own /proc/self/cgroup and
// remounts cgroupfs, which an ordinary user can't. checkCgroupNamespace and
// delegate are what it runs on those, and carry its logic; delegate takes a
// plain directory in cgroupfs's place.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDelegationIsAllowedAtTheRootOfAPrivateCgroupNamespace(t *testing.T) {
	assert.NoError(t, checkCgroupNamespace("0::/\n"))
}

func TestDelegationIsAllowedAgainFromTheExecutorsOwnLeaf(t *testing.T) {
	// Where a restarted executor's processes are, once delegate moved them.
	assert.NoError(t, checkCgroupNamespace("0::/executor\n"))
}

func TestDelegationIsRefusedInTheHostsCgroupNamespace(t *testing.T) {
	// Here the mount is the host's whole hierarchy: delegating would move
	// the host's processes, and put sandboxes outside the container's limits.
	err := checkCgroupNamespace("0::/system.slice/docker-4f2a.scope\n")

	assert.ErrorContains(t, err, "the executor is in cgroup /system.slice/docker-4f2a.scope, not at the root of a cgroup namespace of its own")
}

func TestDelegationIsRefusedInACgroupNamedLikeTheLeafButNotIt(t *testing.T) {
	assert.Error(t, checkCgroupNamespace("0::/executor/nested\n"))
}

func TestDelegationIsRefusedWithoutCgroupV2(t *testing.T) {
	err := checkCgroupNamespace("12:memory:/docker/4f2a\n11:pids:/docker/4f2a\n")

	assert.EqualError(t, err, "the executor sees no cgroup v2 hierarchy: it needs cgroup v2, in a private cgroup namespace")
}

// cgroupRoot is a directory standing in for the container's cgroup2 mount,
// holding procs.
func cgroupRoot(t *testing.T, procs string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "cgroup.procs"), []byte(procs), 0o600))
	return root
}

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(content)
}

func TestDelegationMovesTheContainersProcessesIntoTheExecutorsLeaf(t *testing.T) {
	// cgroup v2 gives children controllers only from a cgroup holding no
	// process, so every one moves, one pid per write.
	root := cgroupRoot(t, "1\n42\n")

	parent, err := delegate(root)

	require.NoError(t, err)
	assert.Equal(t, "/sandboxes", parent)
	assert.Equal(t, "1\n42\n", read(t, filepath.Join(root, "executor", "cgroup.procs")))
}

func TestDelegationEnablesTheLimitsControllersForTheSandboxesAndTheirChildren(t *testing.T) {
	// Memory, pids and cpu are what Limits sets; without them enabled at
	// both levels a sandbox's cgroup can't hold its limits.
	root := cgroupRoot(t, "1\n")

	_, err := delegate(root)

	require.NoError(t, err)
	assert.Equal(t, "+memory +pids +cpu", read(t, filepath.Join(root, "cgroup.subtree_control")))
	assert.Equal(t, "+memory +pids +cpu", read(t, filepath.Join(root, "sandboxes", "cgroup.subtree_control")))
}

func TestDelegationCanRunAgainOnACgroupItAlreadyDelegated(t *testing.T) {
	// An executor that restarts in the same container finds its leaf and the
	// sandboxes' parent already made.
	root := cgroupRoot(t, "1\n")
	_, err := delegate(root)
	require.NoError(t, err)

	parent, err := delegate(root)

	require.NoError(t, err)
	assert.Equal(t, "/sandboxes", parent)
}
