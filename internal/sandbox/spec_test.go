package sandbox_test

import (
	"path/filepath"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// The bundle runsc boots is the sandbox's whole boundary: tenant code is
// hostile, and a field that loosens here loosens every run silently. So each
// security-relevant field is compared whole, against a literal: an added
// capability, mount or namespace change fails the test, not only a removed
// one.

// planJob is a template run's plan body: its workspace read-write, its log
// spool read-only, and the artifacts directory's group.
var planJob = sandbox.Job{
	Activity: "plan",
	Request:  map[string]string{"workspace": "/runs/tenant/run/workspace"},
	Mounts: []sandbox.Mount{
		{Path: "/runs/tenant/run/workspace"},
		{Path: "/runs/tenant/run/logs", ReadOnly: true},
	},
	Groups: []uint32{10001},
}

// bootPlan runs planJob on a runsc stand-in whose body succeeds, with the
// executor's CA mounted into every sandbox, and returns that runsc.
func bootPlan(t *testing.T) *fakeRunsc {
	t.Helper()
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", "planned")))
	runtime := runsc.runtime(t)
	runtime.Mounts = []sandbox.Mount{{Path: "/etc/ssl/corp-ca.pem", ReadOnly: true}}
	require.NoError(t, run(runtime, planJob).err)
	return runsc
}

func TestSandboxProcessHasNoCapabilitiesAndCannotGainAny(t *testing.T) {
	spec := bootPlan(t).spec(t)

	assert.Equal(t, &specs.LinuxCapabilities{}, spec.Process.Capabilities)
	assert.True(t, spec.Process.NoNewPrivileges)
}

func TestSandboxProcessRunsAsTheSandboxUserWithOnlyTheJobsGroups(t *testing.T) {
	// 70000 is SandboxUID, written out: a change to it, to root say, must
	// fail here rather than pass through the constant.
	spec := bootPlan(t).spec(t)

	assert.Equal(t, specs.User{UID: 70000, GID: 70000, AdditionalGids: []uint32{10001}}, spec.Process.User)
}

func TestSandboxBootsFromTheGuestRootReadOnly(t *testing.T) {
	spec := bootPlan(t).spec(t)

	assert.Equal(t, &specs.Root{Path: "/opt/openplan/guest", Readonly: true}, spec.Root)
}

func TestSandboxSeesOnlyItsPrivateFilesystemsTheRuntimesMountsAndTheJobsMounts(t *testing.T) {
	// No host path but the CA and the job's own two; each read-only exactly
	// where declared, and the runtime's before the job's.
	spec := bootPlan(t).spec(t)

	assert.Equal(t, []specs.Mount{
		{Destination: "/proc", Type: "proc", Source: "proc"},
		{Destination: "/dev", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "mode=755"}},
		{Destination: "/tmp", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "nodev", "mode=1777"}},
		{Destination: "/etc/ssl/corp-ca.pem", Type: "bind", Source: "/etc/ssl/corp-ca.pem", Options: []string{"rbind", "ro"}},
		{Destination: "/runs/tenant/run/workspace", Type: "bind", Source: "/runs/tenant/run/workspace", Options: []string{"rbind", "rw"}},
		{Destination: "/runs/tenant/run/logs", Type: "bind", Source: "/runs/tenant/run/logs", Options: []string{"rbind", "ro"}},
	}, spec.Mounts)
}

func TestSandboxWithoutANetworkGetsPrivateNamespacesAndNoNetworkNamespacePath(t *testing.T) {
	// Without a network namespace to join, runsc makes the sandbox one with
	// no network in it; the other four are always the sandbox's own.
	spec := bootPlan(t).spec(t)

	assert.Equal(t, []specs.LinuxNamespace{
		{Type: specs.PIDNamespace}, {Type: specs.IPCNamespace},
		{Type: specs.UTSNamespace}, {Type: specs.MountNamespace},
	}, spec.Linux.Namespaces)
}

func TestSandboxIsLimitedToItsMemoryWithNoSwapItsCPUsAndItsPids(t *testing.T) {
	// From Limits{MemoryMiB: 512, CPUs: 2, Pids: 256}: 512 << 20 bytes, swap
	// equal to memory (cgroup swap counts memory too, so none beyond it), and
	// 2 CPUs as 200000us of every 100000us period.
	spec := bootPlan(t).spec(t)

	assert.Equal(t, &specs.LinuxResources{
		Memory: &specs.LinuxMemory{Limit: new(int64(536870912)), Swap: new(int64(536870912))},
		Pids:   &specs.LinuxPids{Limit: 256},
		CPU:    &specs.LinuxCPU{Quota: new(int64(200000)), Period: new(uint64(100000))},
	}, spec.Linux.Resources)
}

func TestSandboxCgroupIsNamedForItsSandboxUnderTheDelegatedParent(t *testing.T) {
	// Under the parent DelegateCgroups enabled the controllers for, or the
	// limits above would not apply.
	runsc := bootPlan(t)

	assert.Equal(t, "/sandboxes/"+runsc.sandboxID(t), runsc.spec(t).Linux.CgroupsPath)
}

func TestSandboxProcessIsTheJobsBodyWithTheRuntimesEnvironment(t *testing.T) {
	spec := bootPlan(t).spec(t)

	assert.Equal(t, []string{"/usr/local/bin/openplan-executor", "activity", "plan"}, spec.Process.Args)
	assert.Equal(t, []string{"PATH=/usr/bin:/bin", "HOME=/tmp"}, spec.Process.Env)
}

func TestRunscRunsTheSandboxOnGVisorsNetworkStackWithItsRootWritesInMemory(t *testing.T) {
	// --network host would hand the sandbox the executor's own network
	// stack; --overlay2 root:memory keeps writes outside the mounts in the
	// sandbox's memory rather than on the guest root.
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", "planned")))
	runtime := runsc.runtime(t)
	require.NoError(t, run(runtime, planJob).err)
	id := runsc.sandboxID(t)

	assert.Equal(t,
		"--root "+filepath.Join(runtime.State, "runsc")+" --platform systrap --overlay2 root:memory --network sandbox create --bundle "+filepath.Join(runtime.State, "bundles", id)+" "+id,
		runsc.calls(t)[0])
}

func TestRunDeletesTheSandboxAndItsBundle(t *testing.T) {
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", "planned")))
	runtime := runsc.runtime(t)
	require.NoError(t, run(runtime, planJob).err)

	assert.Contains(t, runsc.calls(t), "--root "+filepath.Join(runtime.State, "runsc")+" --platform systrap --overlay2 root:memory --network sandbox delete --force "+runsc.sandboxID(t))
	assert.NoDirExists(t, filepath.Join(runtime.State, "bundles", runsc.sandboxID(t)))
}
