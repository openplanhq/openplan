package sandbox

// Internal: the sandbox network's addressing, rules and resolver
// configuration are computed here and handed to netlink, nft and every
// sandbox, which an ordinary user can't drive. These pure functions are the
// units; the kernel side is sandboxtest's.

import (
	"net/netip"
	"testing"

	specs "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// takeAll takes addresses from pool until it refuses, and returns them and
// the refusal.
func takeAll(pool *addressPool) ([]netip.Addr, error) {
	var taken []netip.Addr
	for {
		addr, err := pool.take()
		if err != nil {
			return taken, err
		}
		taken = append(taken, addr)
	}
}

func TestTheAddressPoolHandsOutOnlyTheSubnetsHostsPastTheGateway(t *testing.T) {
	// A /29 is .0 to .7: .0 the network, .1 the gateway (the relay's
	// address), .7 broadcast, so .2 to .6 are the sandboxes'.
	pool := newAddressPool(netip.MustParsePrefix("10.237.0.0/29"))

	taken, err := takeAll(pool)

	assert.Equal(t, []netip.Addr{
		netip.MustParseAddr("10.237.0.2"), netip.MustParseAddr("10.237.0.3"),
		netip.MustParseAddr("10.237.0.4"), netip.MustParseAddr("10.237.0.5"),
		netip.MustParseAddr("10.237.0.6"),
	}, taken)
	assert.EqualError(t, err, "every address in the sandbox subnet 10.237.0.0/29 is taken")
}

func TestAnAddressGivenBackIsTheNextTaken(t *testing.T) {
	pool := newAddressPool(netip.MustParsePrefix("10.237.0.0/29"))
	_, err := takeAll(pool)
	require.Error(t, err)
	pool.give(netip.MustParseAddr("10.237.0.4"))

	addr, err := pool.take()

	require.NoError(t, err)
	assert.Equal(t, netip.MustParseAddr("10.237.0.4"), addr)
}

func TestAHostLinkNameFitsLinuxsFifteenBytes(t *testing.T) {
	// A sandbox ID is "openplan-" and 24 hex digits; "op" and the last 12 is
	// 14 bytes, and unique as long as the IDs' tails are.
	assert.Equal(t, "opcdef01234567", hostLinkName("openplan-0123456789abcdef01234567"))
}

func TestTheNftablesTableNATsSandboxesRedirectsTheirDNSAndDropsTrafficBetweenThem(t *testing.T) {
	// Written out whole: a rule that loosens, the drop between sandboxes
	// above all, must fail here.
	rules := natRules("opsb0", netip.MustParsePrefix("10.237.0.0/24"), netip.MustParseAddr("10.237.0.1"), 1053)

	assert.Equal(t, `table ip openplan_sandbox
delete table ip openplan_sandbox
table ip openplan_sandbox {
	chain prerouting {
		type nat hook prerouting priority dstnat; policy accept;
		iifname "opsb0" ip daddr 10.237.0.1 meta l4proto { tcp, udp } th dport 53 redirect to :1053
	}
	chain postrouting {
		type nat hook postrouting priority srcnat; policy accept;
		ip saddr 10.237.0.0/24 oifname != "opsb0" masquerade
	}
	chain forward {
		type filter hook forward priority filter; policy accept;
		iifname "opsb0" oifname "opsb0" drop
	}
}
`, rules)
}

func TestASandboxsOnlyNameserverIsTheGatewayWithTheExecutorsSearchAndOptions(t *testing.T) {
	// Docker's embedded resolver, 127.0.0.11, is on the executor's loopback,
	// which a sandbox can't reach; the relay on the gateway asks it instead.
	executor := []byte("nameserver 127.0.0.11\nsearch corp.example\noptions ndots:0\n")

	conf := sandboxResolvConf(executor, netip.MustParseAddr("10.237.0.1"))

	assert.Equal(t, "nameserver 10.237.0.1\nsearch corp.example\noptions ndots:0\n", string(conf))
}

func TestTheRelayAsksEachOfTheExecutorsNameserversOnPort53(t *testing.T) {
	// A commented-out nameserver is not one; IPv6 needs its brackets to
	// take a port.
	executor := []byte("# nameserver 9.9.9.9\nnameserver 127.0.0.11\nnameserver ::1\nsearch corp.example\n")

	assert.Equal(t, []string{"127.0.0.11:53", "[::1]:53"}, resolvers(executor))
}

func TestTheBundleOfASandboxOnTheNetworkIsExactlyTheDeclaredSandbox(t *testing.T) {
	// The executor always runs with a Network, so this is the production
	// bundle, compared whole as spec_test.go compares the one without.
	// Internal because only Network.attach, through netlink, gives Run a
	// namespace. resolv.conf is one file every sandbox mounts, so written to
	// by one it would steer all their DNS: read-only.
	runtime := &Runtime{
		GuestRoot: "/opt/openplan/guest", Cgroups: "/sandboxes",
		Limits: Limits{MemoryMiB: 512, CPUs: 2, Pids: 256},
		Env:    []string{"PATH=/usr/bin:/bin", "HOME=/tmp"},
		Mounts: []Mount{{Path: "/etc/ssl/corp-ca.pem", ReadOnly: true}},
	}
	job := Job{Activity: "plan", Mounts: []Mount{{Path: "/runs/tenant/run/workspace"}}, Groups: []uint32{10001}}
	network := sandboxNetwork{Namespace: "/state/netns/openplan-1", ResolvConf: "/state/resolv.conf"}

	spec := runtime.spec(job, "openplan-1", network)

	assert.Equal(t, &specs.Spec{
		Version: specs.Version,
		Process: &specs.Process{
			User:            specs.User{UID: 70000, GID: 70000, AdditionalGids: []uint32{10001}},
			Args:            []string{"/usr/local/bin/openplan-executor", "activity", "plan"},
			Env:             []string{"PATH=/usr/bin:/bin", "HOME=/tmp"},
			Cwd:             "/",
			Capabilities:    &specs.LinuxCapabilities{},
			NoNewPrivileges: true,
		},
		Root:     &specs.Root{Path: "/opt/openplan/guest", Readonly: true},
		Hostname: "sandbox",
		Mounts: []specs.Mount{
			{Destination: "/proc", Type: "proc", Source: "proc"},
			{Destination: "/dev", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "mode=755"}},
			{Destination: "/tmp", Type: "tmpfs", Source: "tmpfs", Options: []string{"nosuid", "nodev", "mode=1777"}},
			{Destination: "/etc/resolv.conf", Type: "bind", Source: "/state/resolv.conf", Options: []string{"rbind", "ro"}},
			{Destination: "/etc/ssl/corp-ca.pem", Type: "bind", Source: "/etc/ssl/corp-ca.pem", Options: []string{"rbind", "ro"}},
			{Destination: "/runs/tenant/run/workspace", Type: "bind", Source: "/runs/tenant/run/workspace", Options: []string{"rbind", "rw"}},
		},
		Linux: &specs.Linux{
			Namespaces: []specs.LinuxNamespace{
				{Type: specs.PIDNamespace}, {Type: specs.IPCNamespace},
				{Type: specs.UTSNamespace}, {Type: specs.MountNamespace},
				{Type: specs.NetworkNamespace, Path: "/state/netns/openplan-1"},
			},
			CgroupsPath: "/sandboxes/openplan-1",
			Resources: &specs.LinuxResources{
				Memory: &specs.LinuxMemory{Limit: new(int64(536870912)), Swap: new(int64(536870912))},
				Pids:   &specs.LinuxPids{Limit: 256},
				CPU:    &specs.LinuxCPU{Quota: new(int64(200000)), Period: new(uint64(100000))},
			},
		},
	}, spec)
}
