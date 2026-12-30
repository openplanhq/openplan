package authentication_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

func TestVerifyLogoutTokenReturnsTheSubjectAndSessionToRevoke(t *testing.T) {
	provider := newIdentityProvider(t)

	token, err := provider.verifier(t).VerifyLogoutToken(context.Background(), provider.sign(t, logoutClaims()))

	require.NoError(t, err)
	assert.Equal(t, authentication.LogoutToken{Subject: "user-1", SessionID: "idp-session-1"}, token)
}

func TestVerifyLogoutTokenAcceptsATokenNamingOnlyTheSubject(t *testing.T) {
	// §2.4 requires sub or sid, not both; a sub-only token revokes by user.
	provider := newIdentityProvider(t)
	claims := logoutClaims()
	delete(claims, "sid")

	token, err := provider.verifier(t).VerifyLogoutToken(context.Background(), provider.sign(t, claims))

	require.NoError(t, err)
	assert.Equal(t, authentication.LogoutToken{Subject: "user-1"}, token)
}

func TestVerifyLogoutTokenAcceptsATokenExactlyTwoMinutesOld(t *testing.T) {
	// logoutTokenMaxAge is 2 minutes and the bound is inclusive.
	provider := newIdentityProvider(t)
	claims := logoutClaims()
	claims["iat"] = verifierNow.Add(-2 * time.Minute)

	_, err := provider.verifier(t).VerifyLogoutToken(context.Background(), provider.sign(t, claims))

	assert.NoError(t, err)
}

func TestVerifyLogoutTokenAcceptsATokenDatedWithinClockSkewAhead(t *testing.T) {
	// 30s is the clock skew the verifier tolerates; an IdP clock that far
	// ahead must not drop a logout.
	provider := newIdentityProvider(t)
	claims := logoutClaims()
	claims["iat"] = verifierNow.Add(30 * time.Second)

	_, err := provider.verifier(t).VerifyLogoutToken(context.Background(), provider.sign(t, claims))

	assert.NoError(t, err)
}

func TestVerifyLogoutTokenRefusesAnInvalidToken(t *testing.T) {
	// Each row breaks one rule of OIDC Back-Channel Logout 1.0 §2.4 or of
	// "any token from this provider" (signature, issuer, audience), starting
	// from an otherwise valid token.
	tests := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"older than two minutes", func(c map[string]any) { c["iat"] = verifierNow.Add(-2*time.Minute - time.Second) }},
		{"dated past clock skew into the future", func(c map[string]any) { c["iat"] = verifierNow.Add(31 * time.Second) }},
		{"without iat", func(c map[string]any) { delete(c, "iat") }},
		{"carrying a nonce, as a replayed ID token would", func(c map[string]any) { c["nonce"] = "nonce-example" }},
		{"without the events claim", func(c map[string]any) { delete(c, "events") }},
		{"with events but not the logout event", func(c map[string]any) {
			c["events"] = map[string]any{"http://schemas.openid.net/event/other": map[string]any{}}
		}},
		{"for another audience", func(c map[string]any) { c["aud"] = []string{"another-client"} }},
		{"from another issuer", func(c map[string]any) { c["iss"] = "https://evil.example" }},
		{"naming neither subject nor session", func(c map[string]any) { delete(c, "sub"); delete(c, "sid") }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := newIdentityProvider(t)
			claims := logoutClaims()
			test.mutate(claims)

			_, err := provider.verifier(t).VerifyLogoutToken(context.Background(), provider.sign(t, claims))

			assert.ErrorIs(t, err, authentication.ErrInvalidLogoutToken)
		})
	}
}

// @openspec backend/auth/sign-in-and-sessions#a-message-that-isnt-the-providers
func TestVerifyLogoutTokenRefusesATokenSignedByAnotherKey(t *testing.T) {
	// An attacker's key under the provider's key ID: only the signature
	// tells it apart.
	provider := newIdentityProvider(t)
	attacker := newSigningKey(t, testKeyID)

	_, err := provider.verifier(t).VerifyLogoutToken(context.Background(), attacker.sign(t, logoutClaims()))

	assert.ErrorIs(t, err, authentication.ErrInvalidToken)
}
