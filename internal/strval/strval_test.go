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

// StorableText decides what a path ID may carry to Postgres (internal/api) and
// what a plan change may store (internal/domain); a false "true" there is an
// encoding error from the database, which a client sees as a 500.
func TestStorableTextAcceptsAnyValidUTF8WithoutANUL(t *testing.T) {
	cases := map[string]string{
		"empty":                "",
		"ulid":                 "01H8XVZ3K9QJ5M7N2P4R6T8W0Y",
		"non-ASCII letters":    "ключ",
		"astral-plane symbol":  "id\U0001F511",
		"other control (bell)": "a\x07b",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			assert.True(t, strval.StorableText(value))
		})
	}
}

func TestStorableTextRejectsANUL(t *testing.T) {
	// NUL is valid UTF-8, but Postgres text can't store the character with
	// code zero at all, wherever it sits.
	cases := map[string]string{
		"leading":  "\x00abc",
		"inner":    "a\x00b",
		"trailing": "abc\x00",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			assert.False(t, strval.StorableText(value))
		})
	}
}

func TestStorableTextRejectsInvalidUTF8(t *testing.T) {
	cases := map[string]string{
		// 0xff never starts or continues a UTF-8 sequence.
		"a byte UTF-8 never uses": "a\xffb",
		// 0xe2 0x82 is the start of the three-byte euro sign, cut short.
		"a truncated sequence": "\xe2\x82",
		// 0xc0 0xaf would be "/" in two bytes; UTF-8 allows only the shortest form.
		"an overlong encoding": "\xc0\xaf",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			assert.False(t, strval.StorableText(value))
		})
	}
}
