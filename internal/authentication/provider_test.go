package authentication_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

const (
	testIssuer   = "https://idp.example"
	testClientID = "openplan"
	testKeyID    = "key-1"
)

// verifierNow is the fixed moment every verifier in these tests reads from
// its clock, whole seconds so iat and exp round-trip exactly.
var verifierNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// identityProvider is an in-memory OIDC provider: its discovery document and
// JWKS are served through the verifier's own HTTPClient seam, so nothing
// leaves the process. The key is generated per test; no claim depends on its
// value, only on whether a token was signed with it.
type identityProvider struct {
	signingKey jwk.Key
	jwks       []byte
}

func newIdentityProvider(t *testing.T) *identityProvider {
	t.Helper()
	raw, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signingKey, err := jwk.Import(raw)
	require.NoError(t, err)
	require.NoError(t, signingKey.Set(jwk.KeyIDKey, testKeyID))
	require.NoError(t, signingKey.Set(jwk.AlgorithmKey, jwa.ES256()))

	publicKey, err := jwk.PublicKeyOf(signingKey)
	require.NoError(t, err)
	set := jwk.NewSet()
	require.NoError(t, set.AddKey(publicKey))
	jwks, err := json.Marshal(set)
	require.NoError(t, err)
	return &identityProvider{signingKey: signingKey, jwks: jwks}
}

func (p *identityProvider) RoundTrip(request *http.Request) (*http.Response, error) {
	var body []byte
	switch request.URL.String() {
	case testIssuer + "/.well-known/openid-configuration":
		body, _ = json.Marshal(map[string]string{ //nolint:errchkjson // strings always marshal
			"issuer":                 testIssuer,
			"jwks_uri":               testIssuer + "/keys",
			"authorization_endpoint": testIssuer + "/auth",
			"token_endpoint":         testIssuer + "/token",
		})
	case testIssuer + "/keys":
		body = p.jwks
	default:
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Request: request}, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(body))),
		Request:    request,
	}, nil
}

// verifier builds an OIDCVerifier against this provider whose clock is
// pinned at verifierNow.
func (p *identityProvider) verifier(t *testing.T) *authentication.OIDCVerifier {
	t.Helper()
	issuerURL, err := url.Parse(testIssuer)
	require.NoError(t, err)
	verifier, err := authentication.NewOIDCVerifier(context.Background(), authentication.OIDCVerifierConfig{
		IssuerURL:  issuerURL,
		Audience:   testClientID,
		HTTPClient: &http.Client{Transport: p},
		Clock:      func() time.Time { return verifierNow },
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = verifier.Close(context.Background()) })
	return verifier
}

// sign issues a compact JWS over claims with the provider's key.
func (p *identityProvider) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	return signClaims(t, claims, jwt.WithKey(jwa.ES256(), p.signingKey))
}

func signClaims(t *testing.T, claims map[string]any, key jwt.SignOption) string {
	t.Helper()
	token := jwt.New()
	for name, value := range claims {
		require.NoError(t, token.Set(name, value))
	}
	signed, err := jwt.Sign(token, key)
	require.NoError(t, err)
	return string(signed)
}

// logoutClaims is a valid back-channel logout token at verifierNow; a test
// removes or overrides the one claim its case is about.
func logoutClaims() map[string]any {
	return map[string]any{
		"iss":    testIssuer,
		"aud":    []string{testClientID},
		"sub":    "user-1",
		"sid":    "idp-session-1",
		"iat":    verifierNow,
		"jti":    "logout-1",
		"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}},
	}
}

// idTokenClaims is a valid ID token at verifierNow.
func idTokenClaims() map[string]any {
	return map[string]any{
		"iss":   testIssuer,
		"aud":   []string{testClientID},
		"sub":   "user-1",
		"iat":   verifierNow,
		"exp":   verifierNow.Add(5 * time.Minute),
		"nonce": "nonce-example",
		"sid":   "idp-session-1",
		"name":  "Ada Lovelace",
		"email": "ada@example.com",
	}
}
