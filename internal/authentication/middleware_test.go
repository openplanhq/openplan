package authentication_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

// cookieValue is the browser's half of the session; the store only ever
// sees its hash, as the Postgres store does.
const cookieValue = "session-cookie-value"

// requestTime is when every request in these tests arrives. The stored
// session was created at signedIn (09:00), so its absolute bound is 17:00.
var requestTime = signedIn.Add(2 * time.Hour)

// sessionStore is an in-memory SessionStore keyed by id hash. Only the two
// methods the middleware calls do anything.
type sessionStore struct {
	authentication.SessionStore
	mu       sync.Mutex
	sessions map[string]authentication.Session
	lookup   error
	touch    error
	touched  []time.Time
}

func storeHolding(session authentication.Session) *sessionStore {
	session.IDHash = authentication.HashSessionID(cookieValue)
	return &sessionStore{sessions: map[string]authentication.Session{session.IDHash: session}}
}

func (s *sessionStore) SessionByHash(_ context.Context, idHash string) (authentication.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lookup != nil {
		return authentication.Session{}, s.lookup
	}
	session, ok := s.sessions[idHash]
	if !ok {
		return authentication.Session{}, authentication.ErrSessionNotFound
	}
	return session, nil
}

func (s *sessionStore) TouchSession(_ context.Context, idHash string, seenAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.touch != nil {
		return s.touch
	}
	session := s.sessions[idHash]
	session.LastSeenAt = seenAt
	s.sessions[idHash] = session
	s.touched = append(s.touched, seenAt)
	return nil
}

// signedInSession is Ada's session, last seen at the given time.
func signedInSession(lastSeen time.Time) authentication.Session {
	session := sessionSeenAt(lastSeen)
	session.Name = "Ada Lovelace"
	session.PreferredUsername = "ada"
	session.Email = "ada@example.com"
	return session
}

// serve runs one request through RequireAuthentication with /healthz public,
// returning the response and the principal the protected handler saw.
func serve(sessions authentication.SessionStore, request *http.Request) (*httptest.ResponseRecorder, authentication.Principal, bool) {
	var principal authentication.Principal
	var authenticated bool
	next := http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		principal, authenticated = authentication.PrincipalFromContext(request.Context())
		response.WriteHeader(http.StatusNoContent)
	})
	clock := func() time.Time { return requestTime }
	handler := authentication.RequireAuthentication(sessions, authentication.DefaultSessionIdleTTL, clock, "/healthz")(next)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder, principal, authenticated
}

func requestWithCookie(path, value string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.AddCookie(&http.Cookie{Name: authentication.SessionCookieName, Value: value})
	return request
}

func TestMiddlewareGivesTheHandlerThePrincipalOfALiveSession(t *testing.T) {
	sessions := storeHolding(signedInSession(requestTime.Add(-time.Minute)))

	recorder, principal, authenticated := serve(sessions, requestWithCookie("/v1/stacks", cookieValue))

	assert.Equal(t, http.StatusNoContent, recorder.Code)
	require.True(t, authenticated)
	assert.Equal(t, authentication.Principal{
		Subject:           "user-1",
		Name:              "Ada Lovelace",
		PreferredUsername: "ada",
		Email:             "ada@example.com",
		// Seen at 10:59 with a 1h idle bound: 11:59.
		ExpiresAt: requestTime.Add(-time.Minute + time.Hour),
	}, principal)
}

// @openspec backend/auth/sign-in-and-sessions#no-session
func TestMiddlewareRefusesARequestWithoutAUsableSession(t *testing.T) {
	// docs/authentication.md: a missing, unknown, expired or revoked cookie
	// all get the same 401, and the handler never runs.
	revoked := signedInSession(requestTime.Add(-time.Minute))
	revoked.RevokedAt = requestTime.Add(-time.Second)
	tests := []struct {
		name     string
		sessions authentication.SessionStore
		request  *http.Request
	}{
		{"no cookie", storeHolding(signedInSession(requestTime)), httptest.NewRequest(http.MethodGet, "/v1/stacks", nil)},
		{"an empty cookie", storeHolding(signedInSession(requestTime)), requestWithCookie("/v1/stacks", "")},
		{"a cookie naming no session", storeHolding(signedInSession(requestTime)), requestWithCookie("/v1/stacks", "tampered-value")},
		{"an idle-expired session", storeHolding(signedInSession(requestTime.Add(-time.Hour))), requestWithCookie("/v1/stacks", cookieValue)},
		{"a revoked session", storeHolding(revoked), requestWithCookie("/v1/stacks", cookieValue)},
		{"a server with no session store", nil, requestWithCookie("/v1/stacks", cookieValue)},
		{"a path under a prefix nobody listed", storeHolding(signedInSession(requestTime)), httptest.NewRequest(http.MethodGet, "/v2/anything", nil)},
		{"a public path with a trailing slash", storeHolding(signedInSession(requestTime)), httptest.NewRequest(http.MethodGet, "/healthz/", nil)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder, _, authenticated := serve(test.sessions, test.request)

			assert.Equal(t, http.StatusUnauthorized, recorder.Code)
			assert.False(t, authenticated)
		})
	}
}

// @openspec backend/auth/sign-in-and-sessions#in-use-all-day
func TestMiddlewareRefusesASessionPastItsAbsoluteBound(t *testing.T) {
	// Seen a minute ago, so the idle bound alone would let it through.
	session := signedInSession(requestTime.Add(-time.Minute))
	session.AbsoluteExpiresAt = requestTime

	recorder, _, authenticated := serve(storeHolding(session), requestWithCookie("/v1/stacks", cookieValue))

	assert.Equal(t, http.StatusUnauthorized, recorder.Code)
	assert.False(t, authenticated)
}

// @openspec backend/auth/sign-in-and-sessions#the-sessions-cant-be-read
func TestMiddlewareRefusesAsUnavailableWhenTheSessionLookupFails(t *testing.T) {
	// A database outage must fail closed, not wave the request through; and
	// not as a 401 either, which sends the browser to sign-in although the
	// session may be live.
	sessions := storeHolding(signedInSession(requestTime))
	sessions.lookup = errors.New("connection refused")

	recorder, _, authenticated := serve(sessions, requestWithCookie("/v1/stacks", cookieValue))

	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.False(t, authenticated)
}

func TestMiddlewareAnswersAFailedLookupWithTheProblemDocument(t *testing.T) {
	sessions := storeHolding(signedInSession(requestTime))
	sessions.lookup = errors.New("connection refused")

	recorder, _, _ := serve(sessions, requestWithCookie("/v1/stacks", cookieValue))

	assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))
	assert.JSONEq(t,
		`{"type":"about:blank","title":"Service Unavailable","status":503,"detail":"Your session couldn't be checked. Try again in a moment."}`,
		recorder.Body.String())
}

func TestMiddlewareDoesNotAcceptABearerTokenAsACredential(t *testing.T) {
	// The ID token travels in logout URLs and cannot be revoked, so the
	// Authorization header authenticates nothing.
	request := httptest.NewRequest(http.MethodGet, "/v1/stacks", nil)
	request.Header.Set("Authorization", "Bearer id-token-example")

	recorder, _, authenticated := serve(storeHolding(signedInSession(requestTime)), request)

	assert.Equal(t, http.StatusUnauthorized, recorder.Code)
	assert.False(t, authenticated)
}

// @openspec backend/auth/sign-in-and-sessions#no-session
func TestMiddlewareAnswersUnauthorizedWithTheProblemDocument(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/v1/stacks", nil)

	recorder, _, _ := serve(storeHolding(signedInSession(requestTime)), request)

	assert.Equal(t, "application/problem+json", recorder.Header().Get("Content-Type"))
	assert.JSONEq(t,
		`{"type":"about:blank","title":"Unauthorized","status":401,"detail":"Sign in to continue."}`,
		recorder.Body.String())
}

func TestMiddlewareLetsAPublicPathThroughWithoutAPrincipal(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)

	recorder, _, authenticated := serve(storeHolding(signedInSession(requestTime)), request)

	assert.Equal(t, http.StatusNoContent, recorder.Code)
	assert.False(t, authenticated)
}

// @openspec backend/auth/sign-in-and-sessions#requests-close-together
// @openspec backend/auth/sign-in-and-sessions#still-in-use
func TestMiddlewareSlidesTheIdleBoundOnceTheSessionIsFiveMinutesStale(t *testing.T) {
	// Seen exactly SessionTouchInterval ago: this request writes LastSeenAt
	// and reports the idle bound it just moved, 11:00 + 1h.
	sessions := storeHolding(signedInSession(requestTime.Add(-5 * time.Minute)))

	_, principal, _ := serve(sessions, requestWithCookie("/v1/stacks", cookieValue))

	assert.Equal(t, []time.Time{requestTime}, sessions.touched)
	assert.Equal(t, requestTime.Add(time.Hour), principal.ExpiresAt)
}

// @openspec backend/auth/sign-in-and-sessions#requests-close-together
func TestMiddlewareDoesNotWriteASessionSeenUnderFiveMinutesAgo(t *testing.T) {
	sessions := storeHolding(signedInSession(requestTime.Add(-5*time.Minute + time.Second)))

	serve(sessions, requestWithCookie("/v1/stacks", cookieValue))

	assert.Empty(t, sessions.touched)
}

func TestMiddlewareNeverSlidesASessionPastItsAbsoluteBound(t *testing.T) {
	// Touched at 11:00 with a 1h idle bound, but the absolute bound is 11:30.
	session := signedInSession(requestTime.Add(-10 * time.Minute))
	session.AbsoluteExpiresAt = requestTime.Add(30 * time.Minute)

	_, principal, _ := serve(storeHolding(session), requestWithCookie("/v1/stacks", cookieValue))

	assert.Equal(t, requestTime.Add(30*time.Minute), principal.ExpiresAt)
}

func TestMiddlewareServesTheRequestWhenTheTouchFails(t *testing.T) {
	// A failed touch only shortens the session, so it must not cost the
	// request; the bound reported is the one still stored (10:50 + 1h).
	sessions := storeHolding(signedInSession(requestTime.Add(-10 * time.Minute)))
	sessions.touch = errors.New("connection refused")

	recorder, principal, authenticated := serve(sessions, requestWithCookie("/v1/stacks", cookieValue))

	assert.Equal(t, http.StatusNoContent, recorder.Code)
	require.True(t, authenticated)
	assert.Equal(t, requestTime.Add(50*time.Minute), principal.ExpiresAt)
}

// Reauthenticate re-checks a request's session for a response that outlives
// the middleware's check of it, such as a live log stream.

// reauthenticate re-checks a request carrying the session cookie, at
// requestTime.
func reauthenticate(sessions authentication.SessionStore) error {
	return authentication.Reauthenticate(requestWithCookie("/v1/stacks", cookieValue), sessions, authentication.DefaultSessionIdleTTL, requestTime)
}

func TestReauthenticateAcceptsASessionThatIsStillLive(t *testing.T) {
	sessions := storeHolding(signedInSession(requestTime.Add(-time.Minute)))

	err := reauthenticate(sessions)

	assert.NoError(t, err)
}

func TestReauthenticateRefusesASessionThatHasEnded(t *testing.T) {
	revoked := signedInSession(requestTime.Add(-time.Minute))
	revoked.RevokedAt = requestTime.Add(-time.Second)
	tests := []struct {
		name     string
		sessions authentication.SessionStore
	}{
		{"revoked, as logout does", storeHolding(revoked)},
		{"past its idle bound", storeHolding(signedInSession(requestTime.Add(-time.Hour)))},
		{"gone from the store", &sessionStore{sessions: map[string]authentication.Session{}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := reauthenticate(test.sessions)

			assert.ErrorIs(t, err, authentication.ErrNoSession)
		})
	}
}

// A session it can't read is refused too, but as the store's failure, not
// as no session: the caller tells an outage from a refusal by it.
func TestReauthenticateRefusesASessionItCannotReadWithTheStoresError(t *testing.T) {
	failure := errors.New("connection refused")
	sessions := storeHolding(signedInSession(requestTime))
	sessions.lookup = failure

	err := reauthenticate(sessions)

	assert.ErrorIs(t, err, failure)
}

// An open stream is not someone using openplan, so it must not keep their
// session alive. Seen ten minutes ago, past the interval at which a request
// would write it.
func TestReauthenticateDoesNotSlideTheIdleBound(t *testing.T) {
	sessions := storeHolding(signedInSession(requestTime.Add(-10 * time.Minute)))

	_ = reauthenticate(sessions)

	assert.Empty(t, sessions.touched)
}

func TestPrincipalWithoutASubjectReadsAsAbsent(t *testing.T) {
	ctx := authentication.ContextWithPrincipal(context.Background(), authentication.Principal{Name: "Ada Lovelace"})

	_, ok := authentication.PrincipalFromContext(ctx)

	assert.False(t, ok)
}

func TestPrincipalDisplayNameFallsBackToTheSubject(t *testing.T) {
	// Every claim but sub is optional; the label must never be blank.
	principal := authentication.Principal{Subject: "user-1"}

	assert.Equal(t, "user-1", principal.DisplayName())
}
