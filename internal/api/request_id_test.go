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
)

// docs/openapi.yaml: every response carries X-Request-Id, an error body
// repeats it, and an id a proxy already set is kept only when it is plain
// (letters, digits, ".", "_" and "-", at most 128 characters), since it is
// written into log lines.

// freshID is what the server mints: 16 random bytes, hex encoded.
const freshID = `^[0-9a-f]{32}$`

// unroutedWithID sends a request no route serves, so the answer is a problem
// body that repeats the id, carrying inbound as X-Request-Id (none when empty).
func unroutedWithID(t *testing.T, inbound string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/v1/nothing-here", nil)
	if inbound != "" {
		request.Header.Set(api.RequestIDHeader, inbound)
	}
	return serve(newHarness(t).server, anonymous, request)
}

func bodyRequestID(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var problem struct {
		RequestID string `json:"request_id"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &problem))
	return problem.RequestID
}

func TestRequestID_PlainInboundIDIsKept(t *testing.T) {
	response := unroutedWithID(t, "edge-7f3a.b_9")

	assert.Equal(t, "edge-7f3a.b_9", response.Header().Get(api.RequestIDHeader))
}

func TestRequestID_ErrorBodyRepeatsTheHeader(t *testing.T) {
	response := unroutedWithID(t, "edge-7f3a.b_9")

	assert.Equal(t, "edge-7f3a.b_9", bodyRequestID(t, response))
}

func TestRequestID_NoInboundIDGetsAFreshOne(t *testing.T) {
	response := unroutedWithID(t, "")

	assert.Regexp(t, freshID, response.Header().Get(api.RequestIDHeader))
}

// A newline in a caller's id could forge a log line.
func TestRequestID_InboundIDWithALineBreakIsReplaced(t *testing.T) {
	response := unroutedWithID(t, "abc\r\nlevel=error forged")

	assert.Regexp(t, freshID, response.Header().Get(api.RequestIDHeader))
}

func TestRequestID_InboundIDWithASpaceIsReplaced(t *testing.T) {
	response := unroutedWithID(t, "has space")

	assert.Regexp(t, freshID, response.Header().Get(api.RequestIDHeader))
}

func TestRequestID_ReplacedIDIsTheOneTheBodyRepeats(t *testing.T) {
	response := unroutedWithID(t, "has space")

	assert.Equal(t, response.Header().Get(api.RequestIDHeader), bodyRequestID(t, response))
}

func TestRequestID_InboundIDOf128CharactersIsKept(t *testing.T) {
	inbound := strings.Repeat("a", 128)

	response := unroutedWithID(t, inbound)

	assert.Equal(t, inbound, response.Header().Get(api.RequestIDHeader))
}

func TestRequestID_InboundIDOf129CharactersIsReplaced(t *testing.T) {
	response := unroutedWithID(t, strings.Repeat("a", 129))

	assert.Regexp(t, freshID, response.Header().Get(api.RequestIDHeader))
}

func TestRequestID_SuccessfulResponseCarriesOneToo(t *testing.T) {
	h := newHarness(t)

	response := h.call(anonymous, http.MethodGet, "/healthz", "")

	assert.Equal(t, requestID, response.Header().Get(api.RequestIDHeader))
}

// docs/security-architecture.md: an audit record carries the id of the request
// that caused it, so it can be found from the response, or a log line, that
// names it.
func TestRequestID_AnAuditedWriteRecordsIt(t *testing.T) {
	h := grantHarness(t)

	h.call("olive", http.MethodPut, patsStackGrant, `{"role":"viewer"}`)

	require.Len(t, h.world.Store.Audit, 1)
	assert.Equal(t, requestID, h.world.Store.Audit[0].CorrelationID)
}

// docs/operations.md, "Logs": a line a request logs carries its id, so the id
// a person quotes from an error finds every line about their request.
func TestRequestID_ALineTheRequestLogsCarriesIt(t *testing.T) {
	logs := captureLogs(t)
	h := newHarness(t, api.WithReadiness(minute, api.Dependency{Name: "postgres", Check: down, Essential: true}))

	h.call(anonymous, http.MethodGet, "/readyz", "")

	assert.Equal(t, requestID, logLine(t, logs, "readiness: dependency is down")["request_id"])
}
