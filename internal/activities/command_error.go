package activities

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// commandErrorLimit caps the message a failed command leaves on its run. It
// is template-controlled text stored on every failed execution, so it is
// bounded; a long error past the first is cut rather than dropped.
const commandErrorLimit = 4096

// commandError is the errors a failed Terraform command printed, as it
// printed them: from its first "Error: " line on, up to a warning or the end.
// Errors that follow the first stay: a provider often says what failed first
// and the cloud's reason next, as AWS does when it refuses a role (#821). The
// end of a spool the cap cut is its marker, which the command never printed
// (#538). Every command runs with -no-color, so diagnostics are plain lines
// with nothing to strip. It is "" when the output holds no error, as when the
// command was killed (issue 522).
func commandError(log []byte) string {
	var block []string
	for line := range strings.SplitSeq(string(log), "\n") {
		if block == nil {
			if strings.HasPrefix(line, "Error: ") {
				block = []string{line}
			}
			continue
		}
		if strings.HasPrefix(line, "Warning: ") || line == truncatedLine {
			break
		}
		block = append(block, line)
	}
	return truncateUTF8(strings.TrimSpace(strings.Join(block, "\n")), commandErrorLimit)
}

// truncateUTF8 cuts s to at most limit bytes without splitting a rune.
func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := []byte(s[:limit])
	for len(cut) > 0 && !utf8.Valid(cut) {
		cut = cut[:len(cut)-1]
	}
	return string(bytes.TrimRight(cut, " \n"))
}
