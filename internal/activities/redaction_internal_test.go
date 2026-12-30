package activities

// Internal: what the log holds is tested through RunTerraform. What stays
// here is the writer's contract with the stream feeding it, which RunTerraform
// can't show: the count Write reports (the sandbox stream ignores it), and
// writes split at a point the test chooses.

import (
	"bytes"
	"errors"
	"strings"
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

// @openspec backend/environment/handling#in-its-log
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

// A value that contains another is replaced whole, even when the cut falls
// after the inner value: the outer one's start must be held back unreplaced,
// or replacing the inner value first hides it and the rest goes out in clear.
func TestRedactionReplacesAValueContainingAnotherSplitAfterTheInnerOne(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{
		"GOOGLE_PROJECT":     "my-proj",
		"GOOGLE_CREDENTIALS": `{"project_id":"my-proj","private_key":"MIIEvQIBADAN"}`,
	}}

	log := redactedLog(t, credentials, `creds {"project_id":"my-proj","priv`, `ate_key":"MIIEvQIBADAN"}`+"\n")

	assert.Equal(t, "creds ******\n", log)
}

// A PEM key is the common long value, and it starts with dashes that
// ordinary output also prints: a cut anywhere in it, the dashes included,
// must still redact it whole.
func TestRedactionReplacesAPEMKeyCutAtAnyPoint(t *testing.T) {
	pem := domain.RunCredentials{Environment: map[string]string{"TLS_KEY": "-----BEGIN KEY-----MIIEvQ-----END KEY-----"}}
	for name, writes := range splitsOf("key: -----BEGIN KEY-----MIIEvQ-----END KEY-----\n") {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, "key: ******\n", redactedLog(t, pem, writes[0], writes[1]))
		})
	}
}

// fullLog refuses every write and records whether it was closed.
type fullLog struct{ closed bool }

var errLogFull = errors.New("disk full")

func (*fullLog) Write([]byte) (int, error) { return 0, errLogFull }
func (log *fullLog) Close() error          { log.closed = true; return nil }

// A failed write is reported as one, not as the whole body written.
func TestRedactingWriterReportsAFailedWrite(t *testing.T) {
	writer := newRedactingWriter(&fullLog{}, redactedValues(awsSecret))

	n, err := writer.Write([]byte("Plan: 1 to add\n"))

	assert.ErrorIs(t, err, errLogFull)
	assert.Zero(t, n)
}

// Close reports a held tail it couldn't write, and still releases the log.
func TestCloseReportsAFailedFlushAndStillClosesTheLog(t *testing.T) {
	log := &fullLog{}
	writer := newRedactingWriter(log, redactedValues(awsSecret))
	writer.held = []byte("wJalrX")

	err := writer.Close()

	assert.ErrorIs(t, err, errLogFull)
	assert.True(t, log.closed)
}

// A short value whose own text overlaps, printed over and over, could keep
// every byte in doubt: past a bound the chain is let go redacted, but a value
// still unfinished at the end of the write is held, not let out with it.
func TestRepeatedOverlappingValueIsLetGoButAnUnfinishedValueIsHeld(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{"PIN": "aa", "KEY": "aSECRETKEY"}}

	log := redactedLog(t, credentials, strings.Repeat("a", 1001)+"aSECR", "ETKEY tail\n")

	assert.NotContains(t, log, "SECRETKEY")
	assert.True(t, strings.HasSuffix(log, "****** tail\n"), log)
}

// The window spanning searches is exact at both ends: a whole value that
// starts one byte after the cut's earliest reach, or ends one byte before
// its latest, still moves the cut back. Values from the verifier's fuzz.
func TestCutMovesBackOverAValueStartingAtTheEarliestPoint(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{"A": "abcdQ", "B": "Qrstuvw"}}

	log := redactedLog(t, credentials, "x abcdQ", "end\n")

	assert.Equal(t, "x ******end\n", log)
}

func TestCutMovesBackOverAValueEndingAtTheLatestPoint(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{"A": "ZQrs", "B": "Qrstuvw"}}

	log := redactedLog(t, credentials, "x ZQrs", "end\n")

	assert.Equal(t, "x ******end\n", log)
}

// Moving the cut back can bring another whole value across it, so the check
// runs again until the cut stops moving.
func TestCutKeepsMovingBackWhileAWholeValueSpansIt(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{"A": "Qrstuvwxyz", "B": "ccd", "C": "dQ"}}

	log := redactedLog(t, credentials, "x ccdQ", "end\n")

	assert.Equal(t, "x ******Qend\n", log)
}

// A whole value can be held at the end, because its end also starts another
// value; Close redacts it like any other output.
func TestCloseRedactsAWholeValueHeldAtTheEnd(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{"A": "tok-abcd", "B": "abcd-xyz9"}}

	log := redactedLog(t, credentials, "token tok-abcd")

	assert.Equal(t, "token ******", log)
}
