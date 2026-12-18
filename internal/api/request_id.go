package api

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/logging"
)

// RequestIDHeader carries the id that ties a response to the API's log lines.
// Every response has one, and an error body repeats it as request_id, so a
// person reporting a 500 can quote something an operator can search for.
const RequestIDHeader = "X-Request-Id"

// inboundRequestID bounds an id a proxy in front of the API already assigned.
// It is logged, beside the request's own, so the proxy's lines and ours can
// be joined, but only when it is short and plain: a caller-chosen value with
// spaces or newlines could forge a log line.
var inboundRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// withRequestID assigns the request its id before anything else runs, so the
// authentication middleware's 401 and the unrouted 404 carry one too. The id
// goes on the request's context as well, for the audit events the request
// causes and the lines it logs to carry, its debug line naming it first.
//
// The id is always minted here, never taken from the request: a caller
// could choose or repeat one, and a search of the audit log by it would find
// other requests' events.
func (server *Server) withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		id := server.newRequestID()
		response.Header().Set(RequestIDHeader, id)
		ctx := app.WithRequestID(request.Context(), id)
		if inbound := request.Header.Get(RequestIDHeader); inboundRequestID.MatchString(inbound) {
			ctx = logging.With(ctx, slog.String("inbound_request_id", inbound))
		}
		slog.DebugContext(ctx, "request", "method", request.Method, "path", request.URL.Path)
		next.ServeHTTP(response, request.WithContext(ctx))
	})
}

func randomRequestID() string {
	var buffer [16]byte
	// crypto/rand.Read never returns an error on supported platforms.
	_, _ = rand.Read(buffer[:])
	return hex.EncodeToString(buffer[:])
}

// requestIDOf reads the id withRequestID set on the response. The response
// header is the one place every writer can reach without the request, which
// writeProblem is not given.
func requestIDOf(response http.ResponseWriter) string {
	return response.Header().Get(RequestIDHeader)
}
