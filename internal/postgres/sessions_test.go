package postgres_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/encryption"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// signIn is the moment every arranged session signed in; each lasts eight
// hours from it.
var signIn = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

const idToken = "header.claims.signature"

func sessionStore(t *testing.T) fixture {
	t.Helper()
	cipher, err := encryption.NewCipher(strings.Repeat("k", 32))
	require.NoError(t, err)
	pool := postgrestest.MigratedPool(t)
	return fixture{t: t, pool: pool, store: postgres.NewStore(pool, postgres.WithSessionCipher(cipher))}
}

func session(idHash, subject, idpSessionID string) authentication.Session {
	return authentication.Session{
		IDHash: idHash, Subject: subject, IDPSessionID: idpSessionID, IDToken: idToken,
		CreatedAt: signIn, LastSeenAt: signIn, AbsoluteExpiresAt: signIn.Add(8 * time.Hour),
	}
}

func (f fixture) createSession(s authentication.Session) {
	f.t.Helper()
	require.NoError(f.t, f.store.CreateSession(f.t.Context(), s))
}

func TestASessionsIDTokenIsStoredEncryptedAndReadBackInTheClear(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))

	read, err := f.store.SessionByHash(t.Context(), "hash-1")
	require.NoError(t, err)

	assert.Equal(t, idToken, read.IDToken)
	assert.Equal(t, 0, f.count(`select count(*) from sessions where id_token_ciphertext like '%' || $1 || '%'`, idToken))
}

func TestCreatingASessionWithoutASessionCipherIsRefusedAndStoresNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	err := f.store.CreateSession(t.Context(), session("hash-1", "alice", "sid-1"))

	require.ErrorIs(t, err, authentication.ErrSessionEncryptionUnavailable)
	assert.Equal(t, 0, f.count(`select count(*) from sessions`))
}

func TestReadingASessionThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)

	_, err := f.store.SessionByHash(t.Context(), "hash-gone")

	assert.ErrorIs(t, err, authentication.ErrSessionNotFound)
}

func TestTheReaperDeletesOnlySessionsPastTheirAbsoluteBoundBeforeTheCutoff(t *testing.T) {
	t.Parallel()
	// Expiring at the cutoff exactly is not before it, so that one stays.
	f := sessionStore(t)
	cutoff := signIn.Add(8 * time.Hour)
	expired := session("hash-expired", "alice", "")
	expired.AbsoluteExpiresAt = cutoff.Add(-time.Second)
	f.createSession(expired)
	f.createSession(session("hash-at-cutoff", "alice", ""))

	deleted, err := f.store.DeleteSessionsExpiredBefore(t.Context(), cutoff)
	require.NoError(t, err)

	assert.Equal(t, 1, deleted)
	assert.Equal(t, 0, f.count(`select count(*) from sessions where id_hash = 'hash-expired'`))
	assert.Equal(t, 1, f.count(`select count(*) from sessions where id_hash = 'hash-at-cutoff'`))
}

func TestTouchingASessionMovesItsIdleBoundButNotItsAbsoluteOne(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", ""))
	seen := signIn.Add(time.Hour)

	require.NoError(t, f.store.TouchSession(t.Context(), "hash-1", seen))

	assert.Equal(t, 1, f.count(`select count(*) from sessions where last_seen_at = $1 and absolute_expires_at = $2`,
		seen, signIn.Add(8*time.Hour)))
}

// @openspec backend/auth/sign-in-and-sessions#one-browsers-session
func TestRevokingByAnIDPSessionIDRevokesOnlyTheSessionFromIt(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-laptop", "alice", "sid-1"))
	f.createSession(session("hash-phone", "alice", "sid-2"))

	revoked, err := f.store.RevokeSessionsByIDPSessionID(t.Context(), "sid-1", signIn.Add(time.Hour))
	require.NoError(t, err)

	assert.Equal(t, 1, revoked)
	assert.Equal(t, 1, f.count(`select count(*) from sessions where id_hash = 'hash-phone' and revoked_at is null`))
}

func TestRevokingBySubjectRevokesThatSubjectsLiveSessionsOnly(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-alice-1", "alice", "sid-1"))
	f.createSession(session("hash-alice-2", "alice", "sid-2"))
	f.createSession(session("hash-bob", "bob", "sid-3"))
	revokedAt := signIn.Add(time.Hour)

	revoked, err := f.store.RevokeSessionsBySubject(t.Context(), "alice", revokedAt)
	require.NoError(t, err)

	assert.Equal(t, 2, revoked)
	assert.Equal(t, 0, f.count(`select count(*) from sessions where subject = 'bob' and revoked_at is not null`))
}

func TestRevokingASessionAgainKeepsWhenItWasFirstRevoked(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))
	first := signIn.Add(time.Hour)
	require.NoError(t, f.store.RevokeSession(t.Context(), "hash-1", first))

	require.NoError(t, f.store.RevokeSession(t.Context(), "hash-1", first.Add(time.Hour)))

	assert.Equal(t, 1, f.count(`select count(*) from sessions where revoked_at = $1`, first))
}

func TestRevokingByAnEmptyIDPSessionIDRevokesNothing(t *testing.T) {
	t.Parallel()
	// A provider that omits sid stores it empty; an empty sid in a logout
	// must not match every such session.
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", ""))

	revoked, err := f.store.RevokeSessionsByIDPSessionID(t.Context(), "", signIn)
	require.NoError(t, err)

	assert.Zero(t, revoked)
	assert.Equal(t, 0, f.count(`select count(*) from sessions where revoked_at is not null`))
}

func TestRevokingASubjectsSessionsWithoutAnIDPSessionLeavesTheOnesWithOne(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-no-sid", "alice", ""))
	f.createSession(session("hash-sid", "alice", "sid-1"))

	revoked, err := f.store.RevokeSessionsBySubjectWithoutIDPSession(t.Context(), "alice", signIn)
	require.NoError(t, err)

	assert.Equal(t, 1, revoked)
	assert.Equal(t, 1, f.count(`select count(*) from sessions where id_hash = 'hash-sid' and revoked_at is null`))
}

func TestARevokedSessionReadsAsRevoked(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))
	revokedAt := signIn.Add(time.Hour)
	require.NoError(t, f.store.RevokeSession(t.Context(), "hash-1", revokedAt))

	read, err := f.store.SessionByHash(t.Context(), "hash-1")
	require.NoError(t, err)

	assert.True(t, revokedAt.Equal(read.RevokedAt))
}

// After SESSION_ENCRYPTION_KEY changes, a session sealed under the old key
// can never open again (docs/authentication.md, "Browser Session").

// rotated is a store over f's schema whose session key is another one, as
// the api is after the key changes.
func (f fixture) rotated() *postgres.Store {
	f.t.Helper()
	cipher, err := encryption.NewCipher(strings.Repeat("r", 32))
	require.NoError(f.t, err)
	return postgres.NewStore(f.pool, postgres.WithSessionCipher(cipher))
}

func TestASessionSealedUnderAnotherKeyIsNotFound(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))

	_, err := f.rotated().SessionByHash(t.Context(), "hash-1")

	assert.ErrorIs(t, err, authentication.ErrSessionNotFound)
}

func TestReadingASessionSealedUnderAnotherKeyDeletesIt(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))

	_, _ = f.rotated().SessionByHash(t.Context(), "hash-1")

	assert.Equal(t, 0, f.count(`select count(*) from sessions where id_hash = 'hash-1'`))
}

// No session key at all is a wiring defect, not a changed key: the session
// may open fine once the api is configured, so it is an error, and kept.
func TestReadingASessionWithoutASessionCipherFails(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))

	_, err := postgres.NewStore(f.pool).SessionByHash(t.Context(), "hash-1")

	assert.ErrorIs(t, err, authentication.ErrSessionEncryptionUnavailable)
}

func TestReadingASessionWithoutASessionCipherKeepsIt(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session("hash-1", "alice", "sid-1"))

	_, _ = postgres.NewStore(f.pool).SessionByHash(t.Context(), "hash-1")

	assert.Equal(t, 1, f.count(`select count(*) from sessions where id_hash = 'hash-1'`))
}

// What the session middleware answers in front of the real store: a cookie
// whose session was sealed under the old key goes to sign-in (401), while a
// store that can't be read at all is still a 503.

// authenticated serves a request carrying cookie through the session
// middleware in front of store, a minute after signIn.
func authenticated(store authentication.SessionStore, cookie string) *httptest.ResponseRecorder {
	clock := func() time.Time { return signIn.Add(time.Minute) }
	next := http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) { response.WriteHeader(http.StatusNoContent) })
	request := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	request.AddCookie(&http.Cookie{Name: authentication.SessionCookieName, Value: cookie})
	response := httptest.NewRecorder()
	authentication.RequireAuthentication(store, authentication.DefaultSessionIdleTTL, clock)(next).ServeHTTP(response, request)
	return response
}

// @openspec backend/auth/sign-in-and-sessions#the-encryption-key-was-changed
func TestACookieWhoseSessionWasSealedUnderAnotherKeyIsSentToSignIn(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session(authentication.HashSessionID("cookie-1"), "alice", "sid-1"))

	response := authenticated(f.rotated(), "cookie-1")

	assert.Equal(t, http.StatusUnauthorized, response.Code)
}

func TestASessionStoreThatCannotBeReadIs503(t *testing.T) {
	t.Parallel()
	f := sessionStore(t)
	f.createSession(session(authentication.HashSessionID("cookie-1"), "alice", "sid-1"))
	// A closed pool fails every query, as a database that went away does.
	f.pool.Close()

	response := authenticated(f.store, "cookie-1")

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
}
