package api_test

import (
	"net/http"
	"net/http/httputil"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
)

// Who may reach what, as a client sees it. docs/openapi.yaml: a stack you
// can't view answers 404 on every route under it, exactly as one that doesn't
// exist; 403 means you can view it but your role doesn't allow the action.

// authenticatedServer is the server the API runs in production, with no
// session store: no request can authenticate against it.
func authenticatedServer(t *testing.T) http.Handler {
	t.Helper()
	return api.NewAuthenticatedServer(apptest.NewWorld(t).Service, apptest.Tenant, fixedRequestID)
}

func TestAuthenticatedServer_TenantRouteWithoutASessionIs401(t *testing.T) {
	server := authenticatedServer(t)

	response := serve(server, anonymous, newRequest(http.MethodGet, tenantRoot+"/stacks", ""))

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Equal(t, "application/problem+json", response.Header().Get("Content-Type"))
	assert.JSONEq(t, unauthorizedBody, response.Body.String())
}

// Only the listed public paths are open, so a path no route serves is
// refused as unauthenticated rather than telling a stranger it doesn't exist.
func TestAuthenticatedServer_UnroutedPathWithoutASessionIs401(t *testing.T) {
	server := authenticatedServer(t)

	response := serve(server, anonymous, newRequest(http.MethodGet, "/v2/stacks", ""))

	assert.JSONEq(t, unauthorizedBody, response.Body.String())
}

func TestAuthenticatedServer_HealthProbeNeedsNoSession(t *testing.T) {
	server := authenticatedServer(t)

	response := serve(server, anonymous, newRequest(http.MethodGet, "/healthz", ""))

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"status":"ok"}`, response.Body.String())
}

// A kubelet or a load balancer probes without signing in. With no
// dependencies to check, the api is ready.
func TestAuthenticatedServer_ReadinessProbeNeedsNoSession(t *testing.T) {
	server := authenticatedServer(t)

	response := serve(server, anonymous, newRequest(http.MethodGet, "/readyz", ""))

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"status":"ok","dependencies":{}}`, response.Body.String())
}

// internal/authentication writes the middleware's 401 itself; the handlers'
// own 401 goes through writeAppError. A client must not be able to tell them
// apart, so both answer unauthorizedBody (the middleware's is asserted above).
func TestMe_WithoutAPrincipalIsTheSame401AsTheMiddlewares(t *testing.T) {
	h := newHarness(t)

	response := h.call(anonymous, http.MethodGet, "/v1/me", "")

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.JSONEq(t, unauthorizedBody, response.Body.String())
}

// internal/authentication's writeProblem promises a test here keeps
// its 401 identical to the API's own. Compared as JSON: the API's encoder
// ends the body with a newline the middleware's doesn't, which no client
// parsing it can see.
func TestUnauthorized_MiddlewaresBodyEqualsTheAPIs(t *testing.T) {
	middlewares := serve(authenticatedServer(t), anonymous, newRequest(http.MethodGet, "/v1/me", ""))

	apis := newHarness(t).call(anonymous, http.MethodGet, "/v1/me", "")

	assert.JSONEq(t, apis.Body.String(), middlewares.Body.String())
	assert.Equal(t, apis.Header().Get("Content-Type"), middlewares.Header().Get("Content-Type"))
}

// Anyone signed in may ask, uma with no role included.
func TestVersion_ASessionIsToldTheApisOwn(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")

	response := h.send(newRequest(http.MethodGet, "/v1/version", ""), sessionCookie("cookie-1"))

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"version":"v9.8.7"}`, response.Body.String())
}

// The handler refuses an anonymous request itself, so the route left off the
// middleware would still not answer.
func TestVersion_WithoutAPrincipalIs401(t *testing.T) {
	h := newHarness(t)

	response := h.call(anonymous, http.MethodGet, "/v1/version", "")

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.JSONEq(t, unauthorizedBody, response.Body.String())
}

// The exact version tells a stranger which known holes to try, so no answer
// that needs no session says it.
func TestVersion_NoAnswerWithoutASessionHoldsIt(t *testing.T) {
	requests := map[string]struct{ method, path string }{
		"the caller's identity":      {http.MethodGet, "/v1/me"},
		"a tenant route":             {http.MethodGet, tenantRoot + "/stacks"},
		"the version itself":         {http.MethodGet, "/v1/version"},
		"a path nothing serves":      {http.MethodGet, "/v1/does-not-exist"},
		"the liveness probe":         {http.MethodGet, "/healthz"},
		"the readiness probe":        {http.MethodGet, "/readyz"},
		"starting a sign-in":         {http.MethodGet, "/v1/auth/login"},
		"a sign-in's callback":       {http.MethodGet, "/v1/auth/callback"},
		"signing out":                {http.MethodPost, "/v1/auth/logout"},
		"the provider's sign-out":    {http.MethodPost, "/v1/auth/backchannel-logout"},
		"the identity issuer":        {http.MethodGet, "/oidc/.well-known/openid-configuration"},
		"the identity issuer's keys": {http.MethodGet, "/oidc/.well-known/jwks.json"},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			h := newAuthHarness(t, nil)

			response := h.send(newRequest(request.method, request.path, ""))

			answer, err := httputil.DumpResponse(response.Result(), true)
			require.NoError(t, err)
			assert.NotContains(t, string(answer), runningVersion)
		})
	}
}

func TestTenantRoute_AnotherTenantIs404(t *testing.T) {
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantStack("olive", authorization.RelationOwner)

	response := h.call("olive", http.MethodGet, "/v1/tenants/tenant-2/stacks/stack-1/credentials", "")

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, notFoundBody, response.Body.String())
}

// A path ID with a NUL or invalid UTF-8 names nothing that could exist, since
// Postgres can't store it, so it is the same 404 as an unknown ID rather than
// the store's encoding error. %00 decodes to a NUL and %ff to a byte that is
// never valid UTF-8. The grant's person is no exception, though a sub that is
// merely malformed is a 422 there.
func TestTenantRoute_IDPostgresCannotHoldIsNotFound(t *testing.T) {
	routes := map[string]struct{ method, path, body string }{
		"a run read with a NUL":                    {http.MethodGet, tenantRoot + "/template-runs/%00", ""},
		"a stack template read with invalid UTF-8": {http.MethodGet, tenantRoot + "/stack-templates/%ff/runs", ""},
		"a run write with invalid UTF-8":           {http.MethodPost, tenantRoot + "/template-runs/%ff/approve", ""},
		"a stack template write with a NUL":        {http.MethodPost, tenantRoot + "/stack-templates/st-%00/runs", startPlan},
		"a grant write with a NUL in the person":   {http.MethodPut, tenantRoot + "/stacks/stack-1/grants/%00", `{"role":"viewer"}`},
	}
	for name, route := range routes {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.world.GivenStack()
			h.world.GrantPlatform("ada", authorization.RelationAdmin)

			response := h.call("ada", route.method, route.path, route.body)

			assert.Equal(t, http.StatusNotFound, response.Code)
			assert.JSONEq(t, notFoundBody, response.Body.String())
		})
	}
}

// A query parameter Postgres can't hold can't be read either: a search for
// one failed in the store with its encoding error, a 500. %00 decodes to a
// NUL and %ff to a byte that is never valid UTF-8. A parameter no route reads
// is held to it too, so the rule needs no list of which ones reach the store.
func TestTenantRoute_QueryParameterPostgresCannotHoldIsInvalidQuery(t *testing.T) {
	requests := map[string]struct{ path, parameter string }{
		"a stack search with a NUL":             {tenantRoot + "/stacks?q=%00", "q"},
		"a user search with invalid UTF-8":      {tenantRoot + "/users/search?q=a%ffb", "q"},
		"a parameter no route reads with a NUL": {tenantRoot + "/stacks?q=web&qq=%00", "qq"},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.world.GivenStack()
			h.world.GrantPlatform("ada", authorization.RelationAdmin)

			response := h.call("ada", http.MethodGet, request.path, "")

			detail := request.parameter + " can't hold a NUL character or invalid UTF-8"
			assert.Equal(t, http.StatusBadRequest, response.Code)
			assert.JSONEq(t, `{"type":"https://openplan.run/problems/invalid-query","title":"The query string can't be read","status":400,`+
				`"detail":"`+detail+`","request_id":"req-1",`+
				`"errors":[{"parameter":"`+request.parameter+`","issue":"invalid_format","detail":"`+detail+`"}]}`, response.Body.String())
		})
	}
}

const startPlan = `{"operation":"plan"}`

func TestStartRun_ViewerIsForbidden(t *testing.T) {
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodPost, tenantRoot+"/stack-templates/st-1/runs", startPlan)

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

// A write by someone who can't view the stack answers what a template that
// doesn't exist answers (next test), so a refusal never confirms it exists.
func TestStartRun_StrangerToTheStackGetsNotFound(t *testing.T) {
	h := newHarness(t)
	h.world.GivenIdleStackTemplate()

	response := h.call("sam", http.MethodPost, tenantRoot+"/stack-templates/st-1/runs", startPlan)

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, notFoundBody, response.Body.String())
}

func TestStartRun_TemplateThatDoesNotExistIsNotFound(t *testing.T) {
	h := newHarness(t)
	h.world.GrantPlatform("ada", authorization.RelationAdmin)

	response := h.call("ada", http.MethodPost, tenantRoot+"/stack-templates/st-missing/runs", startPlan)

	assert.JSONEq(t, notFoundBody, response.Body.String())
}

func TestListCredentials_ViewerIsForbidden(t *testing.T) {
	h := newHarness(t)
	h.world.GivenStack()
	h.world.GrantStack("vic", authorization.RelationViewer)

	response := h.call("vic", http.MethodGet, tenantRoot+"/stacks/stack-1/credentials", "")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, forbiddenBody, response.Body.String())
}

func TestUnroutedPath_IsANotFoundProblem(t *testing.T) {
	h := newHarness(t)

	response := h.call(anonymous, http.MethodGet, "/v1/nothing-here", "")

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.Equal(t, "application/problem+json", response.Header().Get("Content-Type"))
	assert.JSONEq(t, notFoundBody, response.Body.String())
}

func TestKnownPathWithTheWrongMethod_Is405WithAllow(t *testing.T) {
	h := newHarness(t)

	response := h.call(anonymous, http.MethodDelete, "/healthz", "")

	assert.Equal(t, http.StatusMethodNotAllowed, response.Code)
	assert.Equal(t, "GET, HEAD", response.Header().Get("Allow"))
	assert.JSONEq(t, `{"type":"about:blank","title":"Method Not Allowed","status":405,`+
		`"detail":"This route doesn't accept this method; Allow lists the ones it does.","request_id":"req-1"}`, response.Body.String())
}
