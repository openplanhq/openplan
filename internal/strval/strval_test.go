package strval_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/strval"
)

// SafeOpaque gates identifiers and credentials before they go into a URL path,
// a header or a request body (config/auth.go, authorization/bootstrap.go). A
// false "true" lets a value split a header or a request, so the rejecting
// claims carry the weight here.

func TestSafeOpaqueAcceptsIdentifiersWithoutWhitespaceOrControls(t *testing.T) {
	cases := map[string]string{
		"ulid":                      "01H8XVZ3K9QJ5M7N2P4R6T8W0Y",
		"single character":          "a",
		"token punctuation":         "ghp_abc-123.xyz/=+~",
		"base64 with padding":       "dG9rZW4=",
		"non-ASCII letters":         "ключ",
		"astral-plane symbol":       "id\U0001F511",
		"header-hostile but no gap": "a:b;c,d",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			assert.True(t, strval.SafeOpaque(value))
		})
	}
}

func TestSafeOpaqueRejectsEmpty(t *testing.T) {
	// "No value" must never pass as a usable identifier.
	assert.False(t, strval.SafeOpaque(""))
}

func TestSafeOpaqueRejectsWhitespaceAnywhere(t *testing.T) {
	// Position matters to an attacker (a trailing CRLF ends a header, a leading
	// one starts a new line), so each position is its own case.
	cases := map[string]string{
		"only a space":          " ",
		"leading space":         " abc",
		"trailing space":        "abc ",
		"inner space":           "has space",
		"tab":                   "a\tb",
		"line feed":             "has\nnewline",
		"carriage return":       "a\rb",
		"trailing CRLF":         "token\r\n",
		"header injection":      "token\r\nX-Injected: 1",
		"vertical tab":          "a\vb",
		"form feed":             "a\fb",
		"no-break space U+00A0": "a\u00a0b",
		"line separator U+2028": "a\u2028b",
		"ideographic space":     "a\u3000b",
		"en quad U+2000":        "a\u2000b",
		"whitespace only, many": " \t\r\n",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			assert.False(t, strval.SafeOpaque(value))
		})
	}
}

func TestSafeOpaqueRejectsControlCharacters(t *testing.T) {
	// These are controls but not whitespace, so only the control check catches
	// them: NUL truncates C strings, ESC and CSI drive terminals that render
	// logs, DEL and the C1 range are controls in Unicode's Cc category.
	cases := map[string]string{
		"NUL":              "a\x00b",
		"trailing NUL":     "abc\x00",
		"bell":             "a\x07b",
		"escape":           "a\x1b[31mb",
		"delete":           "a\x7fb",
		"C1 U+0080":        "a\u0080b",
		"C1 CSI U+009B":    "a\u009bb",
		"next line U+0085": "a\u0085b",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			assert.False(t, strval.SafeOpaque(value))
		})
	}
}

func TestSafeOpaqueRejectsLineFeedAfterInvalidUTF8(t *testing.T) {
	// "\xff" decodes as U+FFFD; the decoder must resynchronise on the next byte
	// so a newline hidden behind malformed bytes is still seen.
	assert.False(t, strval.SafeOpaque("\xff\xfe\nX-Injected: 1"))
}
