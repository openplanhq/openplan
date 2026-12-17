package strval

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// SafeOpaque reports whether value is usable as an opaque identifier or
// credential in a URL path, a header, or a request body: non-empty and free of
// whitespace and control characters, so it cannot terminate a header or split a
// request.
//
// It says nothing about the value being correct, only about it being safe to
// transmit uninterpreted.
//
//	"01H8XV"      → true
//	"has space"   → false
//	"has\nnewline" → false
//	""            → false
func SafeOpaque(value string) bool {
	return value != "" && strings.IndexFunc(value, func(character rune) bool {
		return unicode.IsSpace(character) || unicode.IsControl(character)
	}) == -1
}

// StorableText reports whether Postgres text can hold value: valid UTF-8 with
// no NUL. Postgres refuses anything else with an encoding error (SQLSTATE
// 22021) rather than storing or matching it.
//
//	"01H8XV" → true
//	"ключ"   → true
//	"a\x00b" → false
//	"a\xffb" → false
func StorableText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}
