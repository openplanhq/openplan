package authentication_test

import (
	"context"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

func TestVerifyReturnsTheIdentityAndNonceOfAValidIDToken(t *testing.T) {
	// The callback compares Nonce against the sealed transaction and copies
	// the rest onto the session row, so each must come through as signed.
	provider := newIdentityProvider(t)

	verified, err := provider.verifier(t).Verify(context.Background(), provider.sign(t, idTokenClaims()))

	require.NoError(t, err)
	assert.Equal(t, authentication.VerifiedToken{
		Subject:   "user-1",
		Name:      "Ada Lovelace",
		Email:     "ada@example.com",
		Nonce:     "nonce-example",
		SessionID: "idp-session-1",
		ExpiresAt: verifierNow.Add(5 * time.Minute),
	}, verified)
}

// @openspec backend/auth/sign-in-and-sessions#a-token-that-claims-roles
func TestVerifyTakesNoRolesOrGroupsFromTheToken(t *testing.T) {
	// Roles live only in openplan. A provider that names someone an admin, by
	// any of the claims providers use, must change nothing about who they are.
	provider := newIdentityProvider(t)
	claims := idTokenClaims()
	claims["roles"] = []string{"admin"}
	claims["groups"] = []string{"openplan-admins"}
	claims["realm_access"] = map[string]any{"roles": []string{"admin"}}

	verified, err := provider.verifier(t).Verify(context.Background(), provider.sign(t, claims))

	require.NoError(t, err)
	assert.Equal(t, authentication.VerifiedToken{
		Subject:   "user-1",
		Name:      "Ada Lovelace",
		Email:     "ada@example.com",
		Nonce:     "nonce-example",
		SessionID: "idp-session-1",
		ExpiresAt: verifierNow.Add(5 * time.Minute),
	}, verified)
}

func TestVerifyRefusesAnInvalidIDToken(t *testing.T) {
	// The callback turns an ID token into a session, so each of these would
	// otherwise sign someone in.
	tests := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"expired beyond clock skew", func(c map[string]any) { c["exp"] = verifierNow.Add(-31 * time.Second) }},
		{"without exp", func(c map[string]any) { delete(c, "exp") }},
		{"without a subject", func(c map[string]any) { delete(c, "sub") }},
		{"for another audience", func(c map[string]any) { c["aud"] = []string{"another-client"} }},
		{"from another issuer", func(c map[string]any) { c["iss"] = "https://evil.example" }},
		// OIDC Core §3.1.3.7: a token issued to another client that also
		// names ours in aud is a substitution azp exists to catch.
		{"authorized for another client", func(c map[string]any) { c["azp"] = "another-client" }},
		{"for several audiences with no azp", func(c map[string]any) { c["aud"] = []string{testClientID, "another-client"} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := newIdentityProvider(t)
			claims := idTokenClaims()
			test.mutate(claims)

			_, err := provider.verifier(t).Verify(context.Background(), provider.sign(t, claims))

			assert.ErrorIs(t, err, authentication.ErrInvalidToken)
		})
	}
}

// @openspec backend/auth/sign-in-and-sessions#a-sign-in-the-provider-didnt-confirm
func TestVerifyRefusesAnIDTokenSignedByAnotherKey(t *testing.T) {
	provider := newIdentityProvider(t)
	attacker := newSigningKey(t, testKeyID)

	_, err := provider.verifier(t).Verify(context.Background(), attacker.sign(t, idTokenClaims()))

	assert.ErrorIs(t, err, authentication.ErrInvalidToken)
}

func TestVerifyRefusesASymmetricallySignedToken(t *testing.T) {
	// Algorithm confusion: an HS256 token naming the provider's key ID, keyed
	// with a secret the attacker chose. Only asymmetric algorithms are allowed.
	provider := newIdentityProvider(t)
	headers := jws.NewHeaders()
	require.NoError(t, headers.Set(jws.KeyIDKey, testKeyID))
	signed := signClaims(t, idTokenClaims(),
		jwt.WithKey(jwa.HS256(), []byte("attacker-chosen-secret"), jws.WithProtectedHeaders(headers)))

	_, err := provider.verifier(t).Verify(context.Background(), signed)

	assert.ErrorIs(t, err, authentication.ErrInvalidToken)
}
