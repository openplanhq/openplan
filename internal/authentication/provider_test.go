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
	"sync"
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

// verifierNow is the moment every verifier in these tests starts at, whole
// seconds so iat and exp round-trip exactly.
var verifierNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// movableClock is the verifier's injected clock, read from the test goroutine
// and the verifier alike.
type movableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *movableClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *movableClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// signingKey is one ES256 key the provider may publish. It is generated per
// test; no claim depends on its value, only on whether a token was signed
// with it.
type signingKey struct {
	private jwk.Key
}

func newSigningKey(t *testing.T, keyID string) signingKey {
	t.Helper()
	raw, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	private, err := jwk.Import(raw)
	require.NoError(t, err)
	require.NoError(t, private.Set(jwk.KeyIDKey, keyID))
	require.NoError(t, private.Set(jwk.AlgorithmKey, jwa.ES256()))
	return signingKey{private: private}
}

// sign issues a compact JWS over claims with this key, its key ID in the header.
func (k signingKey) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	return signClaims(t, claims, jwt.WithKey(jwa.ES256(), k.private))
}

// identityProvider is an in-memory OIDC provider: its discovery document and
// JWKS are served through the verifier's own HTTPClient seam, so nothing
// leaves the process. A test can change the key set it publishes and the
// issuer its discovery names, and count how often the JWKS was fetched.
type identityProvider struct {
	key signingKey

	mu               sync.Mutex
	discoveredIssuer string
	jwks             []byte
	jwksFetches      int
}

func newIdentityProvider(t *testing.T) *identityProvider {
	t.Helper()
	provider := &identityProvider{key: newSigningKey(t, testKeyID), discoveredIssuer: testIssuer}
	provider.publish(t, provider.key)
	return provider
}

// publish replaces the served key set with exactly these keys.
func (p *identityProvider) publish(t *testing.T, keys ...signingKey) {
	t.Helper()
	set := jwk.NewSet()
	for _, key := range keys {
		public, err := jwk.PublicKeyOf(key.private)
		require.NoError(t, err)
		require.NoError(t, set.AddKey(public))
	}
	jwks, err := json.Marshal(set)
	require.NoError(t, err)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.jwks = jwks
}

func (p *identityProvider) fetchesOfJWKS() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.jwksFetches
}

func (p *identityProvider) RoundTrip(request *http.Request) (*http.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var body []byte
	switch request.URL.String() {
	case testIssuer + "/.well-known/openid-configuration":
		body, _ = json.Marshal(map[string]string{ //nolint:errchkjson // strings always marshal
			"issuer":                 p.discoveredIssuer,
			"jwks_uri":               testIssuer + "/keys",
			"authorization_endpoint": testIssuer + "/auth",
			"token_endpoint":         testIssuer + "/token",
		})
	case testIssuer + "/keys":
		p.jwksFetches++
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

// newVerifier builds an OIDCVerifier against this provider, reading clock.
func (p *identityProvider) newVerifier(t *testing.T, clock *movableClock) (*authentication.OIDCVerifier, error) {
	t.Helper()
	issuerURL, err := url.Parse(testIssuer)
	require.NoError(t, err)
	verifier, err := authentication.NewOIDCVerifier(context.Background(), authentication.OIDCVerifierConfig{
		IssuerURL:  issuerURL,
		Audience:   testClientID,
		HTTPClient: &http.Client{Transport: p},
		Clock:      clock.Now,
	})
	if err == nil {
		t.Cleanup(func() { _ = verifier.Close(context.Background()) })
	}
	return verifier, err
}

// verifier builds an OIDCVerifier against this provider whose clock stays
// at verifierNow.
func (p *identityProvider) verifier(t *testing.T) *authentication.OIDCVerifier {
	t.Helper()
	verifier, err := p.newVerifier(t, &movableClock{now: verifierNow})
	require.NoError(t, err)
	return verifier
}

// sign issues a token with the key the provider started with.
func (p *identityProvider) sign(t *testing.T, claims map[string]any) string {
	t.Helper()
	return p.key.sign(t, claims)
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
func idTokenClaims() map[string]any { return idTokenClaimsAt(verifierNow) }

// idTokenClaimsAt is a valid ID token issued at now.
func idTokenClaimsAt(now time.Time) map[string]any {
	return map[string]any{
		"iss":   testIssuer,
		"aud":   []string{testClientID},
		"sub":   "user-1",
		"iat":   now,
		"exp":   now.Add(5 * time.Minute),
		"nonce": "nonce-example",
		"sid":   "idp-session-1",
		"name":  "Ada Lovelace",
		"email": "ada@example.com",
	}
}
