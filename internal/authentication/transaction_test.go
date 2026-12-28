package authentication_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/encryption"
)

const (
	sealingKey      = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	otherSealingKey = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

func newSealer(t *testing.T, key string) *encryption.Cipher {
	t.Helper()
	cipher, err := encryption.NewCipher(key)
	require.NoError(t, err)
	return cipher
}

var loginInProgress = authentication.Transaction{
	State:        "state-example",
	Nonce:        "nonce-example",
	CodeVerifier: "code-verifier-example",
	ReturnTo:     "/stacks/web",
}

// sealedIssuedAt seals a transaction with an IssuedAt of the test's choosing,
// which SealTransaction never allows. It stands in for a cookie sealed that
// long ago: SealTransaction and OpenTransaction read the wall clock directly,
// so there is no clock to move instead.
func sealedIssuedAt(t *testing.T, cipher *encryption.Cipher, issuedAt time.Time) string {
	t.Helper()
	transaction := loginInProgress
	transaction.IssuedAt = issuedAt.Unix()
	encoded, err := json.Marshal(transaction)
	require.NoError(t, err)
	sealed, err := cipher.Encrypt(string(encoded))
	require.NoError(t, err)
	return sealed
}

// withMiddleCharacterChanged alters one character well inside the ciphertext,
// the smallest edit an attacker could make to the cookie.
func withMiddleCharacterChanged(sealed string) string {
	middle := len(sealed) / 2
	replacement := "A"
	if sealed[middle] == 'A' {
		replacement = "B"
	}
	return sealed[:middle] + replacement + sealed[middle+1:]
}

func TestOpenTransactionReturnsTheStateNonceAndVerifierThatWereSealed(t *testing.T) {
	sealer := newSealer(t, sealingKey)
	sealed, err := authentication.SealTransaction(sealer, loginInProgress)
	require.NoError(t, err)

	opened, err := authentication.OpenTransaction(sealer, sealed)

	require.NoError(t, err)
	assert.Equal(t, loginInProgress.State, opened.State)
	assert.Equal(t, loginInProgress.Nonce, opened.Nonce)
	assert.Equal(t, loginInProgress.CodeVerifier, opened.CodeVerifier)
	assert.Equal(t, loginInProgress.ReturnTo, opened.ReturnTo)
}

func TestSealedTransactionDoesNotRevealTheStateNonceOrVerifier(t *testing.T) {
	// The verifier must never reach the browser in clear, and a readable
	// state is one a login-CSRF attacker can copy into a query string.
	sealed, err := authentication.SealTransaction(newSealer(t, sealingKey), loginInProgress)
	require.NoError(t, err)

	assert.NotContains(t, sealed, loginInProgress.State)
	assert.NotContains(t, sealed, loginInProgress.Nonce)
	assert.NotContains(t, sealed, loginInProgress.CodeVerifier)
}

func TestOpenTransactionRefusesATamperedCookie(t *testing.T) {
	sealer := newSealer(t, sealingKey)
	sealed, err := authentication.SealTransaction(sealer, loginInProgress)
	require.NoError(t, err)

	_, err = authentication.OpenTransaction(sealer, withMiddleCharacterChanged(sealed))

	assert.Error(t, err)
}

func TestOpenTransactionRefusesACookieSealedUnderAnotherKey(t *testing.T) {
	sealed, err := authentication.SealTransaction(newSealer(t, otherSealingKey), loginInProgress)
	require.NoError(t, err)

	_, err = authentication.OpenTransaction(newSealer(t, sealingKey), sealed)

	assert.Error(t, err)
}

func TestOpenTransactionRefusesAPlainTextCookie(t *testing.T) {
	// What a browser could forge without the key: the transaction in clear.
	forged, err := json.Marshal(loginInProgress)
	require.NoError(t, err)

	_, err = authentication.OpenTransaction(newSealer(t, sealingKey), string(forged))

	assert.Error(t, err)
}

func TestOpenTransactionRefusesATransactionOlderThanTenMinutes(t *testing.T) {
	// 601s ago is past the 600s transactionMaxAge however long the test takes.
	sealer := newSealer(t, sealingKey)
	sealed := sealedIssuedAt(t, sealer, time.Now().Add(-601*time.Second))

	_, err := authentication.OpenTransaction(sealer, sealed)

	assert.ErrorIs(t, err, authentication.ErrTransactionExpired)
}

func TestOpenTransactionAcceptsATransactionUnderTenMinutesOld(t *testing.T) {
	// The other side of the age check, with 30s of margin for a slow run.
	sealer := newSealer(t, sealingKey)
	sealed := sealedIssuedAt(t, sealer, time.Now().Add(-570*time.Second))

	opened, err := authentication.OpenTransaction(sealer, sealed)

	require.NoError(t, err)
	assert.Equal(t, loginInProgress.State, opened.State)
}

func TestSealTransactionIgnoresACallerSuppliedIssuedAt(t *testing.T) {
	// IssuedAt is the server's own stamp: an IssuedAt of 1970 passed in must
	// be overwritten, or the transaction would open as long expired.
	sealer := newSealer(t, sealingKey)
	transaction := loginInProgress
	transaction.IssuedAt = 1
	sealed, err := authentication.SealTransaction(sealer, transaction)
	require.NoError(t, err)

	_, err = authentication.OpenTransaction(sealer, sealed)

	assert.NoError(t, err)
}

func TestSafeReturnToKeepsASameOriginPath(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{"the root", "/"},
		{"a nested path", "/stacks/web"},
		{"a path with a query", "/stacks/web?tab=runs"},
		{"a path with a fragment", "/stacks/web#history"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.raw, authentication.SafeReturnTo(test.raw))
		})
	}
}

// @openspec ui/sign-in#a-way-back-that-isnt-a-page
func TestSafeReturnToReplacesAnythingOffSiteOrUnsafeWithTheRoot(t *testing.T) {
	// The open-redirect guard on /v1/auth/login. Each row is a shape
	// docs/authentication.md names as refused, or one that reaches another
	// origin in a browser.
	tests := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"an absolute URL", "https://evil.example/stacks"},
		{"a scheme without slashes", "https:evil.example"},
		{"a javascript URL", "javascript:alert(1)"},
		{"a relative path", "stacks/web"},
		{"a protocol-relative URL", "//evil.example/stacks"},
		{"a backslash protocol-relative URL", `/\evil.example/stacks`},
		{"a userinfo-bearing protocol-relative URL", "//user@evil.example/"},
		{"a parent segment", "/stacks/../admin"},
		{"a dot segment", "/./stacks"},
		{"a doubled slash inside the path", "/stacks//web"},
		{"an encoded protocol-relative path", "/%2F%2Fevil.example"},
		{"a newline", "/stacks\n/web"},
		{"a tab", "/\t/evil.example"},
		{"a header-splitting CRLF", "/stacks\r\nSet-Cookie: x=y"},
		// url.Parse refuses only ASCII controls; a C1 control such as NEL
		// gets through it and must still be refused.
		{"a C1 control character", "/stacks\u0085/web"},
		{"the API root", "/v1"},
		{"the login route, which would loop", "/v1/auth/login"},
		{"any API path", "/v1/stacks"},
		// The router decodes the path before it matches, so these reach the
		// same routes as the two above: %76 is "v" and %31 is "1".
		{"the login route with v percent-encoded", "/%761/auth/login"},
		{"an API path with 1 percent-encoded", "/v%31/stacks"},
		{"the API root with a query", "/v1?tab=runs"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, "/", authentication.SafeReturnTo(test.raw))
		})
	}
}
