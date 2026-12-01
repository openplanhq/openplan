package authentication_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

// staticEndpoints is an EndpointSource that never changes.
type staticEndpoints authentication.Endpoints

func (e staticEndpoints) Endpoints() authentication.Endpoints { return authentication.Endpoints(e) }

var providerEndpoints = staticEndpoints{
	Authorization: "https://idp.example/auth",
	Token:         "https://idp.example/token",
}

// tokenEndpoint answers the code exchange with a fixed JSON body and keeps
// the request it was sent, so a test can see what left the process.
type tokenEndpoint struct {
	response string
	request  *http.Request
	form     url.Values
}

func (e *tokenEndpoint) RoundTrip(request *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	e.request = request
	e.form, err = url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(e.response)),
		Request:    request,
	}, nil
}

func flowConfig() authentication.FlowConfig {
	return authentication.FlowConfig{
		ClientID:     testClientID,
		ClientSecret: "client-secret-example",
		RedirectURI:  "https://openplan.example/v1/auth/callback",
		Endpoints:    providerEndpoints,
	}
}

func newFlow(t *testing.T, config authentication.FlowConfig) *authentication.Flow {
	t.Helper()
	flow, err := authentication.NewFlow(config)
	require.NoError(t, err)
	return flow
}

func authorizationQuery(t *testing.T, flow *authentication.Flow) url.Values {
	t.Helper()
	raw, err := flow.AuthorizationURL("state-example", "nonce-example", "code-verifier-example")
	require.NoError(t, err)
	parsed, err := url.Parse(raw)
	require.NoError(t, err)
	return parsed.Query()
}

func TestAuthorizationURLCarriesTheStateAndNonce(t *testing.T) {
	query := authorizationQuery(t, newFlow(t, flowConfig()))

	assert.Equal(t, "state-example", query.Get("state"))
	assert.Equal(t, "nonce-example", query.Get("nonce"))
}

func TestAuthorizationURLCarriesTheS256ChallengeAndNeverTheVerifier(t *testing.T) {
	// The URL is readable by the browser, so only the challenge may be in it.
	// Expected value is base64url(SHA-256("code-verifier-example")) per
	// RFC 7636 §4.2, computed with Python's hashlib.
	query := authorizationQuery(t, newFlow(t, flowConfig()))

	assert.Equal(t, "S256", query.Get("code_challenge_method"))
	assert.Equal(t, "KQ_y5frYPQ93gmGz1V3CalG4VhSF-wtoIgl10ibB6fU", query.Get("code_challenge"))
	assert.NotContains(t, query.Encode(), "code-verifier-example")
}

func TestAuthorizationURLRequestsNoOfflineAccess(t *testing.T) {
	// openplan holds no refresh token, so it must not ask for one.
	query := authorizationQuery(t, newFlow(t, flowConfig()))

	assert.Equal(t, "openid profile email", query.Get("scope"))
}

func TestAuthorizationURLIsRefusedWhenDiscoveryNamesNoAuthorizationEndpoint(t *testing.T) {
	config := flowConfig()
	config.Endpoints = staticEndpoints{Token: "https://idp.example/token"}

	_, err := newFlow(t, config).AuthorizationURL("state-example", "nonce-example", "code-verifier-example")

	assert.ErrorIs(t, err, authentication.ErrFlowMisconfigured)
}

func TestNewFlowRefusesAnIncompleteConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*authentication.FlowConfig)
	}{
		{"no client id", func(c *authentication.FlowConfig) { c.ClientID = "" }},
		{"no client secret", func(c *authentication.FlowConfig) { c.ClientSecret = "" }},
		{"no endpoint source", func(c *authentication.FlowConfig) { c.Endpoints = nil }},
		{"a relative redirect URI", func(c *authentication.FlowConfig) { c.RedirectURI = "/v1/auth/callback" }},
		{"a redirect URI with no host", func(c *authentication.FlowConfig) { c.RedirectURI = "https:///v1/auth/callback" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := flowConfig()
			test.mutate(&config)

			_, err := authentication.NewFlow(config)

			assert.ErrorIs(t, err, authentication.ErrFlowMisconfigured)
		})
	}
}

func TestExchangeSendsTheCodeAndVerifierAndReturnsTheIDToken(t *testing.T) {
	// The verifier proves the callback belongs to the login that sent the
	// challenge; the code alone is not enough to redeem.
	endpoint := &tokenEndpoint{response: `{"access_token":"at","token_type":"Bearer","id_token":"id-token-example"}`}
	config := flowConfig()
	config.HTTPClient = &http.Client{Transport: endpoint}

	idToken, err := newFlow(t, config).Exchange(context.Background(), "code-example", "code-verifier-example")

	require.NoError(t, err)
	assert.Equal(t, "id-token-example", idToken)
	assert.Equal(t, "code-example", endpoint.form.Get("code"))
	assert.Equal(t, "code-verifier-example", endpoint.form.Get("code_verifier"))
}

func TestExchangeSendsTheClientSecretInTheHeaderNotTheBody(t *testing.T) {
	// client_secret_basic keeps the secret out of proxy logs of form bodies.
	endpoint := &tokenEndpoint{response: `{"access_token":"at","token_type":"Bearer","id_token":"id-token-example"}`}
	config := flowConfig()
	config.HTTPClient = &http.Client{Transport: endpoint}

	_, err := newFlow(t, config).Exchange(context.Background(), "code-example", "code-verifier-example")

	require.NoError(t, err)
	clientID, secret, ok := endpoint.request.BasicAuth()
	require.True(t, ok)
	assert.Equal(t, testClientID, clientID)
	assert.Equal(t, "client-secret-example", secret)
	assert.Empty(t, endpoint.form.Get("client_secret"))
}

func TestExchangeFailsWhenTheResponseCarriesNoIDToken(t *testing.T) {
	endpoint := &tokenEndpoint{response: `{"access_token":"at","token_type":"Bearer"}`}
	config := flowConfig()
	config.HTTPClient = &http.Client{Transport: endpoint}

	_, err := newFlow(t, config).Exchange(context.Background(), "code-example", "code-verifier-example")

	assert.Error(t, err)
}

func TestEndSessionURLIsEmptyWhenTheProviderAdvertisesNone(t *testing.T) {
	// Dex v2.45.1 has no end_session_endpoint; logout then stays local.
	assert.Empty(t, newFlow(t, flowConfig()).EndSessionURL("id-token-example", "https://openplan.example/"))
}

func TestEndSessionURLCarriesTheHintRedirectAndClientID(t *testing.T) {
	config := flowConfig()
	config.Endpoints = staticEndpoints{
		Authorization: "https://idp.example/auth",
		Token:         "https://idp.example/token",
		EndSession:    "https://idp.example/logout?tenant=main",
	}

	raw := newFlow(t, config).EndSessionURL("id-token-example", "https://openplan.example/")

	parsed, err := url.Parse(raw)
	require.NoError(t, err)
	assert.Equal(t, "idp.example", parsed.Host)
	assert.Equal(t, "/logout", parsed.Path)
	assert.Equal(t, url.Values{
		"tenant":                   {"main"},
		"id_token_hint":            {"id-token-example"},
		"post_logout_redirect_uri": {"https://openplan.example/"},
		"client_id":                {testClientID},
	}, parsed.Query())
}
