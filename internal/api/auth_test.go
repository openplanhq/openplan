package api_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/encryption"
)

// The server as production wires it: sessions required, the sign-in routes
// registered. The IdP is faked at the seams openplan doesn't own (the
// authorization endpoint, the token exchange, token verification); the
// session store is an in-memory table with the Postgres store's semantics.

// sessions is the session table, keyed by the hash of the cookie's value.
type sessions struct {
	rows map[string]authentication.Session
	// failCreate, when set, fails every create, as a database outage would.
	failCreate error
	// failRevoke, when set, fails every revoke, as a database outage would.
	failRevoke error
	// failLookup, when set, fails every read, as a database outage would.
	failLookup error
}

func (s *sessions) CreateSession(_ context.Context, session authentication.Session) error {
	if s.failCreate != nil {
		return s.failCreate
	}
	s.rows[session.IDHash] = session
	return nil
}

func (s *sessions) SessionByHash(_ context.Context, idHash string) (authentication.Session, error) {
	if s.failLookup != nil {
		return authentication.Session{}, s.failLookup
	}
	session, ok := s.rows[idHash]
	if !ok {
		return authentication.Session{}, authentication.ErrSessionNotFound
	}
	return session, nil
}

func (s *sessions) TouchSession(_ context.Context, idHash string, seenAt time.Time) error {
	session := s.rows[idHash]
	session.LastSeenAt = seenAt
	s.rows[idHash] = session
	return nil
}

func (s *sessions) RevokeSession(_ context.Context, idHash string, at time.Time) error {
	return s.revokeWhere(at, func(session authentication.Session) bool { return session.IDHash == idHash })
}

func (s *sessions) RevokeSessionsByIDPSessionID(_ context.Context, sid string, at time.Time) (int, error) {
	return s.countRevoked(at, func(session authentication.Session) bool { return session.IDPSessionID == sid })
}

func (s *sessions) RevokeSessionsBySubject(_ context.Context, subject string, at time.Time) (int, error) {
	return s.countRevoked(at, func(session authentication.Session) bool { return session.Subject == subject })
}

func (s *sessions) RevokeSessionsBySubjectWithoutIDPSession(_ context.Context, subject string, at time.Time) (int, error) {
	return s.countRevoked(at, func(session authentication.Session) bool {
		return session.Subject == subject && session.IDPSessionID == ""
	})
}

func (s *sessions) DeleteSessionsExpiredBefore(context.Context, time.Time) (int, error) {
	return 0, apptest.ErrUnused
}

func (s *sessions) revokeWhere(at time.Time, match func(authentication.Session) bool) error {
	_, err := s.countRevoked(at, match)
	return err
}

// countRevoked marks every standing session that matches, as the store's
// UPDATE ... WHERE revoked_at IS NULL does, and reports how many.
func (s *sessions) countRevoked(at time.Time, match func(authentication.Session) bool) (int, error) {
	if s.failRevoke != nil {
		return 0, s.failRevoke
	}
	revoked := 0
	for hash, session := range s.rows {
		if session.RevokedAt.IsZero() && match(session) {
			session.RevokedAt = at
			s.rows[hash] = session
			revoked++
		}
	}
	return revoked, nil
}

// idp is the identity provider as the flow meets it. It hands out one fixed
// authorization code, and signs whoever is signing in with the nonce of the
// last login it was sent, unless nonce overrides it or omitNonce leaves the
// claim out.
type idp struct {
	subject   string
	sid       string
	lastNonce string
	nonce     string
	omitNonce bool
}

func (p *idp) AuthorizationURL(state, nonce, _ string) (string, error) {
	p.lastNonce = nonce
	return "https://idp.example/auth?state=" + url.QueryEscape(state), nil
}

func (p *idp) Exchange(_ context.Context, code, _ string) (string, error) {
	if code != "code-1" {
		return "", errors.New("idp: invalid_grant")
	}
	return "id-token-1", nil
}

func (p *idp) EndSessionURL(idTokenHint, postLogoutRedirectURI string) string {
	return "https://idp.example/logout?id_token_hint=" + idTokenHint + "&post_logout_redirect_uri=" + url.QueryEscape(postLogoutRedirectURI)
}

func (p *idp) Verify(_ context.Context, raw string) (authentication.VerifiedToken, error) {
	if raw != "id-token-1" {
		return authentication.VerifiedToken{}, errors.New("idp: bad signature")
	}
	nonce := p.lastNonce
	if p.nonce != "" {
		nonce = p.nonce
	}
	if p.omitNonce {
		nonce = ""
	}
	return authentication.VerifiedToken{Subject: p.subject, Name: "Uma", Email: "uma@example.com", Nonce: nonce, SessionID: p.sid}, nil
}

// logoutTokens verifies the logout tokens it was given and refuses any other.
type logoutTokens map[string]authentication.LogoutToken

func (tokens logoutTokens) VerifyLogoutToken(_ context.Context, raw string) (authentication.LogoutToken, error) {
	token, ok := tokens[raw]
	if !ok {
		return authentication.LogoutToken{}, errors.New("logout token: bad signature")
	}
	return token, nil
}

type authHarness struct {
	t        *testing.T
	world    *apptest.World
	idp      *idp
	sealer   *encryption.Cipher
	sessions *sessions
	server   *api.Server
}

func newAuthHarness(t *testing.T, verifier api.LogoutTokenVerifier, options ...api.ServerOption) *authHarness {
	t.Helper()
	return newAuthHarnessLasting(t, verifier, 8*time.Hour, time.Hour, options...)
}

// newAuthHarnessLasting is newAuthHarness with session lengths of its own.
func newAuthHarnessLasting(t *testing.T, verifier api.LogoutTokenVerifier, absolute, idle time.Duration, options ...api.ServerOption) *authHarness {
	t.Helper()
	world := apptest.NewWorld(t)
	sealer, err := encryption.NewCipher(strings.Repeat("k", 32))
	require.NoError(t, err)
	provider := &idp{subject: "uma", sid: "sid-1"}
	store := &sessions{rows: map[string]authentication.Session{}}
	server := api.NewAuthenticatedServer(world.Service, apptest.Tenant, append(options, fixedRequestID, api.WithVersion(runningVersion), withDependencies(minute, up, up, up), api.WithAuth(api.AuthConfig{
		Flow:                provider,
		Verifier:            provider,
		Sealer:              sealer,
		PublicURL:           "https://openplan.example",
		Sessions:            store,
		SessionAbsoluteTTL:  absolute,
		SessionIdleTTL:      idle,
		LogoutTokenVerifier: verifier,
	}))...)
	return &authHarness{t: t, world: world, idp: provider, sealer: sealer, sessions: store, server: server}
}

// givenSession stores a standing session that the cookie value cookie names,
// last seen now.
func (h *authHarness) givenSession(cookie, subject, sid string) {
	h.sessions.rows[authentication.HashSessionID(cookie)] = authentication.Session{
		IDHash: authentication.HashSessionID(cookie), Subject: subject, Name: "Uma", Email: "uma@example.com",
		IDPSessionID: sid, IDToken: "id-token-of-" + cookie,
		CreatedAt: apptest.Now, LastSeenAt: apptest.Now, AbsoluteExpiresAt: apptest.Now.Add(8 * time.Hour),
	}
}

// send serves request with the given cookies.
func (h *authHarness) send(request *http.Request, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	return serve(h.t, h.server, anonymous, request)
}

// sessionCookie is the session cookie with value.
func sessionCookie(value string) *http.Cookie {
	return &http.Cookie{Name: authentication.SessionCookieName, Value: value}
}

// meWithSession is GET /v1/me carrying the session cookie value cookie.
func (h *authHarness) meWithSession(cookie string) *httptest.ResponseRecorder {
	return h.send(newRequest(http.MethodGet, "/v1/me", ""), sessionCookie(cookie))
}

// @openspec ui/every-page#someone-with-no-role
func TestSession_LiveCookieReachesTheRouteAsItsSubject(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")

	response := h.meWithSession("cookie-1")

	// session_expires_at is the earlier bound: idle (now + 1h) beats
	// absolute (now + 8h); now is 2026-11-29T12:00:00Z.
	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"sub":"uma","display_name":"Uma","email":"uma@example.com",`+
		`"global_capabilities":{"can_create_stack":false,"can_manage_templates":false,"can_read_templates":false,"can_manage_platform_access":false},`+
		`"tenant_id":"tenant-1","session_expires_at":"2026-11-29T13:00:00Z"}`, response.Body.String())
}

func TestSession_UnknownCookieIs401(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")

	response := h.meWithSession("cookie-forged")

	assert.JSONEq(t, unauthorizedBody, response.Body.String())
}

// Back-channel logout: Dex posts a logout token, and openplan ends the
// sessions it names. Its failures are plain text for Dex, not problems.

const backchannelLogout = "/v1/auth/backchannel-logout"

func postLogoutToken(form string) *http.Request {
	request := newRequest(http.MethodPost, backchannelLogout, form)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

// umasTokens holds the logout tokens Dex might send about uma.
var umasTokens = logoutTokens{
	"token-sid-1":     {Subject: "uma", SessionID: "sid-1"},
	"token-sid-9":     {Subject: "uma", SessionID: "sid-9"},
	"token-no-sid":    {Subject: "uma"},
	"token-other-sub": {Subject: "otto", SessionID: "sid-5"},
}

func TestBackchannelLogout_WithoutAVerifierIs503(t *testing.T) {
	h := newAuthHarness(t, nil)

	response := h.send(postLogoutToken("logout_token=token-sid-1"))

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
}

func TestBackchannelLogout_MissingTokenIs400(t *testing.T) {
	h := newAuthHarness(t, umasTokens)

	response := h.send(postLogoutToken("other=1"))

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Equal(t, "invalid request\n", response.Body.String())
}

func TestBackchannelLogout_TokenThatFailsVerificationIs400(t *testing.T) {
	h := newAuthHarness(t, umasTokens)

	response := h.send(postLogoutToken("logout_token=forged"))

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Equal(t, "invalid request\n", response.Body.String())
}

// @openspec backend/auth/sign-in-and-sessions#a-message-that-isnt-the-providers
func TestBackchannelLogout_TokenThatFailsVerificationEndsNoSession(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	h.givenSession("cookie-1", "uma", "sid-1")

	h.send(postLogoutToken("logout_token=forged"))

	assert.Equal(t, http.StatusOK, h.meWithSession("cookie-1").Code)
}

// The route is open to anyone, so the body is capped at 64 KiB before the
// form is parsed: a valid token followed by 64 KiB of padding is refused.
func TestBackchannelLogout_BodyOver64KiBIsRefusedAndEndsNoSession(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	h.givenSession("cookie-1", "uma", "sid-1")

	response := h.send(postLogoutToken("logout_token=token-sid-1&pad=" + strings.Repeat("a", 64*1024)))

	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Equal(t, http.StatusOK, h.meWithSession("cookie-1").Code)
}

// A sid names one browser: the user's other browser stays signed in.
// @openspec backend/auth/sign-in-and-sessions#one-browsers-session
func TestBackchannelLogout_SidEndsOnlyThatBrowsersSession(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	h.givenSession("laptop", "uma", "sid-1")
	h.givenSession("phone", "uma", "sid-2")

	response := h.send(postLogoutToken("logout_token=token-sid-1"))

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, http.StatusUnauthorized, h.meWithSession("laptop").Code)
	assert.Equal(t, http.StatusOK, h.meWithSession("phone").Code)
}

// The fallback to the subject's sessions without a sid is for a sid that
// matched nothing; one that matched has said which browser it meant.
func TestBackchannelLogout_MatchedSidLeavesTheSubjectsSessionsWithoutASid(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	h.givenSession("laptop", "uma", "sid-1")
	h.givenSession("desktop", "uma", "")

	h.send(postLogoutToken("logout_token=token-sid-1"))

	assert.Equal(t, http.StatusOK, h.meWithSession("desktop").Code)
}

// A sid that matches nothing falls back to the subject's sessions that carry
// no sid, which a sid can never reach, and leaves the ones that do alone.
// @openspec backend/auth/sign-in-and-sessions#a-provider-session-openplan-doesnt-know
func TestBackchannelLogout_UnmatchedSidEndsOnlyTheSubjectsSessionsWithoutASid(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	h.givenSession("no-sid", "uma", "")
	h.givenSession("phone", "uma", "sid-2")

	h.send(postLogoutToken("logout_token=token-sid-9"))

	assert.Equal(t, http.StatusUnauthorized, h.meWithSession("no-sid").Code)
	assert.Equal(t, http.StatusOK, h.meWithSession("phone").Code)
}

// @openspec backend/auth/sign-in-and-sessions#all-of-a-persons-sessions
func TestBackchannelLogout_NoSidEndsEverySessionOfTheSubjectOnly(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	h.givenSession("laptop", "uma", "sid-1")
	h.givenSession("phone", "uma", "")
	h.givenSession("ottos", "otto", "sid-5")

	h.send(postLogoutToken("logout_token=token-no-sid"))

	assert.Equal(t, http.StatusUnauthorized, h.meWithSession("laptop").Code)
	assert.Equal(t, http.StatusUnauthorized, h.meWithSession("phone").Code)
	assert.Equal(t, http.StatusOK, h.meWithSession("ottos").Code)
}

// Whether openplan holds a session for a sid is not for an unauthenticated
// caller to learn, so a token that matches nothing answers the same 200.
func TestBackchannelLogout_TokenMatchingNoSessionIsStill200(t *testing.T) {
	h := newAuthHarness(t, umasTokens)

	response := h.send(postLogoutToken("logout_token=token-other-sub"))

	assert.Equal(t, http.StatusOK, response.Code)
}

func TestBackchannelLogout_RevokeThatFailsIs500(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	h.sessions.failRevoke = errors.New("pq: connection refused")

	response := h.send(postLogoutToken("logout_token=token-sid-1"))

	assert.Equal(t, http.StatusInternalServerError, response.Code)
	assert.Equal(t, "revocation failed\n", response.Body.String())
}

// Sign-in: /v1/auth/login hands the browser a sealed transaction cookie and
// sends it to the IdP; /v1/auth/callback checks the answer against it.

// signInFailedPage is the one page every failed sign-in renders, so no check
// can be told from another.
const signInFailedPage = `<!doctype html><meta charset="utf-8"><title>Sign-in failed</title>` +
	`<p>Sign-in could not be completed. <a href="/v1/auth/login">Try again</a>.</p>`

// login starts a sign-in that will come back to returnTo, and returns the
// transaction cookie and the state the IdP was sent.
func (h *authHarness) login(t *testing.T, returnTo string) (*http.Cookie, string) {
	t.Helper()
	response := h.send(newRequest(http.MethodGet, "/v1/auth/login?return_to="+url.QueryEscape(returnTo), ""))
	require.Equal(t, http.StatusFound, response.Code)
	location, err := url.Parse(response.Header().Get("Location"))
	require.NoError(t, err)
	cookies := response.Result().Cookies()
	require.Len(t, cookies, 1)
	return cookies[0], location.Query().Get("state")
}

// callback is the IdP sending the browser back with query, carrying the
// login's transaction cookie unless it was lost.
func (h *authHarness) callback(query string, transaction ...*http.Cookie) *httptest.ResponseRecorder {
	return h.send(newRequest(http.MethodGet, "/v1/auth/callback?"+query, ""), transaction...)
}

// sessionCookieFrom is the session cookie a response set, if any.
func sessionCookieFrom(response *httptest.ResponseRecorder) string {
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == authentication.SessionCookieName {
			return cookie.Value
		}
	}
	return ""
}

// @openspec ui/sign-in#choosing-sign-in
// @openspec ui/sign-in#a-page-opened-without-a-session
// @openspec ui/sign-in#a-session-that-ended
func TestCallback_RedirectsToTheLoginsReturnTo(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, state := h.login(t, "/stacks/stack-1")

	response := h.callback("code=code-1&state="+url.QueryEscape(state), transaction)

	assert.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/stacks/stack-1", response.Header().Get("Location"))
}

// return_to is the one untrusted input of the flow, and both ends reduce
// another origin to "/": login before sealing it, and the callback before
// redirecting, so neither alone is the only guard.
func TestLogin_SealsReturnToAnotherOriginAsTheRoot(t *testing.T) {
	h := newAuthHarness(t, nil)

	transaction, _ := h.login(t, "//evil.example/phish")

	sealed, err := authentication.OpenTransaction(h.sealer, transaction.Value)
	require.NoError(t, err)
	assert.Equal(t, "/", sealed.ReturnTo)
}

// @openspec ui/sign-in#a-way-back-that-isnt-a-page
func TestCallback_SealedReturnToAnotherOriginLandsOnTheRoot(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.idp.nonce = "nonce-1"

	response := h.callback("code=code-1&state=state-1", sealedTransaction(t, h.sealer, time.Now().Unix(), "//evil.example/phish"))

	assert.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, "/", response.Header().Get("Location"))
}

// @openspec backend/auth/sign-in-and-sessions#someone-new
func TestCallback_SessionCookieItSetsAuthenticatesTheSignedInUser(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, state := h.login(t, "/")
	signedIn := sessionCookieFrom(h.callback("code=code-1&state="+url.QueryEscape(state), transaction))

	response := h.meWithSession(signedIn)

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"sub":"uma","display_name":"Uma","email":"uma@example.com",`+
		`"global_capabilities":{"can_create_stack":false,"can_manage_templates":false,"can_read_templates":false,"can_manage_platform_access":false},`+
		`"tenant_id":"tenant-1","session_expires_at":"2026-11-29T13:00:00Z"}`, response.Body.String())
}

// @openspec backend/auth/sign-in-and-sessions#in-use-all-day
// @openspec backend/auth/sign-in-and-sessions#other-lengths
func TestCallback_SessionEndsAtTheLengthsTheServerIsGiven(t *testing.T) {
	// Signed in at 12:00, so the shorter length says when it ends.
	for name, tc := range map[string]struct {
		absolute, idle time.Duration
		ends           string
	}{
		"idle":     {3 * time.Hour, 2 * time.Hour, "2026-11-29T14:00:00Z"},
		"absolute": {90 * time.Minute, 2 * time.Hour, "2026-11-29T13:30:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAuthHarnessLasting(t, nil, tc.absolute, tc.idle)
			transaction, state := h.login(t, "/")
			cookie := sessionCookieFrom(h.callback("code=code-1&state="+url.QueryEscape(state), transaction))

			response := h.meWithSession(cookie)

			assert.Contains(t, response.Body.String(), `"session_expires_at":"`+tc.ends+`"`)
		})
	}
}

// @openspec backend/auth/sign-in-and-sessions#a-provider-token-sent-with-a-request
func TestSession_TheProvidersTokenIsNoWayIn(t *testing.T) {
	h := newAuthHarness(t, nil)
	request := newRequest(http.MethodGet, "/v1/me", "")
	// The one token this harness's provider vouches for.
	request.Header.Set("Authorization", "Bearer id-token-1")

	response := h.send(request)

	assert.JSONEq(t, unauthorizedBody, response.Body.String())
}

// A session implies a projected user, which role grants and search rely on.
func TestCallback_ProjectsTheSignedInUser(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, state := h.login(t, "/")

	h.callback("code=code-1&state="+url.QueryEscape(state), transaction)

	assert.Equal(t, "Uma", h.world.Store.Users["uma"].DisplayName)
}

// @openspec ui/sign-in#a-sign-in-the-identity-provider-doesnt-complete
func TestCallback_StateThatIsNotTheLoginsIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, _ := h.login(t, "/")

	response := h.callback("code=code-1&state=attackers-state", transaction)

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Equal(t, signInFailedPage, response.Body.String())
	assert.Empty(t, sessionCookieFrom(response))
}

// The state check is the only defence against login CSRF: an attacker's
// callback, carrying their own code and state, must not sign the victim's
// browser in. It fails silently if it regresses, since logins keep working.
// @openspec backend/auth/sign-in-and-sessions#a-sign-in-the-provider-didnt-confirm
func TestCallback_StateThatIsNotTheLoginsCreatesNoSession(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, _ := h.login(t, "/")

	h.callback("code=code-1&state=attackers-state", transaction)

	assert.Empty(t, h.sessions.rows)
}

func TestCallback_WithoutAStateIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, _ := h.login(t, "/")

	response := h.callback("code=code-1", transaction)

	assert.Equal(t, signInFailedPage, response.Body.String())
	assert.Empty(t, h.sessions.rows)
}

// sealedTransaction is a transaction cookie for state-1 and nonce-1 coming
// back to returnTo, sealed with sealer and stamped issuedAt (Unix seconds),
// as no login of this server would seal it. OpenTransaction ages it by the
// real clock, which it reads itself.
func sealedTransaction(t *testing.T, sealer *encryption.Cipher, issuedAt int64, returnTo string) *http.Cookie {
	t.Helper()
	sealed, err := sealer.Encrypt(fmt.Sprintf(`{"state":"state-1","nonce":"nonce-1","code_verifier":"verifier-1","return_to":%q,"issued_at":%d}`, returnTo, issuedAt))
	require.NoError(t, err)
	return &http.Cookie{Name: authentication.TransactionCookieName, Value: sealed}
}

// A login is resumable for 600 seconds; one stamped at the Unix epoch is
// long past that. Its state and nonce match, so expiry alone refuses it.
// @openspec ui/sign-in#a-sign-in-the-identity-provider-doesnt-complete
func TestCallback_ExpiredTransactionIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.idp.nonce = "nonce-1"

	response := h.callback("code=code-1&state=state-1", sealedTransaction(t, h.sealer, 1, "/"))

	assert.Equal(t, signInFailedPage, response.Body.String())
	assert.Empty(t, h.sessions.rows)
}

func TestCallback_TransactionSealedWithAnotherKeyIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.idp.nonce = "nonce-1"
	otherKey, err := encryption.NewCipher(strings.Repeat("x", 32))
	require.NoError(t, err)

	response := h.callback("code=code-1&state=state-1", sealedTransaction(t, otherKey, time.Now().Unix(), "/"))

	assert.Equal(t, signInFailedPage, response.Body.String())
	assert.Empty(t, h.sessions.rows)
}

// A token without a nonce claim could be one replayed from another login.
func TestCallback_TokenWithoutANonceIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, state := h.login(t, "/")
	h.idp.omitNonce = true

	response := h.callback("code=code-1&state="+url.QueryEscape(state), transaction)

	assert.Equal(t, signInFailedPage, response.Body.String())
	assert.Empty(t, h.sessions.rows)
}

// @openspec backend/auth/sign-in-and-sessions#a-sign-in-the-provider-didnt-confirm
func TestCallback_TokenWithAnotherNonceIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, state := h.login(t, "/")
	h.idp.nonce = "replayed-nonce"

	response := h.callback("code=code-1&state="+url.QueryEscape(state), transaction)

	assert.Equal(t, signInFailedPage, response.Body.String())
	assert.Empty(t, h.sessions.rows)
}

// @openspec ui/sign-in#a-sign-in-the-identity-provider-doesnt-complete
func TestCallback_WithoutTheTransactionCookieIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	_, state := h.login(t, "/")

	response := h.callback("code=code-1&state=" + url.QueryEscape(state))

	assert.Equal(t, signInFailedPage, response.Body.String())
}

// @openspec ui/sign-in#a-sign-in-the-identity-provider-doesnt-complete
func TestCallback_IdPErrorIsTheSignInFailedPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	transaction, _ := h.login(t, "/")

	response := h.callback("error=access_denied&error_description=denied", transaction)

	assert.Equal(t, signInFailedPage, response.Body.String())
}

// Signing in again, as another account or the same one, replaces the browser's
// session cookie. The session the old cookie names ends with it, or a copy of
// that cookie would go on working after the person signs out.

// signInAgain signs uma in from a browser that already holds the session
// cookie value held.
func (h *authHarness) signInAgain(t *testing.T, held string) *httptest.ResponseRecorder {
	t.Helper()
	transaction, state := h.login(t, "/")
	return h.callback("code=code-1&state="+url.QueryEscape(state), transaction, sessionCookie(held))
}

// @openspec backend/auth/sign-in-and-sessions#signing-in-again
func TestCallback_EndsTheSessionTheBrowserAlreadyHeld(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("ottos-cookie", "otto", "sid-5")

	h.signInAgain(t, "ottos-cookie")

	assert.Equal(t, http.StatusUnauthorized, h.meWithSession("ottos-cookie").Code)
}

// @openspec backend/auth/sign-in-and-sessions#other-browsers
func TestCallback_LeavesSessionsInOtherBrowsers(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("laptop", "uma", "sid-1")
	h.givenSession("phone", "uma", "sid-2")
	h.givenSession("ottos", "otto", "sid-5")

	h.signInAgain(t, "laptop")

	assert.Equal(t, http.StatusOK, h.meWithSession("phone").Code)
	assert.Equal(t, http.StatusOK, h.meWithSession("ottos").Code)
}

func TestCallback_CookieOfAnUnknownSessionDoesNotStopTheSignIn(t *testing.T) {
	h := newAuthHarness(t, nil)

	response := h.signInAgain(t, "cookie-forgotten")

	// The cookie alone doesn't show it: the failure page would carry one too.
	assert.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, http.StatusOK, h.meWithSession(sessionCookieFrom(response)).Code)
}

// Anyone can send a browser to the callback, so one that fails must not sign
// the person out of the session they have.
// @openspec backend/auth/sign-in-and-sessions#a-sign-in-that-fails
func TestCallback_FailedSignInLeavesTheSessionTheBrowserHeld(t *testing.T) {
	now := time.Now().Unix()
	for name, failed := range map[string]struct {
		query    string
		issuedAt int64
	}{
		"error from the IdP":             {"error=access_denied&state=state-1", now},
		"state that is not the login's":  {"code=code-1&state=attackers-state", now},
		"expired transaction":            {"code=code-1&state=state-1", 1},
		"code the IdP refuses to redeem": {"code=code-9&state=state-1", now},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAuthHarness(t, nil)
			h.idp.nonce = "nonce-1"
			h.givenSession("cookie-1", "uma", "sid-1")

			response := h.callback(failed.query, sealedTransaction(t, h.sealer, failed.issuedAt, "/"), sessionCookie("cookie-1"))

			assert.Equal(t, http.StatusUnauthorized, response.Code)
			assert.Equal(t, http.StatusOK, h.meWithSession("cookie-1").Code)
		})
	}
}

func TestCallback_SignInThatCannotBeStoredLeavesTheSessionTheBrowserHeld(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")
	h.sessions.failCreate = errors.New("connection refused")

	response := h.signInAgain(t, "cookie-1")

	assert.Equal(t, signInFailedPage, response.Body.String())
	assert.Equal(t, http.StatusOK, h.meWithSession("cookie-1").Code)
}

// The new session is stored by then. Failing the sign-in would leave the
// person with a session they never got the cookie for.
// @openspec backend/auth/sign-in-and-sessions#the-earlier-session-cant-be-ended
func TestCallback_HeldSessionThatCannotBeEndedDoesNotStopTheSignIn(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")
	h.sessions.failRevoke = errors.New("connection refused")

	response := h.signInAgain(t, "cookie-1")

	assert.Equal(t, http.StatusFound, response.Code)
	assert.Equal(t, http.StatusOK, h.meWithSession(sessionCookieFrom(response)).Code)
}

func TestCallback_HeldSessionThatCannotBeEndedIsLogged(t *testing.T) {
	logs := captureLogs(t)
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")
	h.sessions.failRevoke = errors.New("connection refused")

	h.signInAgain(t, "cookie-1")

	assert.Subset(t, logLine(t, logs, "auth callback: failed to revoke the previous session"), map[string]any{"level": "ERROR", "error": "connection refused"})
}

// @openspec backend/auth/sign-in-and-sessions#a-copied-cookie
// @openspec ui/every-page#logging-out
func TestLogout_EndsTheSession(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")

	h.send(newRequest(http.MethodPost, "/v1/auth/logout", ""), sessionCookie("cookie-1"))

	assert.Equal(t, http.StatusUnauthorized, h.meWithSession("cookie-1").Code)
}

// The IdP's own session ends too, or signing in again silently returns the
// same user; the ID token is the hint that skips the IdP's confirmation.
func TestLogout_SendsTheBrowserToEndTheIdPSession(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("cookie-1", "uma", "sid-1")

	response := h.send(newRequest(http.MethodPost, "/v1/auth/logout", ""), sessionCookie("cookie-1"))

	assert.Equal(t, http.StatusSeeOther, response.Code)
	assert.Equal(t, "https://idp.example/logout?id_token_hint=id-token-of-cookie-1&post_logout_redirect_uri=https%3A%2F%2Fopenplan.example%2F",
		response.Header().Get("Location"))
}
