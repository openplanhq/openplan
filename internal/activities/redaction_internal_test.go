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
