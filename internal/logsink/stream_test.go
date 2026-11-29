package logsink_test

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/logsink"
)

// The stream's key and entry format are a contract between two binaries: the
// executor writes them and the api reads them. These tests spell them out as
// literals, so a change to either side shows up here before it ships as a
// live log one binary can no longer read.

func TestStreamKeyPutsEveryLogOfARunUnderTheRunsHashTag(t *testing.T) {
	key := logsink.StreamKey(domain.TemplateRunID("run-1"), "plan-1")

	assert.Equal(t, "runlog:{run-1}:plan-1", key)
}

func TestPieceEntryIsWrittenAsKindOffsetAndData(t *testing.T) {
	entry := logsink.Entry{Kind: logsink.KindPiece, Offset: 1 << 20, Data: []byte("Plan: 1 to add\n")}

	assert.Equal(t, map[string]any{"kind": "piece", "off": "1048576", "data": "Plan: 1 to add\n"}, entry.Values())
}

func TestTruncatedEntryIsWrittenAsItsKindAlone(t *testing.T) {
	entry := logsink.Entry{Kind: logsink.KindTruncated}

	assert.Equal(t, map[string]any{"kind": "truncated"}, entry.Values())
}

func TestEndEntryIsWrittenAsKindAndState(t *testing.T) {
	entry := logsink.Entry{Kind: logsink.KindEnd, State: domain.TemplateRunLogLost}

	assert.Equal(t, map[string]any{"kind": "end", "state": "lost"}, entry.Values())
}

func TestPieceSurvivesTheStreamByteForByte(t *testing.T) {
	// Log output is not guaranteed text: a NUL, a lone continuation byte and
	// a CR must come back exactly as written.
	written := logsink.Entry{Kind: logsink.KindPiece, Offset: 42, Data: []byte("a\x00b\x80c\r\n")}

	read, err := logsink.ParseEntry(redis.XMessage{ID: "1-0", Values: written.Values()})

	require.NoError(t, err)
	assert.Equal(t, logsink.Entry{ID: "1-0", Kind: logsink.KindPiece, Offset: 42, Data: []byte("a\x00b\x80c\r\n")}, read)
}

func TestEndEntrySurvivesTheStreamWithItsState(t *testing.T) {
	written := logsink.Entry{Kind: logsink.KindEnd, State: domain.TemplateRunLogComplete}

	read, err := logsink.ParseEntry(redis.XMessage{ID: "7-1", Values: written.Values()})

	require.NoError(t, err)
	assert.Equal(t, logsink.Entry{ID: "7-1", Kind: logsink.KindEnd, State: domain.TemplateRunLogComplete}, read)
}

func TestParseEntryRefusesAnEntryItCannotMakeSenseOf(t *testing.T) {
	// A half-read entry would hand a reader bytes at the wrong place in the
	// log, or a log that claims to end while still running.
	tests := []struct {
		name   string
		values map[string]any
	}{
		{"piece without an offset", map[string]any{"kind": "piece", "data": "x"}},
		{"piece with a negative offset", map[string]any{"kind": "piece", "off": "-1", "data": "x"}},
		{"piece with a non-numeric offset", map[string]any{"kind": "piece", "off": "ten", "data": "x"}},
		{"piece without data", map[string]any{"kind": "piece", "off": "0"}},
		{"end without a state", map[string]any{"kind": "end"}},
		{"end that says the log is still live", map[string]any{"kind": "end", "state": "live"}},
		{"unknown kind", map[string]any{"kind": "chunk", "off": "0", "data": "x"}},
		{"no kind at all", map[string]any{"off": "0", "data": "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := logsink.ParseEntry(redis.XMessage{ID: "1-0", Values: tt.values})

			assert.Error(t, err)
		})
	}
}

func TestAppendEndWritesTheEndEntryThenShortensExpiryToAMinute(t *testing.T) {
	ctx := context.Background()
	valkey := newValkey()
	valkey.add("runlog:{run-1}:plan-1", piece(0, "done\n"))

	err := logsink.AppendEnd(ctx, valkey, "runlog:{run-1}:plan-1", domain.TemplateRunLogComplete)

	require.NoError(t, err)
	assert.Equal(t, []map[string]any{
		{"kind": "piece", "off": "0", "data": "done\n"},
		{"kind": "end", "state": "complete"},
	}, valkey.raw("runlog:{run-1}:plan-1"))
	ttl, _ := valkey.ttl("runlog:{run-1}:plan-1")
	assert.Equal(t, time.Minute, ttl)
}

func TestAppendEndThatCannotWriteTheEndLeavesTheExpiryAlone(t *testing.T) {
	// Shortening the expiry of a stream that never got its end would make
	// it vanish a minute later with readers still waiting for that end.
	ctx := context.Background()
	valkey := newValkey()
	valkey.add("runlog:{run-1}:plan-1", piece(0, "done\n"))
	valkey.failXAdd(errValkeyDown)

	err := logsink.AppendEnd(ctx, valkey, "runlog:{run-1}:plan-1", domain.TemplateRunLogComplete)

	require.ErrorIs(t, err, errValkeyDown)
	_, hasTTL := valkey.ttl("runlog:{run-1}:plan-1")
	assert.False(t, hasTTL)
}
