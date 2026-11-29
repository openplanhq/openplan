package sandbox_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/sandbox"
)

// SetupNetwork's subnet check is the only part of it that runs before it
// touches the kernel; the rest is covered by sandboxtest against a real one.

func TestSetupNetworkRefusesAnIPv6Subnet(t *testing.T) {
	_, err := sandbox.SetupNetwork(t.TempDir(), netip.MustParsePrefix("fd00:237::/64"))

	assert.EqualError(t, err, "sandbox subnet fd00:237::/64: want IPv4, /29 or larger")
}

func TestSetupNetworkRefusesASubnetSmallerThanSlash29(t *testing.T) {
	// A /30 holds the network, the gateway, one host and broadcast: room for
	// one sandbox at most.
	_, err := sandbox.SetupNetwork(t.TempDir(), netip.MustParsePrefix("10.237.0.0/30"))

	assert.EqualError(t, err, "sandbox subnet 10.237.0.0/30: want IPv4, /29 or larger")
}
