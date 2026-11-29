package activities

// Internal: what the log holds is tested through RunTerraform. What stays
// here is the writer's contract with the stream feeding it, which RunTerraform
// can't show: the count Write reports (the sandbox stream ignores it), and
// writes split at a point the test chooses.

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

// logBuffer is a log destination that keeps what reaches it.
type logBuffer struct{ bytes.Buffer }

func (*logBuffer) Close() error { return nil }

// awsSecret is a credential whose value the tests split across writes.
var awsSecret = domain.RunCredentials{Environment: map[string]string{"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"}}

// redactedLog writes each of writes through the writer RunTerraform builds for
// credentials, closes it as RunTerraform does, and returns what reached the
// log.
func redactedLog(t *testing.T, credentials domain.RunCredentials, writes ...string) string {
	t.Helper()
	log := &logBuffer{}
	writer := newRedactingWriter(log, redactedValues(credentials))
	for _, write := range writes {
		_, err := writer.Write([]byte(write))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return log.String()
}

// splitsOf is text cut into two writes at every point inside it, keyed by
// where the cut falls.
func splitsOf(text string) map[string][2]string {
	splits := make(map[string][2]string, len(text))
	for cut := 1; cut < len(text); cut++ {
		splits[text[:cut]+"|"+text[cut:]] = [2]string{text[:cut], text[cut:]}
	}
	return splits
}

// The stream feeding the writer wrote len(body) bytes; reporting the shorter
// redacted length would read as a short write to an io.Copy.
func TestRedactingWriterReportsTheLengthItWasGiven(t *testing.T) {
	writer := newRedactingWriter(&logBuffer{}, redactedValues(domain.RunCredentials{
		Environment: map[string]string{"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"},
	}))
	body := []byte("secret wJalrXUtnFEMI-example\n")

	n, err := writer.Write(body)

	require.NoError(t, err)
	assert.Equal(t, len(body), n)
}

// Output reaches the writer in chunks cut anywhere: pipe reads, and the
// sandbox's 32 KiB frames (#696).
func TestRedactionReplacesAValueSplitAcrossTwoWrites(t *testing.T) {
	log := redactedLog(t, awsSecret, "secret wJalrXUt", "nFEMI-example\n")

	assert.Equal(t, "secret ******\n", log)
}

func TestRedactionReplacesAValueCutAtAnyPoint(t *testing.T) {
	for name, writes := range splitsOf("key=wJalrXUtnFEMI-example;") {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, "key=******;", redactedLog(t, awsSecret, writes[0], writes[1]))
		})
	}
}

func TestRedactionReplacesAValueSplitAcrossThreeWrites(t *testing.T) {
	log := redactedLog(t, awsSecret, "secret wJal", "rXUtnFE", "MI-example\n")

	assert.Equal(t, "secret ******\n", log)
}

// A write is held back only while it ends in what could start a value; once
// the next write shows it doesn't, it reaches the log as written.
func TestTextThatOnlyStartsLikeAValueReachesTheLogAsWritten(t *testing.T) {
	log := redactedLog(t, awsSecret, "region wJalr", "eady set\n")

	assert.Equal(t, "region wJalready set\n", log)
}

// The command's last bytes aren't lost because they could have started a
// value: Close writes them as they are.
func TestCloseWritesWhatWasHeldBack(t *testing.T) {
	log := redactedLog(t, awsSecret, "exit with wJalrX")

	assert.Equal(t, "exit with wJalrX", log)
}

// Holding back is invisible to the stream: it wrote the whole body.
func TestRedactingWriterReportsTheLengthItWasGivenWhileHoldingBack(t *testing.T) {
	writer := newRedactingWriter(&logBuffer{}, redactedValues(awsSecret))
	body := []byte("secret wJalrXUt")

	n, err := writer.Write(body)

	require.NoError(t, err)
	assert.Equal(t, len(body), n)
}

// Output that can't start a value isn't held: the live log follows the
// command without waiting for its next write.
func TestOutputThatCannotStartAValueReachesTheLogAtOnce(t *testing.T) {
	log := &logBuffer{}
	writer := newRedactingWriter(log, redactedValues(awsSecret))

	_, err := writer.Write([]byte("Plan: 1 to add\n"))

	require.NoError(t, err)
	assert.Equal(t, "Plan: 1 to add\n", log.String())
}

// Values overlap: one ends where another could start. The whole value in a
// write is replaced before anything is held back, so none of it leaks.
func TestAValueWhoseEndStartsAnotherIsReplacedWhole(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{"A": "tok-abcd", "B": "abcd-xyz9"}}

	log := redactedLog(t, credentials, "tok-abcd", " done\n")

	assert.Equal(t, "****** done\n", log)
}
