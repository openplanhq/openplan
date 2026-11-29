package logsink_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/logsink"
)

const flusherKey = "runlog:{run-1}:plan-1"

// spool is a run's spool file the way the command's writer leaves it: a file
// that only grows.
type spool struct {
	t    *testing.T
	path string
}

func newSpool(t *testing.T) spool {
	return spool{t: t, path: filepath.Join(t.TempDir(), "plan-1.log")}
}

func (s spool) write(data string) {
	s.t.Helper()
	file, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	require.NoError(s.t, err)
	_, err = file.WriteString(data)
	require.NoError(s.t, err)
	require.NoError(s.t, file.Close())
}

func TestFlushPublishesTheSpoolAsAPieceFromOffsetZero(t *testing.T) {
	valkey, spool := newValkey(), newSpool(t)
	spool.write("Plan: 1 to add\n")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)

	err := flusher.Flush(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []logsink.Entry{piece(0, "Plan: 1 to add\n")}, valkey.entries(t, flusherKey))
}

func TestFlushGivesANewStreamItsDayLongExpiry(t *testing.T) {
	// Without an expiry, a stream whose writer died before ending it would
	// stay in Valkey forever.
	valkey, spool := newValkey(), newSpool(t)
	spool.write("Plan: 1 to add\n")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)

	require.NoError(t, flusher.Flush(context.Background()))

	ttl, _ := valkey.ttl(flusherKey)
	assert.Equal(t, 24*time.Hour, ttl)
}

func TestFlushPublishesOnlyWhatTheSpoolGainedSinceTheLastPass(t *testing.T) {
	ctx := context.Background()
	valkey, spool := newValkey(), newSpool(t)
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	spool.write("first\n")
	require.NoError(t, flusher.Flush(ctx))
	spool.write("second\n")

	require.NoError(t, flusher.Flush(ctx))

	// "first\n" is 6 bytes, so the second piece starts at offset 6.
	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), piece(6, "second\n")}, valkey.entries(t, flusherKey))
}

func TestFlushOfAMissingSpoolPublishesNothing(t *testing.T) {
	// The command has not written yet: not an error, and no empty stream.
	valkey, spool := newValkey(), newSpool(t)
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)

	err := flusher.Flush(context.Background())

	require.NoError(t, err)
	assert.Empty(t, valkey.raw(flusherKey))
}

func TestFlushSplitsABurstIntoPiecesOfAtMostPieceSize(t *testing.T) {
	valkey, spool := newValkey(), newSpool(t)
	spool.write("0123456789")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.PieceSize = 4

	require.NoError(t, flusher.Flush(context.Background()))

	assert.Equal(t, []logsink.Entry{piece(0, "0123"), piece(4, "4567"), piece(8, "89")}, valkey.entries(t, flusherKey))
}

func TestFlushPastTheLimitPublishesTheLimitThenOneTruncatedEntry(t *testing.T) {
	valkey, spool := newValkey(), newSpool(t)
	spool.write("0123456789")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Limit, flusher.PieceSize = 8, 4

	require.NoError(t, flusher.Flush(context.Background()))

	assert.Equal(t, []logsink.Entry{piece(0, "0123"), piece(4, "4567"), {Kind: logsink.KindTruncated}}, valkey.entries(t, flusherKey))
}

func TestFlushAfterTheTruncatedEntryPublishesNothingMore(t *testing.T) {
	// Nothing may follow the truncated entry: a reader stops at it and reads
	// the rest from the uploaded log.
	ctx := context.Background()
	valkey, spool := newValkey(), newSpool(t)
	spool.write("0123456789")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Limit, flusher.PieceSize = 8, 4
	require.NoError(t, flusher.Flush(ctx))
	spool.write("more output\n")

	require.NoError(t, flusher.Flush(ctx))

	assert.Equal(t, []logsink.Entry{piece(0, "0123"), piece(4, "4567"), {Kind: logsink.KindTruncated}}, valkey.entries(t, flusherKey))
}

func TestFlushRetriesATruncatedEntryItFailedToAppend(t *testing.T) {
	// Without the marker a reader never learns the live log stopped short,
	// and waits for pieces that will never come.
	ctx := context.Background()
	valkey, spool := newValkey(), newSpool(t)
	spool.write("0123456789")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Limit, flusher.PieceSize = 8, 4
	valkey.failXAdd(nil, nil, errValkeyDown)
	require.ErrorIs(t, flusher.Flush(ctx), errValkeyDown)

	err := flusher.Flush(ctx)

	require.NoError(t, err)
	assert.Equal(t, []logsink.Entry{piece(0, "0123"), piece(4, "4567"), {Kind: logsink.KindTruncated}}, valkey.entries(t, flusherKey))
}

func TestFlushOfALogOfExactlyTheLimitPublishesItWholeWithNoTruncatedEntry(t *testing.T) {
	valkey, spool := newValkey(), newSpool(t)
	spool.write("01234567")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Limit, flusher.PieceSize = 8, 4

	require.NoError(t, flusher.Flush(context.Background()))

	assert.Equal(t, []logsink.Entry{piece(0, "0123"), piece(4, "4567")}, valkey.entries(t, flusherKey))
}

func TestFlushNeverEndsAPieceInsideAMultiByteRune(t *testing.T) {
	// A reader decodes each piece as text on its own. "abc€d" is the bytes
	// a b c E2 82 AC d: a 4-byte cut would end inside the euro sign, so the
	// first piece stops before it.
	valkey, spool := newValkey(), newSpool(t)
	spool.write("abc€d")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.PieceSize = 4

	require.NoError(t, flusher.Flush(context.Background()))

	assert.Equal(t, []logsink.Entry{piece(0, "abc"), piece(3, "€d")}, valkey.entries(t, flusherKey))
}

func TestFlushNeverEndsAPieceInsideAFourByteRune(t *testing.T) {
	// "a😀b" is a F0 9F 98 80 b: the first 4-byte cut ends three bytes into
	// the emoji, the widest incomplete tail UTF-8 has.
	valkey, spool := newValkey(), newSpool(t)
	spool.write("a😀b")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.PieceSize = 4

	require.NoError(t, flusher.Flush(context.Background()))

	assert.Equal(t, []logsink.Entry{piece(0, "a"), piece(1, "😀"), piece(5, "b")}, valkey.entries(t, flusherKey))
}

func TestFlushHoldsBackARuneTheSpoolHasOnlyHalfWritten(t *testing.T) {
	// The command wrote the first two bytes of "€" (E2 82 AC); the third
	// comes later and must join them in one piece.
	ctx := context.Background()
	valkey, spool := newValkey(), newSpool(t)
	spool.write("ab\xe2\x82")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	require.NoError(t, flusher.Flush(ctx))
	spool.write("\xac\n")

	require.NoError(t, flusher.Flush(ctx))

	assert.Equal(t, []logsink.Entry{piece(0, "ab"), piece(2, "€\n")}, valkey.entries(t, flusherKey))
}

func TestFlushThatFailsMidwayResumesFromTheFirstUnpublishedByte(t *testing.T) {
	// The second append fails: the next pass must publish from offset 4,
	// neither skipping "4567" nor repeating "0123".
	ctx := context.Background()
	valkey, spool := newValkey(), newSpool(t)
	spool.write("0123456789")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.PieceSize = 4
	valkey.failXAdd(nil, errValkeyDown)
	require.ErrorIs(t, flusher.Flush(ctx), errValkeyDown)

	err := flusher.Flush(ctx)

	require.NoError(t, err)
	assert.Equal(t, []logsink.Entry{piece(0, "0123"), piece(4, "4567"), piece(8, "89")}, valkey.entries(t, flusherKey))
}

func TestFlushRetriesAFailedExpiryEvenWithNoNewOutput(t *testing.T) {
	// The command may write nothing more, and a stream left without an
	// expiry outlives a writer that dies.
	ctx := context.Background()
	valkey, spool := newValkey(), newSpool(t)
	spool.write("Plan: 1 to add\n")
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	valkey.failExpireNX(errValkeyDown)
	require.ErrorIs(t, flusher.Flush(ctx), errValkeyDown)

	err := flusher.Flush(ctx)

	require.NoError(t, err)
	ttl, _ := valkey.ttl(flusherKey)
	assert.Equal(t, 24*time.Hour, ttl)
}

func TestStartPublishesOutputAsTheCommandWritesIt(t *testing.T) {
	valkey, spool := newValkey(), newSpool(t)
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Interval = 10 * time.Millisecond
	stop := flusher.Start(context.Background())
	defer stop()

	spool.write("Refreshing state...\n")

	assert.Eventually(t, func() bool {
		entries, err := valkey.parse(flusherKey)
		return err == nil && string(concatPieces(entries)) == "Refreshing state...\n"
	}, 5*time.Second, 5*time.Millisecond)
}

func TestStopPublishesEverythingWrittenBeforeItWasCalled(t *testing.T) {
	// stop is synchronous: RunTerraform calls it once the command exits and
	// relies on the last lines being in the stream when it returns. The
	// hour-long interval means only stop's own flush can publish them.
	valkey, spool := newValkey(), newSpool(t)
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Interval = time.Hour
	stop := flusher.Start(context.Background())
	spool.write("Error: invalid provider\n")

	stop()

	assert.Equal(t, []logsink.Entry{piece(0, "Error: invalid provider\n")}, valkey.entries(t, flusherKey))
}

func TestStopPublishesTheLastLinesOfACancelledCommand(t *testing.T) {
	// A cancelled command's last lines are the ones worth seeing, so the
	// final flush ignores the cancellation.
	valkey, spool := newValkey(), newSpool(t)
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Interval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	stop := flusher.Start(ctx)
	spool.write("Interrupt received.\n")
	cancel()

	stop()

	assert.Equal(t, "Interrupt received.\n", valkey.published(t, flusherKey))
}

func TestStopPublishesARuneTheCommandLeftUnfinished(t *testing.T) {
	// No more output is coming, so the half-written rune can never complete:
	// held back, it would be lost from the live view.
	valkey, spool := newValkey(), newSpool(t)
	flusher := logsink.NewFlusher(valkey, flusherKey, spool.path)
	flusher.Interval = time.Hour
	stop := flusher.Start(context.Background())
	spool.write("ab\xe2\x82")

	stop()

	assert.Equal(t, "ab\xe2\x82", valkey.published(t, flusherKey))
}
