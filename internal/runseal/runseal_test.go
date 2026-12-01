package runseal_test

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/runseal"
)

// credentials stands in for what the control plane seals: a struct of
// secrets that must survive the JSON round trip field for field.
type credentials struct {
	Token string            `json:"token"`
	Env   map[string]string `json:"env"`
}

var secret = credentials{
	Token: "ghp_example-token",
	Env:   map[string]string{"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"},
}

func TestOpenReturnsTheValueSealedToTheRunsKey(t *testing.T) {
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)

	var opened credentials
	err = ring.Open("tenant/run-1", sealed, &opened)

	require.NoError(t, err)
	assert.Equal(t, secret, opened)
}

func TestOpenCanReadSeveralValuesSealedToOneRun(t *testing.T) {
	// A run opens its token, its credentials and its plan key under one id,
	// so opening one value must not use up the key.
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealedToken, err := runseal.Seal(publicKey, "ghp_example-token")
	require.NoError(t, err)
	sealedPlanKey, err := runseal.Seal(publicKey, "plan-key-example")
	require.NoError(t, err)

	var token, planKey string
	errToken := ring.Open("tenant/run-1", sealedToken, &token)
	errPlanKey := ring.Open("tenant/run-1", sealedPlanKey, &planKey)

	require.NoError(t, errToken)
	require.NoError(t, errPlanKey)
	assert.Equal(t, "ghp_example-token", token)
	assert.Equal(t, "plan-key-example", planKey)
}

func TestGeneratingAKeyForAnotherRunKeepsThisRunsKey(t *testing.T) {
	// One executor serves many runs at once; a new run's key must not
	// displace a run already in flight.
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)
	_, err = ring.Generate("tenant/run-2")
	require.NoError(t, err)

	var opened credentials
	err = ring.Open("tenant/run-1", sealed, &opened)

	require.NoError(t, err)
	assert.Equal(t, secret, opened)
}

func TestKeyRingServesManyRunsConcurrently(t *testing.T) {
	// KeyRing promises safety for concurrent use by many runs' activities.
	// This only bites under -race: without the detector an unlocked map
	// access usually goes unnoticed. Each goroutine runs one run's whole
	// lifecycle on its own id and checks its own round trip.
	ring := runseal.NewKeyRing()

	inParallel(8, func(i int) {
		id := fmt.Sprintf("tenant/run-%d", i)
		publicKey, err := ring.Generate(id)
		assert.NoError(t, err)
		sealed, err := runseal.Seal(publicKey, id)
		assert.NoError(t, err)
		var opened string
		assert.NoError(t, ring.Open(id, sealed, &opened))
		assert.Equal(t, id, opened)
		ring.Forget(id)
	})
}

// inParallel runs work once per index on its own goroutine and waits for all.
func inParallel(n int, work func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { work(i) })
	}
	wg.Wait()
}

func TestSealedBytesDoNotContainThePlaintext(t *testing.T) {
	// Workflow history stores the sealed bytes, so the secret must not appear
	// in them verbatim.
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)

	sealed, err := runseal.Seal(publicKey, secret)

	require.NoError(t, err)
	assert.False(t, bytes.Contains(sealed, []byte("wJalrXUtnFEMI-example")))
}

func TestSealingTheSameValueTwiceGivesDifferentBytes(t *testing.T) {
	// Each seal uses a fresh ephemeral key, so history cannot reveal that two
	// runs (or two fields) carry the same secret.
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)

	first, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)
	second, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)

	assert.NotEqual(t, first, second)
}

func TestAnotherRunsKeyCannotOpenTheValue(t *testing.T) {
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	_, err = ring.Generate("tenant/run-2")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)

	var opened credentials
	err = ring.Open("tenant/run-2", sealed, &opened)

	require.Error(t, err)
	assert.NotErrorIs(t, err, runseal.ErrNoKey)
	assert.Zero(t, opened)
}

func TestAnotherExecutorsKeyForTheSameRunCannotOpenTheValue(t *testing.T) {
	// Two rings model two executor processes that both generated a key under
	// the same run id: only the one whose public key was sealed to can read.
	intended := runseal.NewKeyRing()
	publicKey, err := intended.Generate("tenant/run-1")
	require.NoError(t, err)
	other := runseal.NewKeyRing()
	_, err = other.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)

	var opened credentials
	err = other.Open("tenant/run-1", sealed, &opened)

	require.Error(t, err)
	assert.NotErrorIs(t, err, runseal.ErrNoKey)
	assert.Zero(t, opened)
}

func TestRegeneratingARunsKeyMakesValuesSealedToTheOldKeyUnreadable(t *testing.T) {
	ring := runseal.NewKeyRing()
	oldKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(oldKey, secret)
	require.NoError(t, err)
	_, err = ring.Generate("tenant/run-1")
	require.NoError(t, err)

	var opened credentials
	err = ring.Open("tenant/run-1", sealed, &opened)

	require.Error(t, err)
	assert.NotErrorIs(t, err, runseal.ErrNoKey)
	assert.Zero(t, opened)
}

func TestOpenRejectsATamperedValue(t *testing.T) {
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)
	// Flip one bit of the last ciphertext byte; the MAC must catch it.
	sealed[len(sealed)-1] ^= 0x01

	var opened credentials
	err = ring.Open("tenant/run-1", sealed, &opened)

	require.Error(t, err)
	assert.NotErrorIs(t, err, runseal.ErrNoKey)
	assert.Zero(t, opened)
}

func TestOpenRejectsATruncatedValue(t *testing.T) {
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)

	var opened credentials
	err = ring.Open("tenant/run-1", sealed[:len(sealed)-1], &opened)

	require.Error(t, err)
	assert.NotErrorIs(t, err, runseal.ErrNoKey)
	assert.Zero(t, opened)
}

func TestOpenRejectsAValueShorterThanTheSealOverhead(t *testing.T) {
	// A sealed box is at least 48 bytes: a 32-byte ephemeral public key plus a
	// 16-byte MAC. Ten bytes cannot be one.
	ring := runseal.NewKeyRing()
	_, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)

	var opened credentials
	err = ring.Open("tenant/run-1", make([]byte, 10), &opened)

	require.Error(t, err)
	assert.NotErrorIs(t, err, runseal.ErrNoKey)
	assert.Zero(t, opened)
}

func TestOpenReportsErrNoKeyForARunWithoutAKey(t *testing.T) {
	// The executor restarted, so the run's key died with the old process.
	sender := runseal.NewKeyRing()
	publicKey, err := sender.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)
	restarted := runseal.NewKeyRing()

	var opened credentials
	err = restarted.Open("tenant/run-1", sealed, &opened)

	assert.ErrorIs(t, err, runseal.ErrNoKey)
}

func TestForgetMakesTheRunsValuesUnreadable(t *testing.T) {
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)
	ring.Forget("tenant/run-1")

	var opened credentials
	err = ring.Open("tenant/run-1", sealed, &opened)

	assert.ErrorIs(t, err, runseal.ErrNoKey)
}

func TestForgetLeavesOtherRunsKeysInPlace(t *testing.T) {
	ring := runseal.NewKeyRing()
	_, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	publicKey, err := ring.Generate("tenant/run-2")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, secret)
	require.NoError(t, err)
	ring.Forget("tenant/run-1")

	var opened credentials
	err = ring.Open("tenant/run-2", sealed, &opened)

	require.NoError(t, err)
	assert.Equal(t, secret, opened)
}

func TestOpenFailsWhenTheValueDoesNotDecodeIntoTheTarget(t *testing.T) {
	// A JSON string cannot decode into a struct.
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)
	sealed, err := runseal.Seal(publicKey, "just a string")
	require.NoError(t, err)

	var opened credentials
	err = ring.Open("tenant/run-1", sealed, &opened)

	require.Error(t, err)
	assert.NotErrorIs(t, err, runseal.ErrNoKey)
	assert.Zero(t, opened)
}

func TestSealRejectsAPublicKeyThatIsNot32Bytes(t *testing.T) {
	// X25519 public keys are exactly 32 bytes; anything else is a caller bug
	// (an empty or corrupted key in workflow input), not something to pad.
	cases := map[string][]byte{
		"missing key":         nil,
		"one byte short (31)": make([]byte, 31),
		"one byte long (33)":  make([]byte, 33),
	}
	for name, publicKey := range cases {
		t.Run(name, func(t *testing.T) {
			sealed, err := runseal.Seal(publicKey, secret)

			require.Error(t, err)
			assert.Nil(t, sealed)
		})
	}
}

func TestSealFailsForAValueJSONCannotEncode(t *testing.T) {
	ring := runseal.NewKeyRing()
	publicKey, err := ring.Generate("tenant/run-1")
	require.NoError(t, err)

	sealed, err := runseal.Seal(publicKey, make(chan int))

	require.Error(t, err)
	assert.Nil(t, sealed)
}
