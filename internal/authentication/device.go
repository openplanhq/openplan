package authentication

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
)

// The device flow signs a command line in without it ever holding a
// credential of the provider's. The CLI asks for a pair of codes, shows the
// short one to the person, and polls with the long one; the person confirms
// the short one in a browser that is already signed in, and the next poll is
// answered with a session of the CLI's own. The provider is still the only
// way in: the browser session that approves came through the OIDC callback.
// The shape, and the field names on the wire, are RFC 8628's.

const (
	// DeviceAuthorizationTTL is how long a pair of codes may wait for a
	// person. Long enough to switch to a browser and sign in there; short
	// enough that a code read off someone's screen is soon worthless.
	DeviceAuthorizationTTL = 10 * time.Minute
	// DevicePollInterval is how often a CLI may ask whether it was approved.
	// A poll sooner than this is told to slow down.
	DevicePollInterval = 5 * time.Second
	// MaxPendingDeviceAuthorizations bounds the table. Asking for codes needs
	// no session, so without a bound anyone could fill it; with one, the worst
	// they can do is make sign-in from a CLI wait out the ten minutes.
	MaxPendingDeviceAuthorizations = 10000
	// MaxDeviceClientNameLength bounds the name a CLI gives its machine.
	MaxDeviceClientNameLength = 64
	// DefaultDeviceClientName stands in when a CLI names no machine.
	DefaultDeviceClientName = "a command line"
)

// DeviceAuthorizationStatus is where a request stands.
type DeviceAuthorizationStatus string

const (
	DeviceAuthorizationPending  DeviceAuthorizationStatus = "pending"
	DeviceAuthorizationApproved DeviceAuthorizationStatus = "approved"
	DeviceAuthorizationDenied   DeviceAuthorizationStatus = "denied"
)

// DeviceAuthorization is one CLI's request to sign in.
//
// Like a session, it holds no raw device code: the value handed to the CLI
// exists only in the response that minted it, and the record holds its hash.
// The user code is stored as it is: it must be found by what a person types,
// it is short-lived, and it opens nothing without a signed-in browser.
type DeviceAuthorization struct {
	DeviceCodeHash string
	UserCode       string
	// ClientName is the machine as the CLI reported it, shown to the person
	// who approves so they can recognise their own request.
	ClientName string
	Status     DeviceAuthorizationStatus
	CreatedAt  time.Time
	ExpiresAt  time.Time
	// LastPolledAt is the zero time until the CLI first polls.
	LastPolledAt time.Time
	// The approver's identity, copied from their session when they approve.
	// The CLI's session is built from these, so it names the person who
	// approved and nobody the CLI chose.
	Subject           string
	Name              string
	PreferredUsername string
	Email             string
}

var (
	// ErrDeviceAuthorizationNotFound is a code that names no waiting request:
	// never given out, expired, already decided or already used. They are one
	// answer so that none can be told from another.
	ErrDeviceAuthorizationNotFound = errors.New("device authorization not found")
	// ErrTooManyDeviceAuthorizations is MaxPendingDeviceAuthorizations reached.
	ErrTooManyDeviceAuthorizations = errors.New("too many device authorizations are waiting")
	// ErrDeviceUserCodeTaken is a user code that a waiting request already
	// has. The caller mints another.
	ErrDeviceUserCodeTaken = errors.New("device user code is taken")
)

// DeviceAuthorizationStore is the persistence the device flow needs.
// *postgres.Store implements it.
type DeviceAuthorizationStore interface {
	// CreateDeviceAuthorization stores a pending request, after dropping every
	// request that expired before its CreatedAt. It answers
	// ErrTooManyDeviceAuthorizations when the table is full and
	// ErrDeviceUserCodeTaken when the user code is in use.
	CreateDeviceAuthorization(ctx context.Context, authorization DeviceAuthorization) error
	// PendingDeviceAuthorization reads the request a user code names, if it
	// is still pending at now.
	PendingDeviceAuthorization(ctx context.Context, userCode string, now time.Time) (DeviceAuthorization, error)
	// DecideDeviceAuthorization moves a pending request to status, recording
	// the approver's identity from decision. A request that is not pending at
	// now is ErrDeviceAuthorizationNotFound, so a request is decided once.
	DecideDeviceAuthorization(ctx context.Context, userCode string, decision DeviceAuthorization, now time.Time) error
	// PollDeviceAuthorization reads the request a device code names as it
	// stood before this poll, and records the poll. A decided request is
	// removed by the poll that reads it, so a device code is redeemed once.
	PollDeviceAuthorization(ctx context.Context, deviceCodeHash string, now time.Time) (DeviceAuthorization, error)
}

// deviceUserCodeAlphabet is RFC 8628's: twenty consonants, so a code spells
// no word and has no letter that reads as a digit or as another letter.
const deviceUserCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"

// deviceUserCodeLength gives 20^8, about 2.6e10 codes: far more than can be
// tried against the few that are waiting in any ten minutes.
const deviceUserCodeLength = 8

// NewDeviceUserCode mints the code a person reads off their terminal, as it
// is stored: eight letters, no separator.
func NewDeviceUserCode() (string, error) {
	// 240 is the largest multiple of 20 a byte can hold, so a byte under it
	// maps to a letter with no bias and any other is drawn again.
	const unbiased = 240
	code := make([]byte, 0, deviceUserCodeLength)
	buffer := make([]byte, 1)
	for len(code) < deviceUserCodeLength {
		if _, err := rand.Read(buffer); err != nil {
			return "", err
		}
		if buffer[0] < unbiased {
			code = append(code, deviceUserCodeAlphabet[int(buffer[0])%len(deviceUserCodeAlphabet)])
		}
	}
	return string(code), nil
}

// FormatDeviceUserCode is a stored user code as a person reads it: WDJB-MJHT.
func FormatDeviceUserCode(code string) string {
	if len(code) != deviceUserCodeLength {
		return code
	}
	return code[:4] + "-" + code[4:]
}

// NormalizeDeviceUserCode reduces what a person typed to the stored form:
// letters only, in capitals, so wdjb mjht and WDJB-MJHT are the same code.
// It reports false for anything that cannot be a user code, which needs no
// lookup to refuse.
func NormalizeDeviceUserCode(typed string) (string, bool) {
	var code strings.Builder
	for _, char := range strings.ToUpper(typed) {
		switch {
		case char == '-' || char == ' ':
		case strings.ContainsRune(deviceUserCodeAlphabet, char):
			code.WriteRune(char)
		default:
			return "", false
		}
	}
	if code.Len() != deviceUserCodeLength {
		return "", false
	}
	return code.String(), true
}

// NormalizeDeviceClientName reduces the machine name a CLI sent to something
// safe to show beside an Approve button: printable, one line, bounded. A name
// with nothing left reads as DefaultDeviceClientName.
func NormalizeDeviceClientName(name string) string {
	var cleaned strings.Builder
	for _, char := range strings.TrimSpace(name) {
		if char < ' ' || char == 0x7f || char > 0x7e {
			continue
		}
		if cleaned.Len() == MaxDeviceClientNameLength {
			break
		}
		cleaned.WriteRune(char)
	}
	if cleaned.Len() == 0 {
		return DefaultDeviceClientName
	}
	return cleaned.String()
}
