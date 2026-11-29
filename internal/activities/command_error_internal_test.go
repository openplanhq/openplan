package activities

// Internal: commandError is a parser of Terraform's output with edges
// (where a block ends, how it is cut) that RunTerraform's tests reach only
// one at a time through a whole run.

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestCommandErrorIsTheFirstErrorBlockUpToTheNextDiagnostic(t *testing.T) {
	log := "Initializing...\n" +
		"Error: Unsupported argument\n\n  on main.tf line 3:\n   3:   colour = \"red\"\n\n" +
		"Error: Missing required argument\n\n  on main.tf line 9:\n"

	assert.Equal(t, "Error: Unsupported argument\n\n  on main.tf line 3:\n   3:   colour = \"red\"", commandError([]byte(log)))
}

func TestCommandErrorStopsAtAWarning(t *testing.T) {
	log := "Error: Invalid provider configuration\n\nWarning: Deprecated attribute\n\n  more warning\n"

	assert.Equal(t, "Error: Invalid provider configuration", commandError([]byte(log)))
}

// A killed command prints no error (issue 522); the run then has no message
// of the command's own to lead with.
func TestCommandErrorIsEmptyWhenTheOutputHoldsNoError(t *testing.T) {
	log := "Planning...\nWarning: Deprecated attribute\n  Error: indented, so not a diagnostic\n"

	assert.Empty(t, commandError([]byte(log)))
}

func TestCommandErrorIsCappedAtTheLimit(t *testing.T) {
	log := "Error: " + strings.Repeat("x", 2*commandErrorLimit)

	assert.Len(t, commandError([]byte(log)), commandErrorLimit)
}

// "é" is two bytes. "Error: " (7 bytes) and 4088 "é" make 8183 bytes; the
// cut at 4096 falls inside the 2045th "é" (7 + 2*2044 = 4095), which is
// dropped whole rather than left as half a rune.
func TestCommandErrorCapNeverSplitsARune(t *testing.T) {
	log := "Error: " + strings.Repeat("é", 4088)

	message := commandError([]byte(log))

	assert.True(t, utf8.ValidString(message))
	assert.Len(t, message, 4095)
}
