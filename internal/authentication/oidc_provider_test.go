package authentication_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

// pastFreshness is further than any key set stays trusted. pinJWKS clamps a
// set's lifetime to JWKSMaxRefreshInterval, 15 minutes by default, so a set
// fetched at verifierNow is stale a second after verifierNow+15m.
const pastFreshness = 15*time.Minute + time.Second

func TestVerifyStopsTrustingAWithdrawnKeyOnceTheKeySetGoesStale(t *testing.T) {
	// jwk.Cache's own refresh is pushed out of reach, so the freshness bound
	// is the only thing that ever retires a key the IdP has withdrawn, say
	// after a compromise. The withdrawn key keeps its own key ID, so nothing
	// but a re-fetch can tell the verifier it is gone.
	provider := newIdentityProvider(t)
	clock := &movableClock{now: verifierNow}
	verifier, err := provider.newVerifier(t, clock)
	require.NoError(t, err)
	_, err = verifier.Verify(context.Background(), provider.key.sign(t, idTokenClaimsAt(clock.Now())))
	require.NoError(t, err)
	provider.publish(t, newSigningKey(t, "key-2"))
	clock.Advance(pastFreshness)

	_, err = verifier.Verify(context.Background(), provider.key.sign(t, idTokenClaimsAt(clock.Now())))

	assert.ErrorIs(t, err, authentication.ErrInvalidToken)
}

func TestVerifyAcceptsATokenFromARotatedInKeyWithoutWaitingForFreshness(t *testing.T) {
	// An unknown key ID means the IdP rotated: the verifier re-fetches the
	// set at once rather than refusing every sign-in until it goes stale.
	provider := newIdentityProvider(t)
	verifier := provider.verifier(t)
	_, err := verifier.Verify(context.Background(), provider.sign(t, idTokenClaims()))
	require.NoError(t, err)
	rotated := newSigningKey(t, "key-2")
	provider.publish(t, rotated)

	verified, err := verifier.Verify(context.Background(), rotated.sign(t, idTokenClaims()))

	require.NoError(t, err)
	assert.Equal(t, "user-1", verified.Subject)
}

func TestVerifyDoesNotRefetchTheKeySetForEveryForgedKeyID(t *testing.T) {
	// Each unknown key ID forces a JWKS fetch; the refresh cooldown is what
	// stops a stream of forged ones turning into a stream of requests at
	// the IdP. Within the cooldown a second forgery fetches nothing.
	provider := newIdentityProvider(t)
	verifier := provider.verifier(t)
	forger := newSigningKey(t, "forged-key")
	_, err := verifier.Verify(context.Background(), forger.sign(t, idTokenClaims()))
	require.Error(t, err)
	fetched := provider.fetchesOfJWKS()

	_, err = verifier.Verify(context.Background(), forger.sign(t, idTokenClaims()))

	require.Error(t, err)
	assert.Equal(t, fetched, provider.fetchesOfJWKS())
}

func TestNewOIDCVerifierRefusesDiscoveryNamingAnotherIssuer(t *testing.T) {
	// The discovery document is fetched from the configured issuer; one that
	// names a different issuer belongs to another provider, whose tokens
	// must not be accepted as this one's.
	provider := newIdentityProvider(t)
	provider.discoveredIssuer = "https://other-idp.example"

	_, err := provider.newVerifier(t, &movableClock{now: verifierNow})

	assert.ErrorIs(t, err, authentication.ErrVerifierUnavailable)
}
