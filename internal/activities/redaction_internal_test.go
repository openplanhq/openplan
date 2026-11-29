package activities

// Internal: the redacting writer is the one place a credential is taken out
// of a run's log, and its contract with the stream feeding it (the count Write
// reports, what happens across writes) is not observable through RunTerraform,
// whose sandbox stream ignores the count.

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

// redactedLog writes each of writes through the writer RunTerraform builds for
// credentials and returns what reached the log.
func redactedLog(t *testing.T, credentials domain.RunCredentials, writes ...string) string {
	t.Helper()
	log := &logBuffer{}
	writer := newRedactingWriter(log, redactedValues(credentials))
	for _, write := range writes {
		_, err := writer.Write([]byte(write))
		require.NoError(t, err)
	}
	return log.String()
}

func TestRedactionReplacesEverySensitiveValue(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{
		"AWS_ACCESS_KEY_ID":     "AKIAEXAMPLE",
		"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example",
	}}

	log := redactedLog(t, credentials, "id AKIAEXAMPLE secret wJalrXUtnFEMI-example again AKIAEXAMPLE\n")

	assert.Equal(t, "id ****** secret ****** again ******\n", log)
}

func TestRedactionKeepsValuesWhoseNameIsMarkedPlain(t *testing.T) {
	credentials := domain.RunCredentials{
		Environment: map[string]string{"AWS_REGION": "eu-west-1", "AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"},
		Plain:       []string{"AWS_REGION"},
	}

	log := redactedLog(t, credentials, "region eu-west-1 secret wJalrXUtnFEMI-example\n")

	assert.Equal(t, "region eu-west-1 secret ******\n", log)
}

// Replacing the shorter value first would leave "-suffix", the rest of the
// longer secret, in the log.
func TestRedactionReplacesAValueContainingAnotherWhole(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{
		"TOKEN":          "s3cr3t",
		"TOKEN_EXTENDED": "s3cr3t-suffix",
	}}

	log := redactedLog(t, credentials, "full s3cr3t-suffix short s3cr3t\n")

	assert.Equal(t, "full ****** short ******\n", log)
}

func TestRedactedValuesAreOrderedLongestFirst(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{
		"A": "ab", "B": "abcd", "C": "abc", "D": "abcde",
	}}

	assert.Equal(t, []string{"abcde", "abcd", "abc", "ab"}, redactedValues(credentials))
}

// An empty value matches between every byte: replacing it would bury the
// whole log in asterisks.
func TestRedactionSkipsEmptyValues(t *testing.T) {
	credentials := domain.RunCredentials{Environment: map[string]string{"AWS_SESSION_TOKEN": ""}}

	log := redactedLog(t, credentials, "plan ok\n")

	assert.Equal(t, "plan ok\n", log)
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

func TestRedactionReplacesAValueSplitAcrossTwoWrites(t *testing.T) {
	t.Skip("#696: run-log redaction misses a secret split across two writes; remove this skip with the fix")
	credentials := domain.RunCredentials{Environment: map[string]string{"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"}}

	log := redactedLog(t, credentials, "secret wJalrXUt", "nFEMI-example\n")

	assert.Equal(t, "secret ******\n", log)
}
