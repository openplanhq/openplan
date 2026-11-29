package runseal

// Internal test: TTL eviction depends on the ring's clock, which is only
// injectable through the unexported now field. The claims are still about
// the exported Generate/Open contract.

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeClock lets a test move the ring's time forward explicitly.
type fakeClock struct{ now time.Time }

func (clock *fakeClock) Now() time.Time { return clock.now }

func newRingAt(clock *fakeClock) *KeyRing {
	ring := NewKeyRing()
	ring.now = clock.Now
	return ring
}

var start = time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)

func TestGenerateEvictsAKeyOlderThanTheTTL(t *testing.T) {
	// A run that never called Forget (its worker died) must not keep its key
	// forever: the next Generate past DefaultKeyTTL (25h) drops it.
	clock := &fakeClock{now: start}
	ring := newRingAt(clock)
	publicKey, err := ring.Generate("tenant/abandoned")
	require.NoError(t, err)
	sealed, err := Seal(publicKey, "secret")
	require.NoError(t, err)
	clock.now = start.Add(25*time.Hour + time.Nanosecond)
	_, err = ring.Generate("tenant/next-run")
	require.NoError(t, err)

	var opened string
	err = ring.Open("tenant/abandoned", sealed, &opened)

	assert.ErrorIs(t, err, ErrNoKey)
}

func TestGenerateKeepsAKeyExactlyTTLOld(t *testing.T) {
	// Eviction is strictly "older than" the TTL: at exactly 25h the key of a
	// run still inside its 24-hour session (plus margin) stays readable.
	clock := &fakeClock{now: start}
	ring := newRingAt(clock)
	publicKey, err := ring.Generate("tenant/long-run")
	require.NoError(t, err)
	sealed, err := Seal(publicKey, "secret")
	require.NoError(t, err)
	clock.now = start.Add(25 * time.Hour)
	_, err = ring.Generate("tenant/next-run")
	require.NoError(t, err)

	var opened string
	err = ring.Open("tenant/long-run", sealed, &opened)

	require.NoError(t, err)
	assert.Equal(t, "secret", opened)
}
