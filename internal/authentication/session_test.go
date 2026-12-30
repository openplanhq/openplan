package authentication_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

// signedIn is the reference moment for the session cases: a session created
// here with the default bounds is idle-dead at 10:00 and absolutely dead at 17:00.
var signedIn = time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)

func sessionSeenAt(lastSeen time.Time) authentication.Session {
	return authentication.Session{
		Subject:           "user-1",
		CreatedAt:         signedIn,
		LastSeenAt:        lastSeen,
		AbsoluteExpiresAt: signedIn.Add(authentication.DefaultSessionAbsoluteTTL),
	}
}

func TestSessionIsLiveWithinBothBounds(t *testing.T) {
	session := sessionSeenAt(signedIn)

	assert.True(t, session.IsLive(signedIn.Add(59*time.Minute), authentication.DefaultSessionIdleTTL))
}

// @openspec backend/auth/sign-in-and-sessions#left-idle
func TestSessionIsDeadAtItsIdleDeadline(t *testing.T) {
	// The idle bound is exclusive: a request at LastSeenAt+idle is too late.
	session := sessionSeenAt(signedIn)

	assert.False(t, session.IsLive(signedIn.Add(time.Hour), authentication.DefaultSessionIdleTTL))
}

// @openspec backend/auth/sign-in-and-sessions#in-use-all-day
func TestSessionIsDeadAtItsAbsoluteDeadlineThoughRecentlySeen(t *testing.T) {
	// Seen a minute before 17:00, so the idle bound would run to 17:59; the
	// absolute bound still ends it at 17:00.
	session := sessionSeenAt(signedIn.Add(8*time.Hour - time.Minute))

	assert.False(t, session.IsLive(signedIn.Add(8*time.Hour), authentication.DefaultSessionIdleTTL))
}

func TestRevokedSessionIsDeadWithinBothBounds(t *testing.T) {
	// Back-channel logout relies on revocation ending a session at once,
	// whatever its clock bounds say.
	session := sessionSeenAt(signedIn)
	session.RevokedAt = signedIn.Add(time.Minute)

	assert.False(t, session.IsLive(signedIn.Add(2*time.Minute), authentication.DefaultSessionIdleTTL))
}

func TestSessionExpiresAtTheIdleBoundWhenItComesFirst(t *testing.T) {
	session := sessionSeenAt(signedIn.Add(time.Hour))

	assert.Equal(t, signedIn.Add(2*time.Hour), session.ExpiresAt(authentication.DefaultSessionIdleTTL))
}

func TestSessionExpiresAtTheAbsoluteBoundWhenItComesFirst(t *testing.T) {
	// Seen at 16:30: idle would allow 17:30, past the 17:00 absolute bound.
	session := sessionSeenAt(signedIn.Add(7*time.Hour + 30*time.Minute))

	assert.Equal(t, signedIn.Add(8*time.Hour), session.ExpiresAt(authentication.DefaultSessionIdleTTL))
}

func TestHashSessionIDIsTheHexSHA256OfTheCookieValue(t *testing.T) {
	// Stored rows are keyed by this value, so changing the function would sign
	// out everyone. Expected value from `printf %s session-id-example | sha256sum`.
	assert.Equal(t,
		"db35ebb09ef71a2378e8f72589e8310d7ead53b379b6bbc265f410abd0c09270",
		authentication.HashSessionID("session-id-example"))
}

func TestNewRandomTokenIs43URLSafeCharacters(t *testing.T) {
	// 32 bytes in unpadded base64url is 43 characters, the session cookie size
	// docs/authentication.md documents.
	token, err := authentication.NewRandomToken()

	require.NoError(t, err)
	assert.Regexp(t, `^[A-Za-z0-9_-]{43}$`, token)
}

func TestNewRandomTokenDiffersBetweenCalls(t *testing.T) {
	first, err := authentication.NewRandomToken()
	require.NoError(t, err)
	second, err := authentication.NewRandomToken()
	require.NoError(t, err)

	assert.NotEqual(t, first, second)
}

func TestAuthCookiesHaveTheDocumentedAttributes(t *testing.T) {
	// docs/authentication.md "Browser Session": both cookies are HttpOnly and
	// SameSite=Lax (Strict would drop the cookie on the IdP's cross-site
	// callback); the session cookie is browser-session scoped at /, the
	// transaction cookie lives 600s under /v1/auth. A cleared cookie keeps the
	// path, or the browser would not match and delete the one it holds.
	tests := []struct {
		name   string
		cookie *http.Cookie
		want   http.Cookie
	}{
		{"session cookie", authentication.SessionCookie("ref", true),
			http.Cookie{Name: "openplan_session", Value: "ref", Path: "/", MaxAge: 0}},
		{"transaction cookie", authentication.TransactionCookie("sealed", true),
			http.Cookie{Name: "openplan_auth_tx", Value: "sealed", Path: "/v1/auth", MaxAge: 600}},
		{"cleared session cookie", authentication.ClearedSessionCookie(true),
			http.Cookie{Name: "openplan_session", Value: "", Path: "/", MaxAge: -1}},
		{"cleared transaction cookie", authentication.ClearedTransactionCookie(true),
			http.Cookie{Name: "openplan_auth_tx", Value: "", Path: "/v1/auth", MaxAge: -1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			want := test.want
			want.HttpOnly = true
			want.Secure = true
			want.SameSite = http.SameSiteLaxMode

			assert.Equal(t, want, *test.cookie)
		})
	}
}

func TestAuthCookiesAreNotSecureWhenSecureCookiesAreOff(t *testing.T) {
	// Secure is config-driven so the local HTTP stack can sign in.
	assert.False(t, authentication.SessionCookie("ref", false).Secure)
	assert.False(t, authentication.TransactionCookie("sealed", false).Secure)
}
