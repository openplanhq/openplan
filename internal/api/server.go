package api

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/logging"
	"github.com/vishu42/openplan/internal/queue"
	"github.com/vishu42/openplan/internal/strval"
	"github.com/vishu42/openplan/internal/workloadidentity"
)

type Server struct {
	service  *app.Service
	tenantID domain.TenantID
	queue    queue.Reader
	liveLogs LiveLogSubscriber
	// liveLogTicks starts the interval on which an open live stream
	// re-checks its viewer and its log, returning its ticks and how to stop
	// it.
	liveLogTicks func() (<-chan time.Time, func())
	// liveStreamsClosing closes when the process is stopping, which ends
	// every open live stream: http.Server.Shutdown waits for handlers, and a
	// stream otherwise lasts as long as its viewer.
	liveStreamsClosing chan struct{}
	closeLiveStreams   sync.Once
	auth               AuthConfig
	identity           *workloadidentity.Issuer
	version            string
	mux                *http.ServeMux
	handler            http.Handler
	// What /readyz checks, and how long it may take; see WithReadiness.
	dependencies     []Dependency
	readinessTimeout time.Duration
	// newRequestID mints each request's id.
	newRequestID func() string
}

// ServerOption configures optional server dependencies.
type ServerOption func(*Server)

// WithQueueReader enables the queue read endpoint.
func WithQueueReader(reader queue.Reader) ServerOption {
	return func(server *Server) { server.queue = reader }
}

// WithLiveLogs enables following a running command's log over server-sent
// events.
func WithLiveLogs(subscriber LiveLogSubscriber) ServerOption {
	return func(server *Server) { server.liveLogs = subscriber }
}

// WithWorkloadIdentity serves issuer's documents under /oidc and puts the
// subjects a trust policy names into every stack template response. A nil
// issuer, an install with no credential key and so no signing key, is no
// issuer: the documents answer 404 and the subjects are left out.
func WithWorkloadIdentity(issuer *workloadidentity.Issuer) ServerOption {
	return func(server *Server) {
		if issuer != nil {
			server.identity = issuer
		}
	}
}

// WithVersion is the version GET /v1/version answers with. Put it in no answer
// that needs no session: it tells a stranger which known holes to try.
func WithVersion(version string) ServerOption {
	return func(server *Server) { server.version = version }
}

// CloseLiveStreams ends every open live log stream as still live, so each
// viewer reconnects from its last event, to this process once it is back or
// to another replica. Call it before http.Server.Shutdown, which waits for
// handlers and would otherwise wait on every viewer. Safe to call more than
// once.
func (server *Server) CloseLiveStreams() {
	server.closeLiveStreams.Do(func() { close(server.liveStreamsClosing) })
}

// AuthFlow is the subset of the OIDC flow the handlers use. *authentication.Flow
// satisfies it; the interface exists so handler tests need no live IdP.
type AuthFlow interface {
	AuthorizationURL(state, nonce, codeVerifier string) (string, error)
	Exchange(ctx context.Context, code, codeVerifier string) (string, error)
	EndSessionURL(idTokenHint, postLogoutRedirectURI string) string
}

// AuthConfig carries what the browser login routes need.
type AuthConfig struct {
	Flow     AuthFlow
	Verifier authentication.Verifier
	Sealer   *encryption.Cipher
	// PublicURL is the origin the browser reaches, with no trailing slash. It
	// is configured rather than derived from Host or X-Forwarded-Proto, which
	// a caller can spoof.
	PublicURL     string
	SecureCookies bool
	// Sessions persists the app-owned session the callback creates. The
	// browser is handed a reference to it, never the ID token.
	Sessions           authentication.SessionStore
	SessionAbsoluteTTL time.Duration
	SessionIdleTTL     time.Duration
	// LogoutTokenVerifier authenticates back-channel logout notifications.
	// *authentication.OIDCVerifier satisfies it in production.
	LogoutTokenVerifier LogoutTokenVerifier
}

// WithAuth enables the browser login routes.
func WithAuth(cfg AuthConfig) ServerOption {
	return func(server *Server) { server.auth = cfg }
}

// requireCompleteAuthWiring panics if a WithAuth configuration is missing a
// dependency the browser login routes assume is present. Registration is
// gated on Flow alone, so nothing else stops a caller from wiring Flow
// without, say, Sessions — and the handlers dereference Sessions
// unconditionally on every request. Catching that gap here, once, at boot,
// turns a missing dependency into a deterministic startup panic instead of a
// nil-pointer panic (or, for the TTLs, a session that is born already
// expired) on the first real request.
//
// The service is checked alongside the AuthConfig because the callback
// projects the signed-in user through it, so it is now as load-bearing for
// the login routes as the session store is — including its user repository,
// which the callback writes the projection through on every sign-in.
func requireCompleteAuthWiring(service *app.Service, auth AuthConfig) {
	switch {
	case service == nil:
		panic("api: WithAuth configured without a Service")
	case service.Users == nil:
		panic("api: WithAuth configured without a Service user repository")
	case auth.Verifier == nil:
		panic("api: WithAuth configured with a Flow but without a Verifier")
	case auth.Sealer == nil:
		panic("api: WithAuth configured without a Sealer")
	case auth.Sessions == nil:
		panic("api: WithAuth configured without a Sessions store")
	case auth.SessionAbsoluteTTL <= 0:
		panic("api: WithAuth configured without a positive SessionAbsoluteTTL")
	case auth.SessionIdleTTL <= 0:
		panic("api: WithAuth configured without a positive SessionIdleTTL")
	}
}

func NewServer(service *app.Service, tenantID domain.TenantID, options ...ServerOption) *Server {
	server := &Server{
		service:            service,
		tenantID:           tenantID,
		liveLogTicks:       liveLogTicker,
		liveStreamsClosing: make(chan struct{}),
		mux:                http.NewServeMux(),
		newRequestID:       randomRequestID,
	}
	for _, option := range options {
		option(server)
	}

	// Browser login routes. Registered only when auth is configured, so an
	// unauthenticated test server does not expose a half-wired flow. The
	// identity provider is the only way in, so its Flow is what configures
	// them.
	if server.auth.Flow != nil {
		requireCompleteAuthWiring(server.service, server.auth)
		server.mux.HandleFunc("GET /v1/auth/login", server.handleAuthLogin)
		server.mux.HandleFunc("GET /v1/auth/callback", server.handleAuthCallback)
		server.mux.HandleFunc("POST /v1/auth/logout", server.handleAuthLogout)
		server.mux.HandleFunc("POST /v1/auth/backchannel-logout", server.handleBackchannelLogout)
	}

	// Health routes.
	// Reports process liveness for probes and local smoke checks.
	server.mux.HandleFunc("GET /healthz", server.handleHealth)
	// Reports whether the api's dependencies answer, for readiness probes.
	server.mux.HandleFunc("GET /readyz", server.handleReady)

	// Workload identity routes.
	// The issuer's discovery document and signing keys, which a cloud fetches
	// to check a run's token.
	server.mux.HandleFunc("GET "+workloadIdentityDiscoveryPath, server.handleWorkloadIdentityDocument((*workloadidentity.Issuer).Discovery))
	server.mux.HandleFunc("GET "+workloadIdentityJWKSPath, server.handleWorkloadIdentityDocument((*workloadidentity.Issuer).JWKS))

	// Identity route.
	// Returns the authenticated principal's identity, global capabilities, and configured tenant.
	server.mux.HandleFunc("GET /v1/me", server.handleMe)

	// Version route.
	// Says which build of openplan is running, to anyone signed in.
	server.mux.HandleFunc("GET /v1/version", server.handleVersion)

	// Template routes.
	// Registers a GitHub Terraform source as a template and starts syncing it.
	server.handleTenantRoute("POST", "/templates", server.handleCreateTemplate)
	// Lists the tenant's templates, newest first, a page at a time.
	server.handleTenantRoute("GET", "/templates", server.handleListTemplates)
	// Reads one template.
	server.handleTenantRoute("GET", "/templates/{template_id}", server.handleGetTemplate)
	// Points a template at another ref of its repository and syncs it from there.
	server.handleTenantRoute("PATCH", "/templates/{template_id}", server.handleUpdateTemplate)
	// Deletes a template no stack has installed.
	server.handleTenantRoute("DELETE", "/templates/{template_id}", server.handleDeleteTemplate)
	// Syncs a template again, to pick up a new commit or retry a failed sync.
	server.handleTenantRoute("POST", "/templates/{template_id}/syncs", server.handleStartTemplateSync)
	// Lists one template's revisions, newest first, a page at a time.
	server.handleTenantRoute("GET", "/templates/{template_id}/revisions", server.handleListTemplateRevisionsForTemplate)

	// Template revision routes.
	// Lists variables inferred from an immutable registered template revision.
	server.handleTenantRoute("GET", "/template-revisions/{template_revision_id}/variables", server.handleGetTemplateRevisionVariables)

	// Stack routes.
	stackScope := scopedRoutes{server: server, scope: domain.CredentialScopeStack}
	stackTemplateScope := scopedRoutes{server: server, scope: domain.CredentialScopeStackTemplate}
	stackCredentials, stackTemplateCredentials := credentialRoutes{stackScope}, credentialRoutes{stackTemplateScope}
	stackAWS, stackTemplateAWS := awsConnectionRoutes{stackScope}, awsConnectionRoutes{stackTemplateScope}
	// Creates a logical infrastructure stack.
	server.handleTenantRoute("POST", "/stacks", server.handleCreateStack)
	// Lists tenant-owned stacks.
	server.handleTenantRoute("GET", "/stacks", server.handleListStacks)
	// Lists the plans waiting for approval and the failed destroys across
	// every stack the caller can view.
	server.handleTenantRoute("GET", "/attention", server.handleListAttention)
	// Reads one stack with installed templates.
	server.handleTenantRoute("GET", "/stacks/{stack_id}", server.handleGetStack)
	// Changes a stack's name, slug and tags.
	server.handleTenantRoute("PATCH", "/stacks/{stack_id}", server.handleUpdateStack)
	// Deletes a stack whose templates are destroyed or were never applied.
	server.handleTenantRoute("DELETE", "/stacks/{stack_id}", server.handleDeleteStack)
	server.handleTenantRoute("POST", "/stacks/{stack_id}/credentials", stackCredentials.create)
	server.handleTenantRoute("GET", "/stacks/{stack_id}/credentials", stackCredentials.list)
	server.handleTenantRoute("DELETE", "/stacks/{stack_id}/credentials/{credential_id}", stackCredentials.delete)
	// Connect AWS: a stack's sign-in to AWS through roles made in the
	// person's account (#846), and a template's own, which beats it.
	server.handleTenantRoute("GET", "/stacks/{stack_id}/aws-connection", stackAWS.get)
	server.handleTenantRoute("PUT", "/stacks/{stack_id}/aws-connection", stackAWS.start)
	server.handleTenantRoute("POST", "/stacks/{stack_id}/aws-connection/confirm", stackAWS.confirm)
	server.handleTenantRoute("DELETE", "/stacks/{stack_id}/aws-connection", stackAWS.disconnect)
	// Whether a start in an account would register openplan's identity
	// provider there, for the form to show before it starts one.
	server.handleTenantRoute("GET", "/stacks/{stack_id}/aws-connection/identity-provider", stackAWS.identityProvider)
	// Every install's own connection, and every install's Environment, in
	// one list each for the stack's Cloud credentials page (#854).
	server.handleTenantRoute("GET", "/stacks/{stack_id}/template-aws-connections", server.handleListStackTemplateAWSConnections)
	server.handleTenantRoute("GET", "/stacks/{stack_id}/template-credentials", server.handleListStackTemplateCredentials)
	// Installs a registered template into a stack.
	server.handleTenantRoute("POST", "/stacks/{stack_id}/templates", server.handleAddTemplateToStack)
	// Replaces the whole desired config for an installed stack template.
	server.handleTenantRoute("PUT", "/stack-templates/{stack_template_id}/config", server.handleUpdateStackTemplateConfig)
	// Stages an installed stack template to a newer template revision.
	server.handleTenantRoute("POST", "/stack-templates/{stack_template_id}/change-revision", server.handleChangeStackTemplateRevision)

	// Template run routes.
	// Starts a Terraform operation for an installed stack template.
	server.handleTenantRoute("POST", "/stack-templates/{stack_template_id}/runs", server.handleStartTemplateRun)
	server.handleTenantRoute("POST", "/stack-templates/{stack_template_id}/credentials", stackTemplateCredentials.create)
	server.handleTenantRoute("GET", "/stack-templates/{stack_template_id}/credentials", stackTemplateCredentials.list)
	server.handleTenantRoute("DELETE", "/stack-templates/{stack_template_id}/credentials/{credential_id}", stackTemplateCredentials.delete)
	server.handleTenantRoute("GET", "/stack-templates/{stack_template_id}/aws-connection", stackTemplateAWS.get)
	server.handleTenantRoute("PUT", "/stack-templates/{stack_template_id}/aws-connection", stackTemplateAWS.start)
	server.handleTenantRoute("POST", "/stack-templates/{stack_template_id}/aws-connection/confirm", stackTemplateAWS.confirm)
	server.handleTenantRoute("DELETE", "/stack-templates/{stack_template_id}/aws-connection", stackTemplateAWS.disconnect)
	server.handleTenantRoute("GET", "/stack-templates/{stack_template_id}/aws-connection/identity-provider", stackTemplateAWS.identityProvider)
	// Lists runs for an installed stack template, most recent first, a page at a time.
	server.handleTenantRoute("GET", "/stack-templates/{stack_template_id}/runs", server.handleListTemplateRuns)
	// Reads one run by its number within the stack template, which is how a
	// run's page is addressed.
	server.handleTenantRoute("GET", "/stack-templates/{stack_template_id}/runs/{run_number}", server.handleGetTemplateRunByNumber)
	// Reads the current state of a template run.
	server.handleTenantRoute("GET", "/template-runs/{run_id}", server.handleGetTemplateRun)
	// Lists the resources a run's plan changes, removals first, a page at a time.
	server.handleTenantRoute("GET", "/template-runs/{run_id}/changes", server.handleListTemplateRunResourceChanges)
	// Lists persisted log metadata for all phases of a template run.
	server.handleTenantRoute("GET", "/template-runs/{run_id}/logs", server.handleListTemplateRunLogs)
	// Reads one persisted log body by the log's name, such as plan-1.
	server.handleTenantRoute("GET", "/template-runs/{run_id}/logs/{name}", server.handleGetTemplateRunLog)
	// Follows one log live, as server-sent events, while its command runs.
	server.handleTenantRoute("GET", "/template-runs/{run_id}/logs/{name}/events", server.handleStreamTemplateRunLog)

	// User search routes.
	// Searches signed-in users by display name or email.
	server.handleTenantRoute("GET", "/users/search", server.handleSearchUsers)

	// Queue route.
	// Lists the work items the caller queued.
	server.handleTenantRoute("GET", "/queue", server.handleListQueue)

	// Stack grant routes.
	// Lists grants for a stack.
	server.handleTenantRoute("GET", "/stacks/{stack_id}/grants", server.handleListStackGrants)
	// Sets one person's role on a stack, creating or replacing their grant.
	server.handleTenantRoute("PUT", "/stacks/{stack_id}/grants/{user_sub}", server.handleAssignStackRole)
	// Revokes a role from a stack.
	server.handleTenantRoute("DELETE", "/stacks/{stack_id}/grants/{user_sub}", server.handleRevokeStackRole)

	// Platform grant routes, the stack grant routes on the platform singleton.
	// Tenant-scoped like every resource route: an api serves one tenant.
	// Lists who holds a platform role.
	server.handleTenantRoute("GET", "/platform/grants", server.handleListPlatformGrants)
	// Sets one person's platform role, creating or replacing their grant.
	server.handleTenantRoute("PUT", "/platform/grants/{user_sub}", server.handleAssignPlatformRole)
	// Revokes a person's platform role.
	server.handleTenantRoute("DELETE", "/platform/grants/{user_sub}", server.handleRevokePlatformRole)

	// Template run decision routes.
	// Records approval for a waiting template run.
	server.handleTenantRoute("POST", "/template-runs/{run_id}/approve", server.handleApproveRun)
	// Discards a template run's plan waiting for approval.
	server.handleTenantRoute("POST", "/template-runs/{run_id}/discard", server.handleDiscardRun)
	// Ends a queued or running template run whose workflow is gone.
	server.handleTenantRoute("POST", "/template-runs/{run_id}/end", server.handleEndRun)
	server.handler = withErrorEnvelope(server.mux)
	return server
}

// withErrorEnvelope answers requests no route matches with a problem
// document. Left to itself the mux writes plain text: "404 page not found",
// or "Method Not Allowed" with an Allow header.
//
// Only unrouted requests are touched. mux.Handler reports the pattern a
// request would reach, and it is empty exactly when the mux would answer with
// one of those two errors; a redirect to a canonical path still has one.
func withErrorEnvelope(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if _, pattern := mux.Handler(request); pattern != "" {
			mux.ServeHTTP(response, request)
			return
		}
		// Let the mux decide 404 or 405 and set Allow, then replace only
		// its plain-text body.
		unrouted := &unroutedResponse{header: response.Header()}
		mux.ServeHTTP(unrouted, request)
		if unrouted.status == http.StatusMethodNotAllowed {
			writeProblem(response, blankProblem(http.StatusMethodNotAllowed, "This route doesn't accept this method; Allow lists the ones it does."))
			return
		}
		writeProblem(response, blankProblem(http.StatusNotFound, notFoundDetail))
	})
}

// unroutedResponse records the status the mux chose for an unrouted request
// and discards its body. Headers go straight to the real response, so Allow
// arrives with the envelope.
type unroutedResponse struct {
	header http.Header
	status int
}

func (response *unroutedResponse) Header() http.Header            { return response.header }
func (response *unroutedResponse) Write(body []byte) (int, error) { return len(body), nil }
func (response *unroutedResponse) WriteHeader(status int)         { response.status = status }

// NewAuthenticatedServer requires a session on every route except the health
// probes, the sign-in routes and the workload identity issuer's documents.
func NewAuthenticatedServer(service *app.Service, tenantID domain.TenantID, options ...ServerOption) *Server {
	server := NewServer(service, tenantID, options...)
	// No verifier here. The middleware authenticates against the session store
	// alone, so the only place a token is verified is the OIDC callback, which
	// reaches its verifier through server.auth. This used to take a verifier of
	// its own for the Bearer path, which had to be kept the same instance as
	// server.auth.Verifier by hand because nothing in the type system said so.
	server.handler = authentication.RequireAuthentication(
		server.auth.Sessions,
		server.auth.SessionIdleTTL,
		// One clock for the whole server: sessions age by the time handlers stamp.
		server.service.Clock.Now,
		// Sign-in has to be reachable before there is a session, and neither
		// a probe nor a cloud checking a run's token has one.
		"/healthz", "/readyz", "/v1/auth/login", "/v1/auth/callback", "/v1/auth/logout", "/v1/auth/backchannel-logout",
		workloadIdentityDiscoveryPath, workloadIdentityJWKSPath,
	)(server.handler)
	return server
}

// handleMe returns the authenticated principal's identity, global capabilities,
// and the configured tenant ID.
func (server *Server) handleMe(response http.ResponseWriter, request *http.Request) {
	principal, ok := authentication.PrincipalFromContext(request.Context())
	if !ok {
		writeAppError(response, app.ErrUnauthenticated)
		return
	}
	capabilities, err := server.service.ResolvePlatformCapabilities(request.Context(), server.tenantID)
	if err != nil {
		writeAppError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, meFromPrincipal(principal, server.tenantID, globalCapabilities(capabilities)))
}

// versionResponse is this api's own build (internal/version). The executor and
// the web server can run another in the middle of an upgrade.
type versionResponse struct {
	Version string `json:"version"`
}

// handleVersion says which build of openplan this api is.
func (server *Server) handleVersion(response http.ResponseWriter, request *http.Request) {
	if _, ok := authentication.PrincipalFromContext(request.Context()); !ok {
		writeAppError(response, app.ErrUnauthenticated)
		return
	}
	writeJSON(response, http.StatusOK, versionResponse{Version: server.version})
}

// loggedPathIDs are the path IDs a tenant route puts on its context, so each
// line it logs names the tenant and what it acted on.
var loggedPathIDs = []string{"tenant_id", "stack_id", "stack_template_id", "template_id", "run_id"}

// tenantPrefix roots every tenant route. handleTenantRoute adds it, so no
// route can carry the prefix without the configured-tenant check.
const tenantPrefix = "/v1/tenants/{tenant_id}"

// handleTenantRoute answers 404 before handler runs for another tenant, and for
// a path ID Postgres text can't hold (%00 or %ff decoded): no row has one, and
// the store would fail on it with an encoding error, a 500, rather than find
// nothing. The decoded path holds every ID in it, so one check covers them all.
// A query parameter Postgres can't hold is a query that can't be read, a 400,
// for the same reason: a search would fail on it in the store. Every
// parameter is checked, read by the route or not, so no list of them is kept.
func (server *Server) handleTenantRoute(method, path string, handler http.HandlerFunc) {
	server.mux.HandleFunc(method+" "+tenantPrefix+path, func(response http.ResponseWriter, request *http.Request) {
		if domain.TenantID(request.PathValue("tenant_id")) != server.tenantID || !strval.StorableText(request.URL.Path) {
			writeProblem(response, blankProblem(http.StatusNotFound, notFoundDetail))
			return
		}
		if unstorable := unstorableParameters(request.URL.Query()); len(unstorable) > 0 {
			writeProblem(response, invalidQueryProblem(unstorable))
			return
		}
		var ids []slog.Attr
		for _, name := range loggedPathIDs {
			if id := request.PathValue(name); id != "" {
				ids = append(ids, slog.String(name, id))
			}
		}
		handler(response, request.WithContext(logging.With(request.Context(), ids...)))
	})
}

// unstorableParameters is an entry, in name order, for each query parameter
// with a value Postgres text can't hold.
func unstorableParameters(query url.Values) []problemFieldError {
	var entries []problemFieldError
	for _, name := range slices.Sorted(maps.Keys(query)) {
		if slices.ContainsFunc(query[name], func(value string) bool { return !strval.StorableText(value) }) {
			entries = append(entries, problemFieldError{
				Parameter: name, Issue: app.IssueInvalidFormat, Detail: name + " can't hold a NUL character or invalid UTF-8",
			})
		}
	}
	return entries
}

func (server *Server) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	server.withRequestID(server.handler).ServeHTTP(response, request)
}

// maxRequestBodyBytes caps every JSON request body. The largest legitimate one
// is a credential or a run's variables, a few kilobytes; a megabyte leaves
// room for those to grow while keeping one request from holding unbounded
// memory, since the body is buffered whole before it is validated.
const maxRequestBodyBytes = 1 << 20

func decodeRequestBody(response http.ResponseWriter, request *http.Request, destination any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(response, request.Body, maxRequestBodyBytes))
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		if !writeRequestTooLarge(response, err) {
			writeMalformedBody(response, schemaMismatch)
		}
		return false
	}
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		writeMalformedBody(response, notOneObject)
		return false
	}
	bodyDecoder := json.NewDecoder(bytes.NewReader(raw))
	bodyDecoder.DisallowUnknownFields()
	if err := bodyDecoder.Decode(destination); err != nil {
		writeMalformedBody(response, schemaMismatch)
		return false
	}
	// Trailing bytes count toward the cap too, so this read can be the one
	// that crosses it.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if !writeRequestTooLarge(response, err) {
			writeMalformedBody(response, notOneObject)
		}
		return false
	}
	if holdsNUL(reflect.ValueOf(destination)) {
		writeMalformedBody(response, nulInString)
		return false
	}
	return true
}

// holdsNUL reports whether a string a body decoded into holds a NUL. Postgres
// text can't store one, so the store would fail on it with an encoding error,
// a 500, and tofu can't be handed one in an environment variable either.
// Invalid UTF-8 needs no check: decoding made it U+FFFD. A json.RawMessage is
// left to its own validation; config's refuses a NUL under the variable that
// holds it, where a form can show it.
func holdsNUL(value reflect.Value) bool {
	switch value.Kind() { //nolint:exhaustive // the other kinds hold no string
	case reflect.String:
		return strings.ContainsRune(value.String(), 0)
	case reflect.Pointer:
		return !value.IsNil() && holdsNUL(value.Elem())
	case reflect.Struct:
		for _, field := range value.Fields() {
			if holdsNUL(field) {
				return true
			}
		}
	case reflect.Slice:
		if value.Type() == reflect.TypeFor[json.RawMessage]() {
			return false
		}
		for i := range value.Len() {
			if holdsNUL(value.Index(i)) {
				return true
			}
		}
	case reflect.Map:
		for key, item := range value.Seq2() {
			if holdsNUL(key) || holdsNUL(item) {
				return true
			}
		}
	}
	return false
}

const (
	schemaMismatch = "The request body doesn't match the expected schema: a field is unknown or has the wrong type."
	notOneObject   = "The request body must be exactly one JSON object."
	nulInString    = "A string in the request body holds a NUL character, which openplan can't store."
	notFoundDetail = "The resource doesn't exist, or you can't see it."
)

// writeMalformedBody is the 400 for a body that can't be parsed, as opposed
// to the 422 for one that parses but breaks a rule. A client shouldn't send
// one, so the detail is for whoever is debugging it.
func writeMalformedBody(response http.ResponseWriter, detail string) {
	writeProblem(response, problemDocument{
		Type: problemTypeURI("malformed-body"), Title: "The request body can't be read",
		Status: http.StatusBadRequest, Detail: detail,
	})
}

// decodeOptionalRequestBody is decodeRequestBody for an action whose body
// carries nothing it needs: no body at all is accepted as {}, and anything
// sent must still be one JSON object that matches destination.
func decodeOptionalRequestBody(response http.ResponseWriter, request *http.Request, destination any) bool {
	reader := bufio.NewReader(request.Body)
	if _, err := reader.Peek(1); errors.Is(err, io.EOF) {
		return true
	}
	request.Body = struct {
		io.Reader
		io.Closer
	}{reader, request.Body}
	return decodeRequestBody(response, request, destination)
}

// writeRequestTooLarge answers 413 when err is the body cap tripping, and
// reports whether it did.
func writeRequestTooLarge(response http.ResponseWriter, err error) bool {
	if _, ok := errors.AsType[*http.MaxBytesError](err); !ok {
		return false
	}
	writeProblem(response, blankProblem(http.StatusRequestEntityTooLarge, "The request body must not exceed 1 MiB."))
	return true
}

// The issuer's documents are served at a fixed path: the default issuer is
// <OPENPLAN_PUBLIC_URL>/oidc, and an operator who names another one copies
// them from here.
const (
	workloadIdentityDiscoveryPath = workloadidentity.DefaultIssuerPath + workloadidentity.DiscoveryPath
	workloadIdentityJWKSPath      = workloadidentity.DefaultIssuerPath + workloadidentity.JWKSPath
)

// handleWorkloadIdentityDocument serves one of the issuer's documents. They
// are public by design and change only when a key is added, so a cloud may
// cache them for five minutes.
func (server *Server) handleWorkloadIdentityDocument(document func(*workloadidentity.Issuer) ([]byte, error)) http.HandlerFunc {
	return func(response http.ResponseWriter, _ *http.Request) {
		if server.identity == nil {
			writeAppError(response, app.ErrNotFound)
			return
		}
		body, err := document(server.identity)
		if err != nil {
			writeAppError(response, err)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		response.Header().Set("Cache-Control", "public, max-age=300")
		_, _ = response.Write(body)
	}
}

func (server *Server) handleSearchUsers(response http.ResponseWriter, request *http.Request) {
	page, ok := readPageRequest(response, request)
	if !ok {
		return
	}

	users, err := server.service.SearchUsers(request.Context(), app.SearchUsersCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		StackID:  domain.StackID(request.URL.Query().Get("stack_id")),
		Query:    request.URL.Query().Get("q"),
		Page:     page,
	})
	if err != nil {
		slog.DebugContext(request.Context(), "handleSearchUsers error", "error", err)
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newListResponse(users.Items, users.NextCursor))
}

// handleCreateTemplate answers 202 with the template, whether the source was
// new or already registered: either way a sync of it was just queued.
func (server *Server) handleCreateTemplate(response http.ResponseWriter, request *http.Request) {
	var body registerTemplateRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	started, err := server.service.RegisterTemplate(request.Context(), app.RegisterTemplateCommand{
		TenantID:  domain.TenantID(request.PathValue("tenant_id")),
		RepoOwner: body.RepoOwner,
		RepoName:  body.RepoName,
		SourceRef: body.SourceRef,
		RootPath:  body.RootPath,
	})
	server.writeSyncStarted(response, request, started, err)
}

func (server *Server) handleListTemplates(response http.ResponseWriter, request *http.Request) {
	page, ok := readPageRequest(response, request)
	if !ok {
		return
	}
	templates, err := server.service.ListTemplates(request.Context(), app.ListTemplatesCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		Page:     page,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	now := server.service.Clock.Now()
	items := mapItems(templates.Items, func(template domain.Template) templateResponse { return newTemplateResponse(template, now) })
	writeJSON(response, http.StatusOK, newListResponse(items, templates.NextCursor))
}

func (server *Server) handleGetTemplate(response http.ResponseWriter, request *http.Request) {
	template, err := server.service.GetTemplate(request.Context(), app.GetTemplateCommand{
		TenantID:   domain.TenantID(request.PathValue("tenant_id")),
		TemplateID: domain.TemplateID(request.PathValue("template_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newTemplateResponse(template, server.service.Clock.Now()))
}

// handleUpdateTemplate answers 202 with the template on its new ref, whose
// latest_sync is the sync of that ref just queued. The ref is the only field
// that changes; the decoder refuses any other.
func (server *Server) handleUpdateTemplate(response http.ResponseWriter, request *http.Request) {
	var body updateTemplateRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	started, err := server.service.ChangeTemplateRef(request.Context(), app.ChangeTemplateRefCommand{
		TenantID:   domain.TenantID(request.PathValue("tenant_id")),
		TemplateID: domain.TemplateID(request.PathValue("template_id")),
		SourceRef:  body.SourceRef,
	})
	server.writeSyncStarted(response, request, started, err)
}

func (server *Server) handleDeleteTemplate(response http.ResponseWriter, request *http.Request) {
	err := server.service.DeleteTemplate(request.Context(), app.DeleteTemplateCommand{
		TenantID:   domain.TenantID(request.PathValue("tenant_id")),
		TemplateID: domain.TemplateID(request.PathValue("template_id")),
	})
	writeNoContent(response, err)
}

// handleStartTemplateSync answers 202 with the template, not the sync: a sync
// has no read of its own, and the template is what a client follows (owner
// decision, 2026-10-21).
func (server *Server) handleStartTemplateSync(response http.ResponseWriter, request *http.Request) {
	var body startTemplateSyncRequest
	if !decodeOptionalRequestBody(response, request, &body) {
		return
	}

	started, err := server.service.StartTemplateSync(request.Context(), app.StartTemplateSyncCommand{
		TenantID:   domain.TenantID(request.PathValue("tenant_id")),
		TemplateID: domain.TemplateID(request.PathValue("template_id")),
	})
	server.writeSyncStarted(response, request, started, err)
}

func (server *Server) handleListTemplateRevisionsForTemplate(response http.ResponseWriter, request *http.Request) {
	page, ok := readPageRequest(response, request)
	if !ok {
		return
	}
	revisions, err := server.service.ListTemplateRevisionsForTemplate(request.Context(), app.ListTemplateRevisionsForTemplateCommand{
		TenantID:   domain.TenantID(request.PathValue("tenant_id")),
		TemplateID: domain.TemplateID(request.PathValue("template_id")),
		Page:       page,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newListResponse(mapItems(revisions.Items, newTemplateRevisionResponse), revisions.NextCursor))
}

func (server *Server) handleGetTemplateRevisionVariables(response http.ResponseWriter, request *http.Request) {
	variables, err := server.service.GetTemplateRevisionVariables(request.Context(), app.GetTemplateRevisionVariablesCommand{
		TenantID:           domain.TenantID(request.PathValue("tenant_id")),
		TemplateRevisionID: domain.TemplateRevisionID(request.PathValue("template_revision_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	// Not paged: a revision's variables are fixed, and a form needs all of them.
	writeJSON(response, http.StatusOK, newListResponse(variables, ""))
}

func (server *Server) handleCreateStack(response http.ResponseWriter, request *http.Request) {
	var body createStackRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	stack, err := server.service.CreateStack(request.Context(), app.CreateStackCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		Name:     body.Name,
		Slug:     body.Slug,
		Tags:     body.Tags,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	server.writeStack(response, request, http.StatusCreated, stack)
}

func (server *Server) handleUpdateStack(response http.ResponseWriter, request *http.Request) {
	var body updateStackRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	stack, err := server.service.UpdateStack(request.Context(), app.UpdateStackCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		StackID:  domain.StackID(request.PathValue("stack_id")),
		Name:     body.Name,
		Slug:     body.Slug,
		Tags:     body.Tags,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}
	server.writeStack(response, request, http.StatusOK, stack)
}

// writeStack answers a write of a stack with the stack, and what the caller may
// do on it.
func (server *Server) writeStack(response http.ResponseWriter, request *http.Request, status int, stack domain.Stack) {
	caps, err := app.ResolveStackCapabilities(request.Context(), server.service.Authorization, stack.ID)
	if err != nil {
		writeAppError(response, err)
		return
	}
	if status == http.StatusCreated {
		setLocation(response, request, "stacks", string(stack.ID))
	}
	writeJSON(response, status, newStackResponse(stack, caps))
}

func (server *Server) handleListStacks(response http.ResponseWriter, request *http.Request) {
	page, ok := readPageRequest(response, request)
	if !ok {
		return
	}
	summaries, err := server.service.ListStackSummaries(request.Context(), app.ListStacksCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		Page:     page,
		Query:    request.URL.Query().Get("q"),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	stacks := make([]domain.Stack, 0, len(summaries.Items))
	for _, summary := range summaries.Items {
		stacks = append(stacks, summary.Stack)
	}
	capsByID, err := app.ResolveStacksCapabilities(request.Context(), server.service.Authorization, stacks)
	if err != nil {
		writeAppError(response, err)
		return
	}

	body := make([]stackListItemResponse, 0, len(summaries.Items))
	for _, summary := range summaries.Items {
		body = append(body, stackListItemResponse{
			stackResponse:        newStackResponse(summary.Stack, capsByID[summary.Stack.ID]),
			AppliedTemplateCount: summary.AppliedTemplateCount,
			Activity: stackActivityResponse{
				Kind: string(summary.Activity.Kind),
				At:   summary.Activity.At.UTC().Format(time.RFC3339Nano),
			},
		})
	}
	writeJSON(response, http.StatusOK, newListResponse(body, summaries.NextCursor))
}

func (server *Server) handleListAttention(response http.ResponseWriter, request *http.Request) {
	items, err := server.service.ListAttention(request.Context(), app.ListAttentionCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	// Not paged: it is computed in memory from every visible template, and
	// every screen that reads it needs all of it.
	writeJSON(response, http.StatusOK, newListResponse(mapItems(items, newAttentionItemResponse), ""))
}

func (server *Server) handleGetStack(response http.ResponseWriter, request *http.Request) {
	view, err := server.service.GetStack(request.Context(), app.GetStackCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		StackID:  domain.StackID(request.PathValue("stack_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newStackViewResponse(view, server.identity))
}

func (server *Server) handleDeleteStack(response http.ResponseWriter, request *http.Request) {
	err := server.service.DeleteStack(request.Context(), app.DeleteStackCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		StackID:  domain.StackID(request.PathValue("stack_id")),
	})
	writeNoContent(response, err)
}

// credentialRoutes serves one scope's credentials: a stack's, or a stack
// template's. The two scopes differ only in which path parameter names the
// owner, so one set of handlers serves both.
// scopedRoutes serves a resource that lives at both of a stack's scopes: the
// stack's own, under /stacks/{stack_id}, and one template's, under
// /stack-templates/{stack_template_id}. Credentials and AWS connections do.
type scopedRoutes struct {
	server *Server
	scope  domain.CredentialScope
}

// credentialRoutes serves a stack's or a template's Environment entries.
type credentialRoutes struct{ scopedRoutes }

// ownerParam is the path parameter naming the owner: stack_id or
// stack_template_id.
func (routes scopedRoutes) ownerParam() string {
	return string(routes.scope) + "_id"
}

// owner reads the owning stack or stack template's id from the path; the
// other stays empty, which is how the service tells the scopes apart.
func (routes scopedRoutes) owner(request *http.Request) (domain.StackID, domain.StackTemplateID) {
	id := request.PathValue(routes.ownerParam())
	if routes.scope == domain.CredentialScopeStack {
		return domain.StackID(id), ""
	}
	return "", domain.StackTemplateID(id)
}

// debug logs one credential request event with its scope; the tenant and the
// owner come from the route (loggedPathIDs), so every line names what it
// acted on.
func (routes credentialRoutes) debug(request *http.Request, event string, args ...any) {
	slog.DebugContext(request.Context(), "credential "+event, append([]any{"scope", routes.scope}, args...)...)
}

// create stores a credential value; only a value marked not sensitive comes back.
func (routes credentialRoutes) create(response http.ResponseWriter, request *http.Request) {
	var body credentialRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}
	routes.debug(request, "create request", "name", body.Name, "value_present", body.Value != "")
	stackID, stackTemplateID := routes.owner(request)
	credential, err := routes.server.service.CreateCredential(request.Context(), app.CreateCredentialCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")), Scope: routes.scope,
		StackID: stackID, StackTemplateID: stackTemplateID, Name: body.Name, Value: body.Value, Sensitive: body.Sensitive,
	})
	if err != nil {
		routes.debug(request, "create failed", "name", body.Name, "error", err)
		writeAppError(response, err)
		return
	}
	routes.debug(request, "create succeeded", "credential_id", credential.ID, "name", credential.Name)
	writeJSON(response, http.StatusCreated, credential)
}

// list returns credential metadata, with values only for credentials that are
// not sensitive.
func (routes credentialRoutes) list(response http.ResponseWriter, request *http.Request) {
	routes.debug(request, "list request")
	stackID, stackTemplateID := routes.owner(request)
	credentials, err := routes.server.service.ListCredentials(request.Context(), app.ListCredentialsCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")), Scope: routes.scope,
		StackID: stackID, StackTemplateID: stackTemplateID,
	})
	if err != nil {
		routes.debug(request, "list failed", "error", err)
		writeAppError(response, err)
		return
	}
	routes.debug(request, "list succeeded", "count", len(credentials))
	writeJSON(response, http.StatusOK, newListResponse(credentials, ""))
}

// handleListStackTemplateCredentials answers a stack's Cloud credentials
// page with every install's Environment in one list, each credential
// carrying its install's id (#854). It is one page, as one install's is.
func (server *Server) handleListStackTemplateCredentials(response http.ResponseWriter, request *http.Request) {
	credentials, err := server.service.ListStackTemplateCredentials(request.Context(),
		domain.TenantID(request.PathValue("tenant_id")), domain.StackID(request.PathValue("stack_id")))
	if err != nil {
		writeAppError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, newListResponse(credentials, ""))
}

// delete deletes one credential after authorization.
func (routes credentialRoutes) delete(response http.ResponseWriter, request *http.Request) {
	credentialID := request.PathValue("credential_id")
	routes.debug(request, "delete request", "credential_id", credentialID)
	stackID, stackTemplateID := routes.owner(request)
	err := routes.server.service.DeleteCredential(request.Context(), app.DeleteCredentialCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")), StackID: stackID, StackTemplateID: stackTemplateID,
		CredentialID: domain.CredentialID(credentialID),
	})
	if err != nil {
		routes.debug(request, "delete failed", "credential_id", credentialID, "error", err)
		writeAppError(response, err)
		return
	}
	routes.debug(request, "delete succeeded", "credential_id", credentialID)
	response.WriteHeader(http.StatusNoContent)
}

func (server *Server) handleAddTemplateToStack(response http.ResponseWriter, request *http.Request) {
	var body addTemplateToStackRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	configJSON, ok := stackTemplateConfigJSON(response, body.Config)
	if !ok {
		return
	}

	stackTemplate, err := server.service.AddTemplateToStack(request.Context(), app.AddTemplateToStackCommand{
		TenantID:           domain.TenantID(request.PathValue("tenant_id")),
		StackID:            domain.StackID(request.PathValue("stack_id")),
		TemplateRevisionID: domain.TemplateRevisionID(body.TemplateRevisionID),
		Key:                body.Key,
		ConfigJSON:         configJSON,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusCreated, newStackTemplateResponse(stackTemplate, server.identity))
}

func (server *Server) handleUpdateStackTemplateConfig(response http.ResponseWriter, request *http.Request) {
	var body updateStackTemplateConfigRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}
	// The edit replaces the whole config, so a missing one would wipe every
	// value rather than leave them alone; it is sent on as empty, and the
	// app refuses it. Send {} to clear the config on purpose.
	configJSON, ok := stackTemplateConfigJSON(response, body.Config)
	if !ok {
		return
	}

	stackTemplate, err := server.service.UpdateStackTemplateConfig(request.Context(), app.UpdateStackTemplateConfigCommand{
		TenantID:        domain.TenantID(request.PathValue("tenant_id")),
		StackTemplateID: domain.StackTemplateID(request.PathValue("stack_template_id")),
		ConfigJSON:      configJSON,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newStackTemplateResponse(stackTemplate, server.identity))
}

func (server *Server) handleChangeStackTemplateRevision(response http.ResponseWriter, request *http.Request) {
	var body changeStackTemplateRevisionRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	configJSON, ok := stackTemplateConfigJSON(response, body.Config)
	if !ok {
		return
	}

	stackTemplate, err := server.service.ChangeStackTemplateRevision(request.Context(), app.ChangeStackTemplateRevisionCommand{
		TenantID:                 domain.TenantID(request.PathValue("tenant_id")),
		StackTemplateID:          domain.StackTemplateID(request.PathValue("stack_template_id")),
		TargetTemplateRevisionID: domain.TemplateRevisionID(body.TargetTemplateRevisionID),
		ConfigJSON:               configJSON,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newStackTemplateResponse(stackTemplate, server.identity))
}

func (server *Server) handleStartTemplateRun(response http.ResponseWriter, request *http.Request) {
	var body startTemplateRunRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	run, err := server.service.StartTemplateRun(request.Context(), app.StartTemplateRunCommand{
		TenantID:        domain.TenantID(request.PathValue("tenant_id")),
		StackTemplateID: domain.StackTemplateID(request.PathValue("stack_template_id")),
		Operation:       domain.OperationType(body.Operation),
		AutoApprove:     body.AutoApprove,
	})
	writeRunQueued(response, request, run, err)
}

func (server *Server) handleGetTemplateRun(response http.ResponseWriter, request *http.Request) {
	run, err := server.service.GetTemplateRun(request.Context(), app.GetTemplateRunCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		RunID:    domain.TemplateRunID(request.PathValue("run_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newTemplateRunResponse(run))
}

func (server *Server) handleListTemplateRuns(response http.ResponseWriter, request *http.Request) {
	page, ok := readPageRequest(response, request)
	if !ok {
		return
	}
	runs, err := server.service.ListTemplateRuns(request.Context(), app.ListTemplateRunsCommand{
		TenantID:        domain.TenantID(request.PathValue("tenant_id")),
		StackTemplateID: domain.StackTemplateID(request.PathValue("stack_template_id")),
		Page:            page,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newListResponse(mapItems(runs.Items, newTemplateRunResponse), runs.NextCursor))
}

// handleGetTemplateRunByNumber reads a run by the number its page is
// addressed by, so a run beyond the first page of the list can still be
// opened. A number that isn't one names no run, which is a 404, as an unknown
// log name is.
func (server *Server) handleGetTemplateRunByNumber(response http.ResponseWriter, request *http.Request) {
	runNumber, err := strconv.Atoi(request.PathValue("run_number"))
	if err != nil {
		writeAppError(response, app.ErrNotFound)
		return
	}
	run, err := server.service.GetTemplateRunByNumber(request.Context(), app.GetTemplateRunByNumberCommand{
		TenantID:        domain.TenantID(request.PathValue("tenant_id")),
		StackTemplateID: domain.StackTemplateID(request.PathValue("stack_template_id")),
		RunNumber:       runNumber,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newTemplateRunResponse(run))
}

func (server *Server) handleGetTemplateRunLog(response http.ResponseWriter, request *http.Request) {
	content, err := server.service.GetTemplateRunLog(request.Context(), app.GetTemplateRunLogCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		RunID:    domain.TemplateRunID(request.PathValue("run_id")),
		Name:     request.PathValue("name"),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	response.Header().Set("Content-Type", "text/plain; charset=utf-8")
	response.WriteHeader(http.StatusOK)
	_, _ = response.Write(content)
}

func (server *Server) handleListTemplateRunResourceChanges(response http.ResponseWriter, request *http.Request) {
	page, ok := readPageRequest(response, request)
	if !ok {
		return
	}
	changes, err := server.service.ListTemplateRunResourceChanges(request.Context(), app.ListTemplateRunResourceChangesCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		RunID:    domain.TemplateRunID(request.PathValue("run_id")),
		Page:     page,
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newListResponse(mapItems(changes.Items, newPlanResourceChangeResponse), changes.NextCursor))
}

func (server *Server) handleListTemplateRunLogs(response http.ResponseWriter, request *http.Request) {
	logs, err := server.service.ListTemplateRunLogs(request.Context(), app.ListTemplateRunLogsCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		RunID:    domain.TemplateRunID(request.PathValue("run_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newListResponse(mapItems(logs, newTemplateRunLogResponse), ""))
}

func (server *Server) handleApproveRun(response http.ResponseWriter, request *http.Request) {
	var body approveRunRequest
	if !decodeOptionalRequestBody(response, request, &body) {
		return
	}

	run, err := server.service.ApproveRun(request.Context(), app.ApproveRunCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		RunID:    domain.TemplateRunID(request.PathValue("run_id")),
	})
	writeRunQueued(response, request, run, err)
}

func (server *Server) handleDiscardRun(response http.ResponseWriter, request *http.Request) {
	var body runReasonRequest
	if !decodeOptionalRequestBody(response, request, &body) {
		return
	}

	err := server.service.DiscardRun(request.Context(), app.DiscardRunCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		RunID:    domain.TemplateRunID(request.PathValue("run_id")),
		Reason:   body.Reason,
	})
	writeNoContent(response, err)
}

func (server *Server) handleEndRun(response http.ResponseWriter, request *http.Request) {
	var body runReasonRequest
	if !decodeOptionalRequestBody(response, request, &body) {
		return
	}

	err := server.service.EndRun(request.Context(), app.EndRunCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		RunID:    domain.TemplateRunID(request.PathValue("run_id")),
		Reason:   body.Reason,
	})
	writeNoContent(response, err)
}

// setLocation points a 201 or 202 at the URL that reads back the resource it
// created or set working, under the request's tenant. An installed template and a credential have no
// read of their own, so their responses carry none.
func setLocation(response http.ResponseWriter, request *http.Request, collection, id string) {
	response.Header().Set("Location", "/v1/tenants/"+url.PathEscape(request.PathValue("tenant_id"))+"/"+collection+"/"+url.PathEscape(id))
}

// writeSyncStarted answers a request that queued a template sync: 202 with
// the template, its Location the template the client follows the sync at.
func (server *Server) writeSyncStarted(response http.ResponseWriter, request *http.Request, started app.StartedTemplateSync, err error) {
	if err != nil {
		writeAppError(response, err)
		return
	}
	setLocation(response, request, "templates", string(started.Template.ID))
	writeJSON(response, http.StatusAccepted, newTemplateResponse(started.Template, server.service.Clock.Now()))
}

// writeRunQueued answers a request that queued a run's plan or apply: 202
// with the run, which is queued, not done, so the client follows it at its
// Location.
func writeRunQueued(response http.ResponseWriter, request *http.Request, run domain.TemplateRun, err error) {
	if err != nil {
		writeAppError(response, err)
		return
	}
	setLocation(response, request, "template-runs", string(run.ID))
	writeJSON(response, http.StatusAccepted, newTemplateRunResponse(run))
}

// stackTemplateConfigJSON prepares a request's config for the app. It decodes
// the config with UseNumber and encodes it again: decoding cleans what
// Postgres would refuse (invalid UTF-8 and lone surrogates become U+FFFD; a
// key written twice keeps its last value), and json.Number keeps each number
// as written, where float64 rounded any past 2^53 before tofu saw it (#694).
// A config the request left out, or sent as null, stays nil: an install reads
// that as {}, while an edit or a revision change decides for itself what a
// missing config means. One that isn't an object, or holds a number out of
// bounds, is a body the schema refuses.
func stackTemplateConfigJSON(response http.ResponseWriter, config json.RawMessage) (json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(config)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, true
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil || !configNumbersInBounds(object) {
		writeMalformedBody(response, schemaMismatch)
		return nil, false
	}
	// Encoding what was just decoded can't fail on anything the caller sent:
	// a failure is the server's.
	configJSON, err := json.Marshal(object)
	if err != nil {
		writeAppError(response, fmt.Errorf("encode stack template config: %w", err))
		return nil, false
	}
	return configJSON, true
}

// maxConfigNumberLength bounds a config number's text. Checking a value
// against its variable's type and comparing configs at the apply gate both
// cost time that grows with a number's digits, and tofu keeps only about 154
// of them; 1000 characters is far past any real value.
const maxConfigNumberLength = 1000

// configNumbersInBounds reports whether every number in a decoded config is
// at most maxConfigNumberLength characters and within float64's range, too
// large and too small alike. Past it the config was refused (too large) or
// stored as 0 (too small) when it decoded to float64. A number kept exactly
// past that range is a hazard: Postgres stores 1e-16383 compactly but writes
// it out as 16,385 characters, so a list of them runs every read of the stack
// out of memory, and its numeric overflows not far beyond.
func configNumbersInBounds(value any) bool {
	switch value := value.(type) {
	case map[string]any:
		for _, item := range value {
			if !configNumbersInBounds(item) {
				return false
			}
		}
	case []any:
		for _, item := range value {
			if !configNumbersInBounds(item) {
				return false
			}
		}
	case json.Number:
		if len(value) > maxConfigNumberLength {
			return false
		}
		// ParseFloat fails only past the largest float64; past the smallest
		// it rounds to 0, which is only right for a zero.
		number, err := strconv.ParseFloat(string(value), 64)
		return err == nil && (number != 0 || isZeroLiteral(value))
	}
	return true
}

// isZeroLiteral reports whether a JSON number is written as zero: no digit of
// its mantissa is anything but 0, whatever its sign and exponent.
func isZeroLiteral(number json.Number) bool {
	mantissa, _, _ := strings.Cut(strings.ToLower(string(number)), "e")
	return strings.Trim(mantissa, "-0.") == ""
}

type registerTemplateRequest struct {
	RepoOwner string `json:"repo_owner"`
	RepoName  string `json:"repo_name"`
	SourceRef string `json:"source_ref"`
	RootPath  string `json:"root_path"`
}

type createStackRequest struct {
	Name string            `json:"name"`
	Slug string            `json:"slug"`
	Tags map[string]string `json:"tags"`
}

// updateStackRequest changes the fields it has.
type updateStackRequest struct {
	Name *string            `json:"name"`
	Slug *string            `json:"slug"`
	Tags *map[string]string `json:"tags"`
}

type addTemplateToStackRequest struct {
	TemplateRevisionID string          `json:"template_revision_id"`
	Key                string          `json:"key"`
	Config             json.RawMessage `json:"config"`
}

type updateStackTemplateConfigRequest struct {
	Config json.RawMessage `json:"config"`
}

type changeStackTemplateRevisionRequest struct {
	TargetTemplateRevisionID string          `json:"target_template_revision_id"`
	Config                   json.RawMessage `json:"config"`
}

type startTemplateRunRequest struct {
	Operation string `json:"operation"`
	// AutoApprove applies straight away, with no approval: the apply phase
	// plans, then applies that plan. Only an apply run takes it, and it needs approve access on the stack as
	// well as operate access.
	AutoApprove bool `json:"auto_approve"`
}

type credentialRequest struct {
	// Name is the provider environment variable name; Value is accepted only on create.
	Name  string `json:"name"`
	Value string `json:"value"`
	// Sensitive is nil when the field is left out, which the app stores as
	// sensitive: a missing value must never mean "show it back".
	Sensitive *bool `json:"sensitive"`
}

type approveRunRequest struct{}

type startTemplateSyncRequest struct{}

type updateTemplateRequest struct {
	SourceRef string `json:"source_ref"`
}

// runReasonRequest is the optional body of a discard or an end: why, in the
// caller's words, recorded with the run.
type runReasonRequest struct {
	Reason string `json:"reason"`
}

type stackViewResponse struct {
	Stack     stackResponse           `json:"stack"`
	Templates []stackTemplateResponse `json:"templates"`
	// WorkloadIdentity is what the stack's own roles trust: every install's
	// runs, including templates not added yet. Omitted when the server has
	// no issuer, as on each template.
	WorkloadIdentity *workloadIdentityResponse `json:"workload_identity,omitempty"`
}

type stackResponse struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	// SlugIsDerived is true when the slug is the one the name gives, so a
	// screen can show the slug only when someone chose it.
	SlugIsDerived         bool                      `json:"slug_is_derived"`
	Status                string                    `json:"status"`
	Tags                  map[string]string         `json:"tags"`
	CreatedBy             string                    `json:"created_by"`
	CreatedAt             string                    `json:"created_at"`
	EffectiveCapabilities stackCapabilitiesResponse `json:"effective_capabilities"`
}

// stackListItemResponse is a stack as the stacks index lists it: the stack, how
// many of its templates are applied, and what last happened on it.
type stackListItemResponse struct {
	stackResponse
	AppliedTemplateCount int                   `json:"applied_template_count"`
	Activity             stackActivityResponse `json:"activity"`
}

type stackActivityResponse struct {
	Kind string `json:"kind"`
	At   string `json:"at"`
}

// attentionItemResponse is one installed template that needs a person.
type attentionItemResponse struct {
	// Kind is waiting_approval, destroy_failed or run_failed.
	Kind string `json:"kind"`
	// At is when the item began to need a person; omitted when unknown.
	At            string                         `json:"at,omitempty"`
	Stack         attentionStackResponse         `json:"stack"`
	StackTemplate attentionStackTemplateResponse `json:"stack_template"`
	// Run is the plan waiting for approval, the destroy that failed, or the
	// plan or apply that failed; null for a failed template with no destroy
	// run on record.
	Run *templateRunResponse `json:"run"`
}

type attentionStackResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type attentionStackTemplateResponse struct {
	ID  string `json:"id"`
	Key string `json:"key"`
	// WorkspaceName names the template when DisplayName is empty, as it does
	// on the stack's own pages.
	WorkspaceName string `json:"workspace_name"`
	DisplayName   string `json:"display_name"`
	// SharesName says another install in the stack goes by the same name, so
	// the label adds a tag from Key, as the stack's own pages do.
	SharesName bool `json:"shares_name"`
}

func newAttentionItemResponse(item app.AttentionItem) attentionItemResponse {
	response := attentionItemResponse{
		Kind: string(item.Kind),
		Stack: attentionStackResponse{
			ID:   string(item.Stack.ID),
			Name: item.Stack.Name,
			Slug: item.Stack.Slug,
		},
		StackTemplate: attentionStackTemplateResponse{
			ID:            string(item.StackTemplate.ID),
			Key:           item.StackTemplate.Key,
			WorkspaceName: item.StackTemplate.WorkspaceName,
			DisplayName:   item.StackTemplate.DisplayName,
			SharesName:    item.SharesName,
		},
	}
	if item.Run != nil {
		run := newTemplateRunResponse(*item.Run)
		response.Run = &run
	}
	if !item.At.IsZero() {
		response.At = item.At.Format(time.RFC3339Nano)
	}
	return response
}

type stackCapabilitiesResponse struct {
	CanView         bool `json:"can_view"`
	CanOperate      bool `json:"can_operate"`
	CanApprove      bool `json:"can_approve"`
	CanManageAccess bool `json:"can_manage_access"`
}

type stackTemplateResponse struct {
	ID                            string `json:"id"`
	StackID                       string `json:"stack_id"`
	Key                           string `json:"key"`
	TemplateID                    string `json:"template_id"`
	DesiredTemplateRevisionID     string `json:"desired_template_revision_id"`
	LastAppliedTemplateRevisionID string `json:"last_applied_template_revision_id"`
	// SourceRef is the desired revision's ref, resolved per request. It is a
	// label, not stack template state — an installed template does not own a ref.
	SourceRef string `json:"source_ref"`
	// RepoOwner, RepoName and RootPath are where the desired revision's
	// module lives, resolved per request like SourceRef.
	RepoOwner        string          `json:"repo_owner"`
	RepoName         string          `json:"repo_name"`
	RootPath         string          `json:"root_path"`
	WorkspaceName    string          `json:"workspace_name"`
	DisplayName      string          `json:"display_name"`
	Config           json.RawMessage `json:"config"`
	LastAppliedRunID string          `json:"last_applied_run_id"`
	LastAppliedAt    string          `json:"last_applied_at,omitempty"`
	PendingPlanRunID string          `json:"pending_plan_run_id"`
	PendingPlanAt    string          `json:"pending_plan_at,omitempty"`
	// PlanState and LiveState are the two derived comparisons. The snapshot
	// configs they are derived from are deliberately not returned: the client
	// re-deriving the comparison is the mistake this replaced.
	PlanState string `json:"plan_state"`
	LiveState string `json:"live_state"`
	// ActiveRun is the run that hasn't finished, null when there is none.
	ActiveRun *templateRunResponse `json:"active_run"`
	CreatedBy string               `json:"created_by"`
	Lifecycle string               `json:"lifecycle"`
	// WorkloadIdentity is omitted when the server has no issuer: no run of
	// this install can get a token, so there is nothing to trust.
	WorkloadIdentity *workloadIdentityResponse `json:"workload_identity,omitempty"`
}

// workloadIdentityResponse is what a cloud trust policy names to trust this
// install's runs: the issuer, and the subject each phase's token carries, so
// plan and apply can be given different roles.
type workloadIdentityResponse struct {
	Issuer       string `json:"issuer"`
	PlanSubject  string `json:"plan_subject"`
	ApplySubject string `json:"apply_subject"`
}

func newWorkloadIdentityResponse(identity *workloadidentity.Issuer, stackTemplate domain.StackTemplate) *workloadIdentityResponse {
	if identity == nil {
		return nil
	}
	return &workloadIdentityResponse{
		Issuer:       identity.URL(),
		PlanSubject:  workloadidentity.Subject(stackTemplate.StackID, stackTemplate.ID, domain.RunPhasePlan),
		ApplySubject: workloadidentity.Subject(stackTemplate.StackID, stackTemplate.ID, domain.RunPhaseApply),
	}
}

func newStackViewResponse(view app.StackView, identity *workloadidentity.Issuer) stackViewResponse {
	templates := make([]stackTemplateResponse, 0, len(view.Templates))
	for _, stackTemplate := range view.Templates {
		templates = append(templates, newStackTemplateResponse(stackTemplate, identity))
	}
	return stackViewResponse{
		Stack:            newStackResponse(view.Stack, view.Capabilities),
		Templates:        templates,
		WorkloadIdentity: newStackWorkloadIdentityResponse(identity, view.Stack.ID),
	}
}

// newStackWorkloadIdentityResponse is what a trust policy names to trust
// every install of stack: the subjects are patterns, as Connect AWS's stack
// roles match them with StringLike.
func newStackWorkloadIdentityResponse(identity *workloadidentity.Issuer, stack domain.StackID) *workloadIdentityResponse {
	if identity == nil {
		return nil
	}
	return &workloadIdentityResponse{
		Issuer:       identity.URL(),
		PlanSubject:  workloadidentity.SubjectPattern(stack, "", domain.RunPhasePlan),
		ApplySubject: workloadidentity.SubjectPattern(stack, "", domain.RunPhaseApply),
	}
}

func newStackResponse(stack domain.Stack, capabilities app.StackCapabilities) stackResponse {
	tags := stack.Tags
	if tags == nil {
		tags = map[string]string{}
	}

	// A stack a repository hands back without a status is ready, the only
	// status there is.
	status := string(stack.Status)
	if status == "" {
		status = string(domain.StackStatusReady)
	}

	return stackResponse{
		ID:                    string(stack.ID),
		TenantID:              string(stack.TenantID),
		Name:                  stack.Name,
		Slug:                  stack.Slug,
		SlugIsDerived:         app.SlugIsDerived(stack.Name, stack.Slug),
		Status:                status,
		Tags:                  tags,
		CreatedBy:             string(stack.CreatedBy),
		CreatedAt:             stack.CreatedAt.Format(time.RFC3339Nano),
		EffectiveCapabilities: stackCapabilitiesResponse(capabilities),
	}
}

// newStackTemplateResponse takes the view rather than the record because its
// labels (display_name, source_ref and the repository fields) are resolved per
// read from the desired revision and are not stack template state. identity
// is the server's issuer, nil when it has none.
func newStackTemplateResponse(view app.StackTemplateView, identity *workloadidentity.Issuer) stackTemplateResponse {
	stackTemplate := view.StackTemplate
	// The stored config goes out as stored, so its numbers keep every digit
	// (#694). A stored config is a validated object; anything else would be
	// a corrupt row, answered as no config, as it was when config decoded
	// into a map.
	config := stackTemplate.DesiredConfig()
	if trimmed := bytes.TrimSpace(config); len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		config = json.RawMessage(`{}`)
	}

	response := stackTemplateResponse{
		ID:                            string(stackTemplate.ID),
		StackID:                       string(stackTemplate.StackID),
		Key:                           stackTemplate.Key,
		TemplateID:                    string(stackTemplate.TemplateID),
		DesiredTemplateRevisionID:     string(stackTemplate.DesiredTemplateRevisionID),
		LastAppliedTemplateRevisionID: string(stackTemplate.LastAppliedTemplateRevisionID),
		SourceRef:                     view.SourceRef,
		RepoOwner:                     view.RepoOwner,
		RepoName:                      view.RepoName,
		RootPath:                      view.RootPath,
		WorkspaceName:                 stackTemplate.WorkspaceName,
		DisplayName:                   view.DisplayName,
		Config:                        config,
		LastAppliedRunID:              string(stackTemplate.LastAppliedRunID),
		PendingPlanRunID:              string(stackTemplate.PendingPlanRunID),
		PlanState:                     string(stackTemplate.PlanState()),
		LiveState:                     string(stackTemplate.LiveState()),
		CreatedBy:                     string(stackTemplate.CreatedBy),
		Lifecycle:                     string(stackTemplate.Lifecycle),
		WorkloadIdentity:              newWorkloadIdentityResponse(identity, stackTemplate),
	}
	if !stackTemplate.LastAppliedAt.IsZero() {
		response.LastAppliedAt = stackTemplate.LastAppliedAt.Format(time.RFC3339Nano)
	}
	if !stackTemplate.PendingPlanAt.IsZero() {
		response.PendingPlanAt = stackTemplate.PendingPlanAt.Format(time.RFC3339Nano)
	}
	if view.ActiveRun != nil {
		run := newTemplateRunResponse(*view.ActiveRun)
		response.ActiveRun = &run
	}
	return response
}

func (server *Server) handleListStackGrants(response http.ResponseWriter, request *http.Request) {
	result, err := server.service.ListStackGrants(request.Context(), app.ListStackGrantsCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		StackID:  domain.StackID(request.PathValue("stack_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newListResponse(result.Grants, ""))
}

func (server *Server) handleAssignStackRole(response http.ResponseWriter, request *http.Request) {
	var body assignRoleRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	result, err := server.service.AssignStackRole(request.Context(), app.AssignStackRoleCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		StackID:  domain.StackID(request.PathValue("stack_id")),
		UserSub:  request.PathValue("user_sub"),
		Role:     body.Role,
	})
	writeAssignedRole(response, result, err)
}

// writeAssignedRole answers an assign on a stack or the platform: 201 when
// the person held no role there before, 200 when an existing grant changed.
// No Location: the grant's URL is the one just requested.
func writeAssignedRole(response http.ResponseWriter, result app.AssignRoleResult, err error) {
	if err != nil {
		writeAppError(response, err)
		return
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	writeJSON(response, status, result.Grant)
}

// The person is named by the path alone, so the body has no user_sub to
// disagree with it, and one that sends it is refused as an unknown field. The
// stack and platform grant routes both take it.
type assignRoleRequest struct {
	Role string `json:"role"`
}

func (server *Server) handleRevokeStackRole(response http.ResponseWriter, request *http.Request) {
	err := server.service.RevokeStackRole(request.Context(), app.RevokeStackRoleCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		StackID:  domain.StackID(request.PathValue("stack_id")),
		UserSub:  request.PathValue("user_sub"),
	})
	writeNoContent(response, err)
}

func (server *Server) handleListPlatformGrants(response http.ResponseWriter, request *http.Request) {
	result, err := server.service.ListPlatformGrants(request.Context(), app.ListPlatformGrantsCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
	})
	if err != nil {
		writeAppError(response, err)
		return
	}

	writeJSON(response, http.StatusOK, newListResponse(result.Grants, ""))
}

func (server *Server) handleAssignPlatformRole(response http.ResponseWriter, request *http.Request) {
	var body assignRoleRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}

	result, err := server.service.AssignPlatformRole(request.Context(), app.AssignPlatformRoleCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		UserSub:  request.PathValue("user_sub"),
		Role:     body.Role,
	})
	writeAssignedRole(response, result, err)
}

func (server *Server) handleRevokePlatformRole(response http.ResponseWriter, request *http.Request) {
	err := server.service.RevokePlatformRole(request.Context(), app.RevokePlatformRoleCommand{
		TenantID: domain.TenantID(request.PathValue("tenant_id")),
		UserSub:  request.PathValue("user_sub"),
	})
	writeNoContent(response, err)
}

// writeNoContent ends a write that has nothing to return: 204, or err's
// problem.
func writeNoContent(response http.ResponseWriter, err error) {
	if err != nil {
		writeAppError(response, err)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}

func writeJSON(response http.ResponseWriter, status int, body any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	// The status is already sent, so a failed encode has no one left to tell.
	_ = json.NewEncoder(response).Encode(body) //nolint:errchkjson // see above
}

type queueItemResponse struct {
	Kind        string     `json:"kind"`
	State       string     `json:"state"`
	Summary     string     `json:"summary"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"last_error"`
	CreatedAt   time.Time  `json:"created_at"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
}

// handleListQueue returns the work items the caller queued. Scoping is by actor
// alone, so no new permission concept is introduced: a caller only ever sees
// their own items.
func (server *Server) handleListQueue(response http.ResponseWriter, request *http.Request) {
	principal, ok := authentication.PrincipalFromContext(request.Context())
	if !ok {
		writeAppError(response, app.ErrUnauthenticated)
		return
	}
	if server.queue == nil {
		writeProblem(response, problemDocument{
			Type: problemTypeURI("queue-unavailable"), Title: "The queue isn't configured",
			Status: http.StatusServiceUnavailable, Detail: "The API was started without a queue reader. An operator has to configure one.",
		})
		return
	}

	page, ok := readPageRequest(response, request)
	if !ok {
		return
	}
	if err := page.Validate(); err != nil {
		writeAppError(response, err)
		return
	}
	after, err := app.DecodeCursor[queue.Cursor](queueList, page.Cursor)
	if err != nil {
		writeAppError(response, err)
		return
	}

	statuses, err := server.queue.ListByActor(request.Context(), request.PathValue("tenant_id"), principal.Subject, after, page.Limit+1)
	if err != nil {
		writeAppError(response, fmt.Errorf("list queue: %w", err))
		return
	}
	listed := app.PageFrom(statuses, page.Limit, queueList, func(status queue.Status) queue.Cursor {
		return queue.Cursor{CreatedAt: status.CreatedAt, ID: status.ID}
	})
	items := mapItems(listed.Items, func(status queue.Status) queueItemResponse {
		return queueItemResponse{
			Kind:        string(status.Kind),
			State:       string(status.State),
			Summary:     cmp.Or(status.Summary, string(status.Kind)),
			Attempts:    status.Attempts,
			LastError:   status.LastError,
			CreatedAt:   status.CreatedAt,
			DeliveredAt: status.DeliveredAt,
		}
	})
	writeJSON(response, http.StatusOK, newListResponse(items, listed.NextCursor))
}

// queueList names the queue list's cursors.
const queueList = "queue"
