package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

// The workload identity issuer's documents are what a cloud fetches to check
// a run's token, with no session and no openplan account: they must be
// public, and they must describe the issuer the tokens name.

const (
	discoveryPath = "/oidc/.well-known/openid-configuration"
	jwksPath      = "/oidc/.well-known/jwks.json"
)

var issuerClock = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func workloadIssuer(t *testing.T) *workloadidentity.Issuer {
	t.Helper()
	key, err := workloadidentity.GenerateSigningKey()
	require.NoError(t, err)
	issuer, err := workloadidentity.NewIssuer("https://openplan.example.com/oidc", []string{key}, func() time.Time { return issuerClock })
	require.NoError(t, err)
	return issuer
}

func issuingServer(t *testing.T, issuer *workloadidentity.Issuer) http.Handler {
	t.Helper()
	return api.NewAuthenticatedServer(apptest.NewWorld(t).Service, apptest.Tenant, api.WithWorkloadIdentity(issuer))
}

func TestDiscoveryNeedsNoSession(t *testing.T) {
	server := issuingServer(t, workloadIssuer(t))

	response := serve(t, server, anonymous, newRequest(http.MethodGet, discoveryPath, ""))

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "application/json", response.Header().Get("Content-Type"))
	var document struct {
		Issuer string `json:"issuer"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &document))
	assert.Equal(t, "https://openplan.example.com/oidc", document.Issuer)
}

func TestJWKSNeedsNoSession(t *testing.T) {
	server := issuingServer(t, workloadIssuer(t))

	response := serve(t, server, anonymous, newRequest(http.MethodGet, jwksPath, ""))

	assert.Equal(t, http.StatusOK, response.Code)
	set, err := jwk.Parse(response.Body.Bytes())
	require.NoError(t, err)
	assert.Equal(t, 1, set.Len())
}

// A cloud caches the documents it fetches; five minutes keeps a fetch per
// token off the api without hiding a new key for long.
func TestTheOIDCDocumentsMayBeCachedForFiveMinutes(t *testing.T) {
	server := issuingServer(t, workloadIssuer(t))

	for _, path := range []string{discoveryPath, jwksPath} {
		response := serve(t, server, anonymous, newRequest(http.MethodGet, path, ""))

		assert.Equal(t, "public, max-age=300", response.Header().Get("Cache-Control"), path)
	}
}

// Without CREDENTIAL_ENCRYPTION_KEY there is no signing key and so no issuer;
// the api still starts, and says there is nothing here.
func TestTheOIDCDocumentsAre404WithoutAnIssuer(t *testing.T) {
	server := authenticatedServer(t)

	for _, path := range []string{discoveryPath, jwksPath} {
		response := serve(t, server, anonymous, newRequest(http.MethodGet, path, ""))

		assert.Equal(t, http.StatusNotFound, response.Code, path)
	}
}

// The stand-in for AWS STS: it knows only the token and the issuer it names.
// It fetches the discovery document over HTTP, follows its jwks_uri, and
// verifies the token with the keys it finds, as STS does before it looks at
// any trust policy.
func TestATokenVerifiesAgainstTheServedDocuments(t *testing.T) {
	issuer := workloadIssuer(t)
	served := httptest.NewServer(issuingServer(t, issuer))
	t.Cleanup(served.Close)
	token, err := issuer.Mint(workloadidentity.Token{
		Subject:  "stack:stack_aa:install:stack_template_bb:phase:plan",
		Audience: "sts.amazonaws.com",
		Lifetime: 46 * time.Minute,
		RunID:    "template_run_cc",
		Phase:    domain.RunPhasePlan,
	})
	require.NoError(t, err)

	var discovery struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	require.NoError(t, json.Unmarshal(fetch(t, served.URL+discoveryPath), &discovery))
	// The documents name the public issuer, not the test server's address,
	// so the stand-in fetches the key set at that URL's path from it.
	jwksURI, err := url.Parse(discovery.JWKSURI)
	require.NoError(t, err)
	keys, err := jwk.Parse(fetch(t, served.URL+jwksURI.Path))
	require.NoError(t, err)
	verified, err := jwt.ParseString(token, jwt.WithKeySet(keys), jwt.WithClock(jwt.ClockFunc(func() time.Time { return issuerClock })))
	require.NoError(t, err)

	iss, _ := verified.Issuer()
	assert.Equal(t, discovery.Issuer, iss)
}

// The subjects are the fixture's ids in the sub claim's format,
// stack:<stack-id>:install:<install-id>:phase:<phase>: stack-1, and st-1
// installed in it.
func TestAStackTemplateNamesItsWorkloadIdentity(t *testing.T) {
	h := newHarness(t, api.WithWorkloadIdentity(workloadIssuer(t)))
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stacks/stack-1", "")

	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, map[string]any{
		"issuer":        "https://openplan.example.com/oidc",
		"plan_subject":  "stack:stack-1:install:st-1:phase:plan",
		"apply_subject": "stack:stack-1:install:st-1:phase:apply",
	}, onlyStackTemplate(t, response)["workload_identity"])
}

// Without an issuer no token can be minted, so there is no identity to trust.
// @openspec ui/environment#an-openplan-with-no-issuer
func TestNoWorkloadIdentityWithoutAnIssuer(t *testing.T) {
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stacks/stack-1", "")

	require.Equal(t, http.StatusOK, response.Code)
	assert.NotContains(t, onlyStackTemplate(t, response), "workload_identity")
}

// A stack with no templates yet still names its issuer: it's server
// configuration, and the Connect AWS form shows it. The subjects are the
// patterns the stack's own roles trust, every install of stack-1.
func TestAStackNamesTheWorkloadIdentityItsRolesTrust(t *testing.T) {
	h := newHarness(t, api.WithWorkloadIdentity(workloadIssuer(t)))
	h.world.GivenStack()
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stacks/stack-1", "")

	require.Equal(t, http.StatusOK, response.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, map[string]any{
		"issuer":        "https://openplan.example.com/oidc",
		"plan_subject":  "stack:stack-1:install:*:phase:plan",
		"apply_subject": "stack:stack-1:install:*:phase:apply",
	}, body["workload_identity"])
}

func TestAStackNamesNoWorkloadIdentityWithoutAnIssuer(t *testing.T) {
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stacks/stack-1", "")

	require.Equal(t, http.StatusOK, response.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.NotContains(t, body, "workload_identity")
}

// onlyStackTemplate is the one template a stack response lists, field by field.
func onlyStackTemplate(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body struct {
		Templates []map[string]any `json:"templates"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Templates, 1)
	return body.Templates[0]
}

func fetch(t *testing.T, address string) []byte {
	t.Helper()
	response, err := http.Get(address) //nolint:gosec,noctx // a test server this test started
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusOK, response.StatusCode, address)
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return body
}

// An install with no credential key has no issuer, and the wiring passes a
// nil one: nothing it serves may depend on one being there.
func TestANilIssuerIsNoIssuer(t *testing.T) {
	var none *workloadidentity.Issuer
	server := api.NewAuthenticatedServer(apptest.NewWorld(t).Service, apptest.Tenant, api.WithWorkloadIdentity(none))

	response := serve(t, server, anonymous, newRequest(http.MethodGet, discoveryPath, ""))

	assert.Equal(t, http.StatusNotFound, response.Code)
}
