package authentication

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"
)

// Session is one signed-in browser, owned by openplan rather than by the IdP.
// The claims are copied at sign-in: after that, requests authenticate against
// this record and the ID token is not re-read, so session lifetime is ours to
// choose rather than a consequence of the provider's token lifespan.
//
// There is deliberately no field for the raw session ID. The value handed to
// the browser exists only in the callback handler and the cookie; the record
// can hold nothing but its hash, so a database leak yields no usable cookies.
type Session struct {
	IDHash string
	// Kind says what holds the session. It decides the session's bounds and
	// what the session may do: only a browser may approve a CLI's sign-in.
	// Empty reads as a browser, which is what every row was before kinds.
	Kind SessionKind
	// Label names the machine a CLI session was asked from, as that machine
	// reported it. It is for people to tell sessions apart; nothing trusts it.
	// Empty on a browser's session.
	Label             string
	Subject           string
	Name              string
	PreferredUsername string
	Email             string
	// IDPSessionID is the ID token's sid claim, empty when the provider omits
	// it. It is the key a back-channel logout arrives on.
	IDPSessionID string
	// IDToken is the raw ID token, kept for id_token_hint at RP-initiated
	// logout. Despite that parameter's name it is the whole token, not a
	// reference to one, so the repository encrypts it at rest.
	IDToken           string
	CreatedAt         time.Time
	LastSeenAt        time.Time
	AbsoluteExpiresAt time.Time
	// RevokedAt is the zero time while the session stands.
	RevokedAt time.Time
}

const (
	// DefaultSessionAbsoluteTTL caps a session from sign-in and cannot be
	// extended. A workday: long enough that nobody is interrupted mid-task.
	DefaultSessionAbsoluteTTL = 8 * time.Hour
	// DefaultSessionIdleTTL ends a session this long after its last request,
	// so an unattended browser does not stay authenticated overnight.
	DefaultSessionIdleTTL = time.Hour
	// DefaultCLISessionAbsoluteTTL caps a command line's session. Signing in
	// there costs a trip to the browser, so it lasts weeks rather than a
	// workday; the price is that someone removed at the provider keeps the
	// session until a bound or a revoke ends it.
	DefaultCLISessionAbsoluteTTL = 30 * 24 * time.Hour
	// DefaultCLISessionIdleTTL ends a command line's session this long after
	// its last request, so one nobody uses does not stand for the full month.
	DefaultCLISessionIdleTTL = 7 * 24 * time.Hour
	// SessionTouchInterval is how stale LastSeenAt may get before a request
	// writes it back. Sliding on every request would mean a write per
	// request; this bounds the idle check's accuracy instead.
	SessionTouchInterval = 5 * time.Minute
)

// SessionKind is what holds a session.
type SessionKind string

const (
	// SessionKindBrowser is a session the OIDC callback created.
	SessionKindBrowser SessionKind = "browser"
	// SessionKindCLI is a session a browser session approved for a command
	// line, through the device flow.
	SessionKindCLI SessionKind = "cli"
)

// SessionIdleTTLs is how long each kind of session may sit unused.
type SessionIdleTTLs struct {
	Browser time.Duration
	CLI     time.Duration
}

// For is the idle bound of a session of this kind. Any kind but a CLI's reads
// as a browser's, the shorter bound.
func (ttls SessionIdleTTLs) For(kind SessionKind) time.Duration {
	if kind == SessionKindCLI {
		return ttls.CLI
	}
	return ttls.Browser
}

var ErrSessionNotFound = errors.New("session not found")

// ErrSessionEncryptionUnavailable is returned when a session row must be
// encrypted or decrypted but the store holds no session cipher.
// SESSION_ENCRYPTION_KEY is required configuration, so this signals a wiring
// defect rather than an expected runtime state.
var ErrSessionEncryptionUnavailable = errors.New("session encryption is unavailable")

// NewRandomToken returns 32 bytes of CSPRNG output in base64url: a value with
// no structure to parse and no keyspace worth searching, for anything handed to
// a browser and later compared for equality.
//
// Session IDs and the OIDC state and nonce are all this same value. They were
// minted by two identical functions in two packages before this one, which is
// exactly the kind of thing that survives being weakened in one place only.
func NewRandomToken() (string, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

// HashSessionID reduces a session ID to what the database stores. The input is
// 32 bytes of CSPRNG output, so a plain SHA-256 is enough: there is no
// guessable keyspace for a password-style KDF to defend.
func HashSessionID(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// ExpiresAt is the earlier of the two bounds, which is what the browser is
// told so it can re-authenticate at a quiet moment.
func (s Session) ExpiresAt(idleTTL time.Duration) time.Time {
	idle := s.LastSeenAt.Add(idleTTL)
	if s.AbsoluteExpiresAt.Before(idle) {
		return s.AbsoluteExpiresAt
	}
	return idle
}

// IsLive reports whether a session may still authenticate a request.
// Revocation is unconditional and so is checked first: a revoked session is
// dead whatever the clock says, and back-channel logout depends on that being
// true the instant the row is marked.
func (s Session) IsLive(now time.Time, idleTTL time.Duration) bool {
	if !s.RevokedAt.IsZero() {
		return false
	}
	return now.Before(s.ExpiresAt(idleTTL))
}

// SessionStore is the persistence the cookie path needs. *postgres.Store
// implements it; the interface exists so the middleware and handler tests need
// no database.
type SessionStore interface {
	CreateSession(ctx context.Context, session Session) error
	SessionByHash(ctx context.Context, idHash string) (Session, error)
	TouchSession(ctx context.Context, idHash string, seenAt time.Time) error
	RevokeSession(ctx context.Context, idHash string, at time.Time) error
	RevokeSessionsByIDPSessionID(ctx context.Context, idpSessionID string, at time.Time) (int, error)
	RevokeSessionsBySubject(ctx context.Context, subject string, at time.Time) (int, error)
	// RevokeSessionsBySubjectWithoutIDPSession revokes only this subject's
	// browser sessions that carry no IdP session id. Those are exactly the
	// rows a sid-keyed revoke can never reach, which is what makes it safe to
	// use as a fallback: a session that does have a sid stays addressable by
	// its own. A CLI's session never carries a sid and is left alone: it was
	// not created by the sign-in a sid names, and signing one browser out
	// does not sign the command line out.
	RevokeSessionsBySubjectWithoutIDPSession(ctx context.Context, subject string, at time.Time) (int, error)
	// DeleteSessionsExpiredBefore removes rows whose absolute bound has passed
	// and reports how many. Revoking a session marks it rather than deleting
	// it, so this is the only thing that ever takes a row — and its encrypted
	// ID token — back out of the table.
	DeleteSessionsExpiredBefore(ctx context.Context, cutoff time.Time) (int, error)
}
