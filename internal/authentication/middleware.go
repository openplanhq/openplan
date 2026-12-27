package authentication

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// RequireAuthentication protects every request except paths named in
// publicPaths, which match exactly. Anything else needs a session wherever it
// lives, so a route added under a new prefix (/v2, /admin) is protected
// without anyone remembering to list it.
//
// The session cookie is the only credential. It names an app-owned session row
// whose lifetime openplan chose, and identity comes off that row rather than off
// a token presented per request — the ID token behind it was verified once, at
// the callback, and its claims copied onto the row there.
//
// An Authorization header is deliberately not a credential here. Accepting an
// IdP token as a bearer credential made the ID token a key to every /v1 route,
// which mattered because RP-initiated logout necessarily puts that token in a
// URL, where it reaches browser history and every access log in between. A
// signed token is also not revocable: logout, back-channel logout, and an admin
// disabling an account all mark a session row, and none of them can reach a
// copy of a JWT somebody already holds. A caller that needs non-browser access
// wants a credential openplan issues and can revoke, not this.
func RequireAuthentication(
	sessions SessionStore,
	idleTTL time.Duration,
	clock func() time.Time,
	publicPaths ...string,
) func(http.Handler) http.Handler {
	public := make(map[string]struct{}, len(publicPaths))
	for _, path := range publicPaths {
		public[path] = struct{}{}
	}
	if clock == nil {
		clock = utcNow
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if _, ok := public[request.URL.Path]; ok {
				next.ServeHTTP(response, request)
				return
			}

			principal, err := authenticate(request, sessions, idleTTL, clock)
			switch {
			case errors.Is(err, ErrNoSession):
				writeProblem(response, http.StatusUnauthorized, "Sign in to continue.")
			case err != nil:
				// The session may well be live: answering 401 would send every
				// open tab to sign-in, losing unsaved input, over a database
				// blip. A 503 fails closed all the same and the page can retry.
				slog.ErrorContext(request.Context(), "authentication middleware: session lookup failed", "error", err)
				writeProblem(response, http.StatusServiceUnavailable, "Your session couldn't be checked. Try again in a moment.")
			default:
				next.ServeHTTP(response, request.WithContext(ContextWithPrincipal(request.Context(), principal)))
			}
		})
	}
}

// ErrNoSession is a request with no session that can authenticate it: no
// cookie, or one naming a session that is unknown, ended or revoked. It is a
// refusal, where any other error is the session failing to be read.
var ErrNoSession = errors.New("no live session")

// authenticate returns the principal of the request's session, ErrNoSession
// when it has none, or the store's error when the session couldn't be read.
func authenticate(
	request *http.Request,
	sessions SessionStore,
	idleTTL time.Duration,
	clock func() time.Time,
) (Principal, error) {
	now := clock()
	idHash, session, err := liveSession(request, sessions, idleTTL, now)
	if err != nil {
		return Principal{}, err
	}
	// Slide the idle bound, but only once per interval: writing on every
	// request would put a database write in front of every read.
	if now.Sub(session.LastSeenAt) >= SessionTouchInterval {
		if err := sessions.TouchSession(request.Context(), idHash, now); err != nil {
			// A failed touch shortens this session, it does not break it, so
			// the request proceeds.
			slog.WarnContext(request.Context(), "authentication middleware: failed to touch session", "error", err)
		} else {
			// Report the bound this request just wrote, not the one it read.
			// /v1/me is how the browser learns when to re-authenticate, and a
			// pre-touch answer names a moment this very request has already
			// moved: an idle session would keep being told it ends at the
			// instant the client is asking about, and the client would give
			// up and re-authenticate a session that is not ending.
			session.LastSeenAt = now
		}
	}

	return Principal{
		Subject:           session.Subject,
		Name:              session.Name,
		PreferredUsername: session.PreferredUsername,
		Email:             session.Email,
		ExpiresAt:         session.ExpiresAt(idleTTL),
	}, nil
}

// Reauthenticate re-checks the session that authenticated request, for a
// response that outlives the middleware's check of it, such as a live log
// stream. It returns ErrNoSession once the session can no longer
// authenticate a request (logged out, revoked, past its idle or absolute
// bound), and the store's error when it can't be read. Unlike the middleware it never slides the idle bound: a response
// left open is not someone using openplan, and must not keep their session
// alive.
func Reauthenticate(request *http.Request, sessions SessionStore, idleTTL time.Duration, now time.Time) error {
	_, _, err := liveSession(request, sessions, idleTTL, now)
	return err
}

// liveSession reads the session the request's cookie names, with the hash it
// is stored under: ErrNoSession when there is none or it has ended, or the
// store's error when it couldn't be read.
func liveSession(request *http.Request, sessions SessionStore, idleTTL time.Duration, now time.Time) (string, Session, error) {
	// A server built without WithAuth has no session store. Cookies cannot
	// authenticate against nothing, and a nil interface would panic rather
	// than 401, so treat it as no credential.
	cookie, err := request.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" || sessions == nil {
		return "", Session{}, ErrNoSession
	}
	idHash := HashSessionID(cookie.Value)
	session, err := sessions.SessionByHash(request.Context(), idHash)
	if errors.Is(err, ErrSessionNotFound) {
		return "", Session{}, ErrNoSession
	}
	if err != nil {
		return "", Session{}, err
	}
	if !session.IsLive(now, idleTTL) {
		return "", Session{}, ErrNoSession
	}
	return idHash, session, nil
}

// writeProblem answers with an about:blank RFC 9457 problem document, the
// shape internal/api's writeProblem renders. It is spelled out here because
// internal/api imports this package, not the other way round; a test there
// keeps the 401 identical to the one writeAppError renders for
// ErrUnauthenticated. The request id comes from the response header
// internal/api sets before this middleware runs, and is left out when nothing
// set one.
func writeProblem(response http.ResponseWriter, status int, detail string) {
	body, _ := json.Marshal(struct { //nolint:errchkjson // strings and an int always marshal
		Type      string `json:"type"`
		Title     string `json:"title"`
		Status    int    `json:"status"`
		Detail    string `json:"detail"`
		RequestID string `json:"request_id,omitempty"`
	}{"about:blank", http.StatusText(status), status, detail, response.Header().Get("X-Request-Id")})
	response.Header().Set("Content-Type", "application/problem+json")
	response.WriteHeader(status)
	_, _ = response.Write(body)
}
