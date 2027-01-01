package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/logging"
)

// The tests here drive the real Server over HTTP, in front of the app
// service wired to apptest's in-memory repositories and the real
// authorization engine. The server gives every request the id req-1, so a
// problem body can be asserted as a literal.

// tenantRoot is the prefix of every route of the fixture's tenant.
const tenantRoot = "/v1/tenants/" + string(apptest.Tenant)

// requestID is the id the server gives every request.
const requestID = "req-1"

// fixedRequestID is the option that has a server give every request requestID.
var fixedRequestID = api.WithRequestIDs(func() string { return requestID })

// anonymous sends a request with no principal, as when no session
// authenticated it.
const anonymous = ""

// runningVersion is the version of the api the harnesses serve.
const runningVersion = "v9.8.7"

type harness struct {
	t      *testing.T
	world  *apptest.World
	server *api.Server
}

func newHarness(t *testing.T, options ...api.ServerOption) *harness {
	t.Helper()
	world := apptest.NewWorld(t)
	return &harness{t: t, world: world, server: api.NewServer(world.Service, apptest.Tenant, append(options, fixedRequestID, api.WithVersion(runningVersion))...)}
}

// call sends method path as sub, who the session middleware would have
// authenticated; anonymous sends it with no principal. An empty body sends
// none.
func (h *harness) call(sub, method, path, body string) *httptest.ResponseRecorder {
	return serve(h.t, h.server, sub, newRequest(method, path, body))
}

// givenStackCalled gives stack-1 the name, slug and tags it has before a change.
func (h *harness) givenStackCalled(name, slug string, tags map[string]string) {
	stack := h.world.Store.Stacks[apptest.StackID]
	stack.Name, stack.Slug, stack.Tags = name, slug, tags
	h.world.Store.Stacks[apptest.StackID] = stack
}

func newRequest(method, path, body string) *http.Request {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	return request
}

// serve answers request as sub, and holds the bodies both ways to the spec.
func serve(t *testing.T, server http.Handler, sub string, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	if sub != anonymous {
		request = request.WithContext(apptest.As(sub))
	}
	var sent bytes.Buffer
	request.Body = io.NopCloser(io.TeeReader(request.Body, &sent))
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	assertBodiesMatchSpec(t, request, sent.Bytes(), response)
	return response
}

// The documented bodies of the about:blank problems, with this request's id.
const (
	unauthorizedBody = `{"type":"about:blank","title":"Unauthorized","status":401,"detail":"Sign in to continue.","request_id":"req-1"}`
	forbiddenBody    = `{"type":"about:blank","title":"Forbidden","status":403,"detail":"You don't have permission to do this.","request_id":"req-1"}`
	notFoundBody     = `{"type":"about:blank","title":"Not Found","status":404,"detail":"The resource doesn't exist, or you can't see it.","request_id":"req-1"}`
)

// captureLogs collects what the process logs for the rest of the test, as
// the production logger writes it. The logger is the process's, so no test
// here runs in parallel. Setting it also points the log package at it, which
// restoring the logger alone would leave in place.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buffer bytes.Buffer
	previous, output, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(logging.New(&buffer, logging.Options{JSON: true}))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(output)
		log.SetFlags(flags)
	})
	return &buffer
}

// logLine is the first line logs holds with message msg.
func logLine(t *testing.T, logs *bytes.Buffer, msg string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(logs)
	for decoder.More() {
		var line map[string]any
		require.NoError(t, decoder.Decode(&line))
		if line["msg"] == msg {
			return line
		}
	}
	require.FailNow(t, "no log line with this message", msg)
	return nil
}
