package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// production is the environment of an install with OPENPLAN_ENVIRONMENT=production.
func production(name string) string {
	return map[string]string{"OPENPLAN_ENVIRONMENT": "production"}[name]
}

// docs/operations.md, "Logs": in production every line is one JSON object,
// its fields beside the time, the level and the message.
func TestNewLogger_ProductionLineIsJSON(t *testing.T) {
	var buffer bytes.Buffer
	logger := newLogger(&buffer, production)

	logger.Error("openplan executor failed", "error", "dial temporal: connection refused")

	var line map[string]any
	require.NoError(t, json.Unmarshal(buffer.Bytes(), &line))
	assert.ElementsMatch(t, []string{"time", "level", "msg", "error"}, slices.Collect(maps.Keys(line)))
}
