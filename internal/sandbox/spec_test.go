package sandbox_test

import (
	"path/filepath"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/sandbox"
)

// planJob is a template run's plan body: its workspace read-write, its log
// spool read-only, the artifacts directory's group, and a request carrying a
// credential, as requests do.
var planJob = sandbox.Job{
	Activity: "plan",
	Request:  map[string]string{"workspace": "/runs/tenant/run/workspace", "token": "ghp_example-token"},
	Mounts: []sandbox.Mount{
		{Path: "/runs/tenant/run/workspace"},
		{Path: "/runs/tenant/run/logs", ReadOnly: true},
	},
	Groups: []uint32{10001},
}

// bootPlan runs planJob on a runsc stand-in whose body succeeds, with the
// executor's CA mounted into every sandbox, and returns that runsc and the
// runtime.
func bootPlan(t *testing.T) (*fakeRunsc, *sandbox.Runtime) {
	t.Helper()
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", "planned")))
	runtime := runsc.runtime(t)
	runtime.Mounts = []sandbox.Mount{{Path: "/etc/ssl/corp-ca.pem", ReadOnly: true}}
	require.NoError(t, run(runtime, planJob).err)
	return runsc, runtime
}

func TestTheBundleRunscBootsIsExactlyTheDeclaredSandbox(t *testing.T) {
	// The bundle is the sandbox's whole boundary, and tenant code is hostile:
	// compared whole, a field that loosens it fails here, an added one (a
	// hook, a device, a uid mapping, an annotation) as much as a changed one.
	// Without a Network, which needs netlink; network_internal_test.go has
	// the spec with one.
	runsc, _ := bootPlan(t)

	assert.Equal(t, specs.Spec{
		Version: specs.Version,
		Process: &specs.Process{
			// SandboxUID, written out: a change to it, to root say, must fail
			// here rather than pass through the constant.
			User: specs.User{UID: 70000, GID: 70000, AdditionalGids: []uint32{10001}},
			Args: []string{"/usr/local/bin/openplan-executor", "activity", "plan"},
			Env:  []string{"PATH=/usr/bin:/bin", "HOME=/tmp"},
			Cwd:  "/",
			// No capabilities, and no way to gain any.
			Capabilities:    &specs.LinuxCapabilities{},
			NoNewPrivileges: true,
		},
		Root:     &specs.Root{Path: "/opt/openplan/guest", Readonly: true},
		Hostname: "sandbox",
		// No host path but the CA and the job's own two, each read-only
		// exactly where declared, the runtime's before the job's.
		Mounts: []specs.Mount{
			{Destination: "/proc", Type: "proc", Source: "proc"},
			{Destination: "/dev", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "mode=755"}},
			{Destination: "/tmp", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "nodev", "mode=1777"}},
			{Destination: "/etc/ssl/corp-ca.pem", Type: "bind", Source: "/etc/ssl/corp-ca.pem", Options: []string{"rbind", "ro"}},
			{Destination: "/runs/tenant/run/workspace", Type: "bind", Source: "/runs/tenant/run/workspace", Options: []string{"rbind", "rw"}},
			{Destination: "/runs/tenant/run/logs", Type: "bind", Source: "/runs/tenant/run/logs", Options: []string{"rbind", "ro"}},
		},
		Linux: &specs.Linux{
			// No network namespace to join: runsc makes the sandbox one with
			// no network in it.
			Namespaces: []specs.LinuxNamespace{
				{Type: specs.PIDNamespace}, {Type: specs.IPCNamespace},
				{Type: specs.UTSNamespace}, {Type: specs.MountNamespace},
			},
			// Under the parent DelegateCgroups enabled the controllers for.
			CgroupsPath: "/sandboxes/" + runsc.sandboxID(t),
			// From Limits{MemoryMiB: 512, CPUs: 2, Pids: 256}: 512 << 20
			// bytes; swap equal to memory, as cgroup swap counts memory too,
			// so none beyond it; 2 CPUs as 200000us of every 100000us.
			Resources: &specs.LinuxResources{
				Memory: &specs.LinuxMemory{Limit: new(int64(536870912)), Swap: new(int64(536870912))},
				Pids:   &specs.LinuxPids{Limit: 256},
				CPU:    &specs.LinuxCPU{Quota: new(int64(200000)), Period: new(uint64(100000))},
			},
		},
	}, runsc.spec(t))
}

// bootUnlimitedPlan is bootPlan on a runtime told to run without limits, as
// a development machine with no cgroup v2 has it.
func bootUnlimitedPlan(t *testing.T) *fakeRunsc {
	t.Helper()
	runsc := newFakeRunsc(t)
	runsc.sandboxWill(t, "frames", served(t, writes("", "planned")))
	runtime := runsc.runtime(t)
	runtime.Unlimited = true
	require.NoError(t, run(runtime, planJob).err)
	return runsc
}

func TestAnUnlimitedSandboxIsGivenNoCgroupAndNoLimits(t *testing.T) {
	runsc := bootUnlimitedPlan(t)

	spec := runsc.spec(t)
	assert.Empty(t, spec.Linux.CgroupsPath)
	assert.Nil(t, spec.Linux.Resources)
}

// Unlimited loosens the limits and nothing else: the user, the lack of
// capabilities, the read-only root and the namespaces are the boundary
// against tenant code, and stay.
func TestAnUnlimitedSandboxKeepsTheRestOfItsBoundary(t *testing.T) {
	runsc := bootUnlimitedPlan(t)

	spec := runsc.spec(t)
	assert.Equal(t, specs.User{UID: 70000, GID: 70000, AdditionalGids: []uint32{10001}}, spec.Process.User)
	assert.Equal(t, &specs.LinuxCapabilities{}, spec.Process.Capabilities)
	assert.True(t, spec.Process.NoNewPrivileges)
	assert.Equal(t, &specs.Root{Path: "/opt/openplan/guest", Readonly: true}, spec.Root)
	assert.Equal(t, []specs.LinuxNamespace{
		{Type: specs.PIDNamespace}, {Type: specs.IPCNamespace},
		{Type: specs.UTSNamespace}, {Type: specs.MountNamespace},
	}, spec.Linux.Namespaces)
}

// Without the flag runsc makes the sandbox a cgroup of its own choosing, and
// fails on a machine that can't.
func TestRunscIsToldToLeaveCgroupsAloneForAnUnlimitedSandbox(t *testing.T) {
	runsc := bootUnlimitedPlan(t)

	assert.Contains(t, runsc.calls(t)[0], " --network sandbox --ignore-cgroups create ")
}

func TestRunscIsNotToldToLeaveCgroupsAloneOtherwise(t *testing.T) {
	runsc, _ := bootPlan(t)

	assert.NotContains(t, runsc.calls(t)[0], "--ignore-cgroups")
}

func TestTheBundleIsPrivateToTheExecutor(t *testing.T) {
	// The bundle directory 0700, its config.json 0600: it names every host
	// path the sandbox mounts.
	runsc, _ := bootPlan(t)

	assert.Equal(t, "700\n600\n", runsc.read(t, "modes"))
}

func TestRunscRunsTheSandboxOnGVisorsNetworkStackWithItsRootWritesInMemory(t *testing.T) {
	// --network host would hand the sandbox the executor's own network
	// stack; --overlay2 root:memory keeps writes outside the mounts in the
	// sandbox's memory rather than on the guest root.
	runsc, runtime := bootPlan(t)
	id := runsc.sandboxID(t)

	assert.Equal(t,
		"--root "+filepath.Join(runtime.State, "runsc")+" --platform systrap --overlay2 root:memory --network sandbox create --bundle "+filepath.Join(runtime.State, "bundles", id)+" "+id,
		runsc.calls(t)[0])
}

func TestRunCreatesStartsWaitsForAndDeletesTheSandbox(t *testing.T) {
	// The second delete is the one registered before create, for a create
	// that fails halfway; after a clean run it finds nothing.
	runsc, _ := bootPlan(t)

	assert.Equal(t, []string{"create", "start", "wait", "delete", "delete"}, runsc.subcommands(t))
}

func TestTheRequestReachesTheSandboxWholeOnItsStdin(t *testing.T) {
	// The request is the only way a credential reaches a sandbox.
	runsc, _ := bootPlan(t)

	assert.JSONEq(t, `{"workspace":"/runs/tenant/run/workspace","token":"ghp_example-token"}`, runsc.read(t, "stdin"))
}

func TestRunRemovesTheSandboxsBundle(t *testing.T) {
	runsc, runtime := bootPlan(t)

	assert.NoDirExists(t, filepath.Join(runtime.State, "bundles", runsc.sandboxID(t)))
}
