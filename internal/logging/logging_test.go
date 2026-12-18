package logging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/logging"
)

// The contract docs/operations.md's "Logs" states: a line is a JSON object
// in production and text anywhere else, debug lines only with debug on, and
// what a context carries is on every line logged with it.

// line decodes the one JSON line buffer holds.
func line(t *testing.T, buffer *bytes.Buffer) map[string]any {
	t.Helper()
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(buffer.Bytes(), &decoded))
	return decoded
}

func TestNew_JSONLineHoldsTheLevelTheMessageAndItsFields(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{JSON: true})

	logger.Warn("queue: prune failed", "error", "connection refused")

	decoded := line(t, &buffer)
	delete(decoded, "time")
	assert.Equal(t, map[string]any{"level": "WARN", "msg": "queue: prune failed", "error": "connection refused"}, decoded)
}

func TestNew_JSONLineIsStamped(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{JSON: true})

	logger.Info("api listening")

	assert.Contains(t, line(t, &buffer), "time")
}

func TestNew_WithoutJSONALineIsText(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{})

	logger.Info("api listening", "address", ":8081")

	assert.Contains(t, buffer.String(), `level=INFO msg="api listening" address=:8081`)
}

func TestNew_DebugLineIsDroppedByDefault(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{JSON: true})

	logger.Debug("request")

	assert.Empty(t, buffer.String())
}

func TestNew_DebugLineIsKeptWithDebugOn(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{JSON: true, Debug: true})

	logger.Debug("request")

	assert.Equal(t, "DEBUG", line(t, &buffer)["level"])
}

func TestWith_LineLoggedWithTheContextCarriesItsFields(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{JSON: true})
	ctx := logging.With(context.Background(), slog.String("request_id", "req-1"))

	logger.InfoContext(ctx, "readiness: dependency is down")

	assert.Equal(t, "req-1", line(t, &buffer)["request_id"])
}

func TestWith_ContextMadeFromAnotherKeepsItsFields(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{JSON: true})
	outer := logging.With(context.Background(), slog.String("request_id", "req-1"))
	ctx := logging.With(outer, slog.String("tenant_id", "acme"))

	logger.InfoContext(ctx, "api: live log stream: follow")

	assert.Equal(t, "req-1", line(t, &buffer)["request_id"])
}

// Two contexts made from one each keep their own fields. The parent is three
// levels deep so that its fields have room to spare, which two children
// appending in place would both write into.
func TestWith_SiblingContextsKeepTheirOwnFields(t *testing.T) {
	var buffer bytes.Buffer
	logger := logging.New(&buffer, logging.Options{JSON: true})
	parent := logging.With(logging.With(logging.With(context.Background(),
		slog.String("request_id", "req-1")), slog.String("tenant_id", "acme")), slog.String("stack_id", "stack-1"))
	first := logging.With(parent, slog.String("run_id", "run-1"))
	_ = logging.With(parent, slog.String("run_id", "run-2"))

	logger.InfoContext(first, "api: live log stream: follow")

	assert.Equal(t, "run-1", line(t, &buffer)["run_id"])
}
