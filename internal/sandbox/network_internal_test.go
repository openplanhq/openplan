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

func TestASandboxOnTheNetworkJoinsItsPinnedNamespaceAndMountsTheRelaysResolverReadOnly(t *testing.T) {
	// Internal for the same reason: only Network.attach, through netlink,
	// gives Run a namespace. The resolver configuration is one file every
	// sandbox mounts, so written to by one it would steer all their DNS.
	runtime := &Runtime{GuestRoot: "/opt/openplan/guest", Cgroups: "/sandboxes", Limits: Limits{MemoryMiB: 512, CPUs: 2, Pids: 256}}
	network := sandboxNetwork{Namespace: "/state/netns/openplan-1", ResolvConf: "/state/resolv.conf"}

	spec := runtime.spec(Job{Activity: "plan"}, "openplan-1", network)

	assert.Contains(t, spec.Mounts, specs.Mount{Destination: "/etc/resolv.conf", Type: "bind", Source: "/state/resolv.conf", Options: []string{"rbind", "ro"}})
	assert.Equal(t, []specs.LinuxNamespace{
		{Type: specs.PIDNamespace}, {Type: specs.IPCNamespace},
		{Type: specs.UTSNamespace}, {Type: specs.MountNamespace},
		{Type: specs.NetworkNamespace, Path: "/state/netns/openplan-1"},
	}, spec.Linux.Namespaces)
}
