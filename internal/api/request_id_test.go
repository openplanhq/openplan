package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
)

// docs/openapi.yaml: every response carries X-Request-Id, an id the server
// gives the request itself, and an error body repeats it. An X-Request-Id the
// request arrives with is never that id, since a caller could choose or
// repeat it (#923); when it is plain (letters, digits, ".", "_" and "-", at
// most 128 characters) the request's log lines carry it beside their own, as
// inbound_request_id.

// freshID is what the server mints: 16 random bytes, hex encoded.
const freshID = `^[0-9a-f]{32}$`

// unroutedWithID sends a request no route serves, so the answer is a problem
// body that repeats the id, to a server minting ids as it does in production,
// carrying inbound as X-Request-Id (none when empty).
func unroutedWithID(t *testing.T, inbound string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/v1/nothing-here", nil)
	if inbound != "" {
		request.Header.Set(api.RequestIDHeader, inbound)
	}
	return serve(t, api.NewServer(apptest.NewWorld(t).Service, apptest.Tenant), anonymous, request)
}

func bodyRequestID(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var problem struct {
		RequestID string `json:"request_id"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &problem))
	return problem.RequestID
}

func TestRequestID_RequestGetsAFreshOne(t *testing.T) {
	response := unroutedWithID(t, "")

	assert.Regexp(t, freshID, response.Header().Get(api.RequestIDHeader))
}

func TestRequestID_InboundIDIsNotKept(t *testing.T) {
	response := unroutedWithID(t, "edge-7f3a.b_9")

	assert.Regexp(t, freshID, response.Header().Get(api.RequestIDHeader))
}

func TestRequestID_ErrorBodyRepeatsTheHeader(t *testing.T) {
	response := unroutedWithID(t, "edge-7f3a.b_9")

	assert.Equal(t, response.Header().Get(api.RequestIDHeader), bodyRequestID(t, response))
}

func TestRequestID_SuccessfulResponseCarriesOneToo(t *testing.T) {
	h := newHarness(t)

	response := h.call(anonymous, http.MethodGet, "/healthz", "")

	assert.Equal(t, requestID, response.Header().Get(api.RequestIDHeader))
}

// docs/security-architecture.md: an audit record carries the id of the request
// that caused it, so it can be found from the response, or a log line, that
// names it; the caller's own id is not it, or a search by it could find
// another request's records.
// @openspec backend/audit/trail#an-entry-from-a-request
func TestRequestID_AnAuditedWriteRecordsTheServersIDNotTheCallers(t *testing.T) {
	h := grantHarness(t)
	request := newRequest(http.MethodPut, patsStackGrant, `{"role":"viewer"}`)
	request.Header.Set(api.RequestIDHeader, "chosen-by-caller")

	serve(t, h.server, "olive", request)

	require.Len(t, h.world.Store.Audit, 1)
	assert.Equal(t, requestID, h.world.Store.Audit[0].CorrelationID)
}

// docs/operations.md, "Logs": a line a request logs carries its id, so the id
// a person quotes from an error finds every line about their request.
func TestRequestID_ALineTheRequestLogsCarriesIt(t *testing.T) {
	line := lineLoggedWithInboundID(t, "")

	assert.Equal(t, requestID, line["request_id"])
}

// lineLoggedWithInboundID is the line a request carrying inbound as
// X-Request-Id (none when empty) logs: a readiness check of a dependency that
// is down.
func lineLoggedWithInboundID(t *testing.T, inbound string) map[string]any {
	t.Helper()
	logs := captureLogs(t)
	h := newHarness(t, withDependencies(minute, down, up, up))
	request := newRequest(http.MethodGet, "/readyz", "")
	if inbound != "" {
		request.Header.Set(api.RequestIDHeader, inbound)
	}

	serve(t, h.server, anonymous, request)

	return logLine(t, logs, "readiness: dependency is down")
}

// A proxy in front of the API may have given the request an id of its own;
// logged beside ours, it joins the proxy's lines to the api's.
func TestRequestID_ALineTheRequestLogsCarriesAPlainInboundIDBesideIt(t *testing.T) {
	line := lineLoggedWithInboundID(t, "edge-7f3a.b_9")

	assert.Equal(t, "edge-7f3a.b_9", line["inbound_request_id"])
}

// A newline in a caller's id could forge a log line.
func TestRequestID_InboundIDWithALineBreakIsNotLogged(t *testing.T) {
	line := lineLoggedWithInboundID(t, "abc\r\nlevel=error forged")

	assert.NotContains(t, line, "inbound_request_id")
}

func TestRequestID_InboundIDWithASpaceIsNotLogged(t *testing.T) {
	line := lineLoggedWithInboundID(t, "has space")

	assert.NotContains(t, line, "inbound_request_id")
}

func TestRequestID_InboundIDOf128CharactersIsLogged(t *testing.T) {
	inbound := strings.Repeat("a", 128)

	line := lineLoggedWithInboundID(t, inbound)

	assert.Equal(t, inbound, line["inbound_request_id"])
}

func TestRequestID_InboundIDOf129CharactersIsNotLogged(t *testing.T) {
	line := lineLoggedWithInboundID(t, strings.Repeat("a", 129))

	assert.NotContains(t, line, "inbound_request_id")
}
