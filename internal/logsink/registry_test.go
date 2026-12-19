package logsink_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/logsink"
)

const logKey = "runlog:{run-1}:plan-1"

// receiveDeadline bounds every wait on a subscriber's channel: a test that
// expects an entry or a close and gets neither fails instead of hanging.
const receiveDeadline = 5 * time.Second

var endComplete = logsink.Entry{Kind: logsink.KindEnd, State: domain.TemplateRunLogComplete}

// drain reads ch until it closes, returning the entries without their ids
// so tests compare content and order.
func drain(t *testing.T, ch <-chan logsink.Entry) []logsink.Entry {
	t.Helper()
	deadline := time.After(receiveDeadline)
	var got []logsink.Entry
	for {
		select {
		case entry, ok := <-ch:
			if !ok {
				return got
			}
			entry.ID = ""
			got = append(got, entry)
		case <-deadline:
			require.FailNow(t, "subscriber channel did not close", "received so far: %v", got)
		}
	}
}

// receive reads the next n entries from ch, without their ids.
func receive(t *testing.T, ch <-chan logsink.Entry, n int) []logsink.Entry {
	t.Helper()
	deadline := time.After(receiveDeadline)
	got := make([]logsink.Entry, 0, n)
	for len(got) < n {
		select {
		case entry, ok := <-ch:
			require.True(t, ok, "subscriber channel closed after %v", got)
			entry.ID = ""
			got = append(got, entry)
		case <-deadline:
			require.FailNow(t, "subscriber received too few entries", "received: %v", got)
		}
	}
	return got
}

func subscribe(t *testing.T, reg *logsink.Registry, key, afterID string) <-chan logsink.Entry {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ch, err := reg.Subscribe(ctx, key, afterID)
	require.NoError(t, err)
	return ch
}

// fillTailers subscribes to n distinct logs, each needing its own tailer.
func fillTailers(ctx context.Context, t *testing.T, reg *logsink.Registry, n int) {
	t.Helper()
	for i := range n {
		_, err := reg.Subscribe(ctx, fmt.Sprintf("runlog:{run-%d}:plan-1", i), "")
		require.NoError(t, err)
	}
}

// subscribeOnceASlotFrees subscribes to key, retrying while every tailer
// slot is taken: slots come back asynchronously, as each stopped tailer's
// read loop returns.
func subscribeOnceASlotFrees(ctx context.Context, t *testing.T, reg *logsink.Registry, key string) {
	t.Helper()
	deadline := time.After(receiveDeadline)
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	for {
		_, err := reg.Subscribe(ctx, key, "")
		if !errors.Is(err, logsink.ErrTooManyTailers) {
			require.NoError(t, err)
			return
		}
		select {
		case <-poll.C:
		case <-deadline:
			require.FailNow(t, "no tailer slot came back", "subscribing to %s", key)
		}
	}
}

// refillTailers subscribes to n distinct new logs as slots come back.
func refillTailers(ctx context.Context, t *testing.T, reg *logsink.Registry, n int) {
	t.Helper()
	for i := range n {
		subscribeOnceASlotFrees(ctx, t, reg, fmt.Sprintf("runlog:{refill-%d}:plan-1", i))
	}
}

// failSubscribes makes n subscribes to key whose backlog read fails.
func failSubscribes(t *testing.T, valkey *fakeValkey, reg *logsink.Registry, key string, n int) {
	t.Helper()
	failures := make([]error, n)
	for i := range failures {
		failures[i] = errValkeyDown
	}
	valkey.failXRange(failures...)
	for range n {
		_, err := reg.Subscribe(context.Background(), key, "")
		require.ErrorIs(t, err, errValkeyDown)
	}
}

// addPiecesReadBy appends n one-byte pieces to key one at a time, each
// received by reader before the next goes in, so reader never falls behind.
// It returns the pieces in order.
func addPiecesReadBy(t *testing.T, valkey *fakeValkey, key string, reader <-chan logsink.Entry, n int) []logsink.Entry {
	t.Helper()
	pieces := make([]logsink.Entry, n)
	for i := range pieces {
		pieces[i] = piece(int64(i), "x")
		valkey.add(key, pieces[i])
		require.Equal(t, pieces[i:i+1], receive(t, reader, 1))
	}
	return pieces
}

func TestSubscribeToAnEndedLogDeliversItWholeThenCloses(t *testing.T) {
	valkey := newValkey()
	valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, piece(6, "second\n"))
	valkey.add(logKey, endComplete)

	got := drain(t, subscribe(t, logsink.NewRegistry(valkey), logKey, ""))

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), piece(6, "second\n"), endComplete}, got)
}

func TestSubscribeAfterAnIDDeliversOnlyTheEntriesAfterIt(t *testing.T) {
	// A reconnecting client sends the last id it saw; repeating that entry
	// would duplicate its bytes on screen.
	valkey := newValkey()
	seen := valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, piece(6, "second\n"))
	valkey.add(logKey, endComplete)

	got := drain(t, subscribe(t, logsink.NewRegistry(valkey), logKey, seen))

	assert.Equal(t, []logsink.Entry{piece(6, "second\n"), endComplete}, got)
}

func TestSubscribeAfterTheEndEntryClosesAtOnce(t *testing.T) {
	// The client has seen the end, so nothing is left to send it (#714).
	valkey := newValkey()
	valkey.add(logKey, piece(0, "first\n"))
	end := valkey.add(logKey, endComplete)

	got := drain(t, subscribe(t, logsink.NewRegistry(valkey), logKey, end))

	assert.Empty(t, got)
}

func TestSubscribersAfterTheEndEntryHoldNoTailerSlots(t *testing.T) {
	// A tailer started for them would wait on entries that never come, and
	// keep its slot until the viewer left (#714).
	valkey := newValkey()
	reg := logsink.NewRegistry(valkey)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	for i := range logsink.MaxTailers {
		key := fmt.Sprintf("runlog:{ended-%d}:plan-1", i)
		end := valkey.add(key, endComplete)
		_, err := reg.Subscribe(ctx, key, end)
		require.NoError(t, err)
	}

	_, err := reg.Subscribe(ctx, "runlog:{run-new}:plan-1", "")

	assert.NoError(t, err)
}

func TestSubscribeAfterAnIDThatIsNotAStreamIDReplaysTheLog(t *testing.T) {
	valkey := newValkey()
	valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, endComplete)

	got := drain(t, subscribe(t, logsink.NewRegistry(valkey), logKey, "not-an-id"))

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), endComplete}, got)
}

func TestSubscriberStopsAtTheFirstEndOfTheBacklog(t *testing.T) {
	// A retried RecordTemplateRunLog can append a second end, which may say
	// something else: only the first counts.
	valkey := newValkey()
	valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, endComplete)
	valkey.add(logKey, logsink.Entry{Kind: logsink.KindEnd, State: domain.TemplateRunLogLost})

	got := drain(t, subscribe(t, logsink.NewRegistry(valkey), logKey, ""))

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), endComplete}, got)
}

func TestSubscriberReceivesLiveOutputInOrderUntilTheEnd(t *testing.T) {
	valkey := newValkey()
	ch := subscribe(t, logsink.NewRegistry(valkey), logKey, "")

	valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, piece(6, "second\n"))
	valkey.add(logKey, endComplete)

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), piece(6, "second\n"), endComplete}, drain(t, ch))
}

func TestLiveSubscriberStopsAtTheFirstEnd(t *testing.T) {
	valkey := newValkey()
	ch := subscribe(t, logsink.NewRegistry(valkey), logKey, "")

	valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, endComplete)
	valkey.add(logKey, logsink.Entry{Kind: logsink.KindEnd, State: domain.TemplateRunLogLost})

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), endComplete}, drain(t, ch))
}

func TestLiveSubscriberSkipsAnEntryItCannotParseAndCarriesOn(t *testing.T) {
	// Stopping on a bad entry would leave every reconnecting client stuck
	// on it.
	valkey := newValkey()
	ch := subscribe(t, logsink.NewRegistry(valkey), logKey, "")

	valkey.add(logKey, piece(0, "first\n"))
	valkey.addRaw(logKey, map[string]any{"kind": "chunk"})
	valkey.add(logKey, piece(6, "second\n"))
	valkey.add(logKey, endComplete)

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), piece(6, "second\n"), endComplete}, drain(t, ch))
}

func TestSubscriberJoiningALiveLogGetsEveryEntryOnceWithNoGap(t *testing.T) {
	// The joiner shares the first viewer's tailer. Held reads make the two
	// overlap: the joiner's backlog holds the first two pieces, and the
	// tailer, released, fans the same two out to it. They must reach it
	// once, and nothing after them may reach it by neither. The four ids,
	// 5-0 to 5-3, share a millisecond, as one flusher pass's pieces do, so
	// only their sequences tell which are new.
	valkey := newValkey()
	reg := logsink.NewRegistry(valkey)
	first := subscribe(t, reg, logKey, "")
	valkey.holdReads()
	valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, piece(6, "second\n"))
	joiner := subscribe(t, reg, logKey, "")
	valkey.releaseReads()

	valkey.add(logKey, piece(13, "third\n"))
	valkey.add(logKey, endComplete)

	want := []logsink.Entry{piece(0, "first\n"), piece(6, "second\n"), piece(13, "third\n"), endComplete}
	assert.Equal(t, want, drain(t, joiner))
	assert.Equal(t, want, drain(t, first))
}

func TestViewerJoiningAfterOneWithAFutureIDStillGetsLiveOutput(t *testing.T) {
	// The first viewer's id is past the stream's last entry (a hand-written
	// Last-Event-ID). The tailer they share must not wait for ids that far
	// ahead, or the second viewer would see nothing new.
	valkey := newValkey()
	valkey.add(logKey, piece(0, "first\n"))
	reg := logsink.NewRegistry(valkey)
	subscribe(t, reg, logKey, "999999-0")
	second := subscribe(t, reg, logKey, "")

	valkey.add(logKey, piece(6, "second\n"))
	valkey.add(logKey, endComplete)

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), piece(6, "second\n"), endComplete}, drain(t, second))
}

func TestSlowSubscriberIsDroppedWithoutAnEndOrAGap(t *testing.T) {
	// A viewer that stops reading is cut off rather than holding back the
	// others. It must get a gap-free prefix and no end, so its client
	// reconnects for the rest instead of believing the log is over.
	valkey := newValkey()
	reg := logsink.NewRegistry(valkey)
	slow := subscribe(t, reg, logKey, "")
	fast := subscribe(t, reg, logKey, "")
	// 100 entries is well past the 64 a subscriber may fall behind.
	want := addPiecesReadBy(t, valkey, logKey, fast, 100)
	valkey.add(logKey, endComplete)

	require.Equal(t, []logsink.Entry{endComplete}, drain(t, fast))
	got := drain(t, slow)

	require.NotEmpty(t, got)
	assert.Less(t, len(got), 100)
	assert.Equal(t, want[:len(got)], got)
}

func TestTailerReadErrorClosesTheChannelWithoutAnEnd(t *testing.T) {
	// No end tells the client to reconnect; an end would claim the log
	// finished.
	valkey := newValkey()
	valkey.failXRead(errValkeyDown)

	got := drain(t, subscribe(t, logsink.NewRegistry(valkey), logKey, ""))

	assert.Empty(t, got)
}

func TestSubscriberAfterATailerFailureReadsTheLogAfresh(t *testing.T) {
	valkey := newValkey()
	reg := logsink.NewRegistry(valkey)
	valkey.failXRead(errValkeyDown)
	drain(t, subscribe(t, reg, logKey, ""))
	valkey.add(logKey, piece(0, "first\n"))
	valkey.add(logKey, endComplete)

	got := drain(t, subscribe(t, reg, logKey, ""))

	assert.Equal(t, []logsink.Entry{piece(0, "first\n"), endComplete}, got)
}

func TestCancellingTheSubscriptionClosesItsChannel(t *testing.T) {
	valkey := newValkey()
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := logsink.NewRegistry(valkey).Subscribe(ctx, logKey, "")
	require.NoError(t, err)

	cancel()

	assert.Empty(t, drain(t, ch))
}

func TestSubscribeRefusesALogPastMaxTailers(t *testing.T) {
	reg := logsink.NewRegistry(newValkey())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	fillTailers(ctx, t, reg, logsink.MaxTailers)

	_, err := reg.Subscribe(ctx, "runlog:{run-new}:plan-1", "")

	assert.ErrorIs(t, err, logsink.ErrTooManyTailers)
}

func TestSubscribeToALogAlreadyTailedNeedsNoNewTailer(t *testing.T) {
	reg := logsink.NewRegistry(newValkey())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	fillTailers(ctx, t, reg, logsink.MaxTailers)

	_, err := reg.Subscribe(ctx, "runlog:{run-0}:plan-1", "")

	assert.NoError(t, err)
}

func TestTailerSlotsComeBackWhenTheirViewersLeave(t *testing.T) {
	reg := logsink.NewRegistry(newValkey())
	viewers, leave := context.WithCancel(context.Background())
	fillTailers(viewers, t, reg, logsink.MaxTailers)

	leave()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	subscribeOnceASlotFrees(ctx, t, reg, "runlog:{run-new}:plan-1")
}

func TestATailerSlotIsGivenBackOnlyOnce(t *testing.T) {
	// A slot given back twice, by teardown and by the read loop, would let
	// the registry run more than MaxTailers tailers, and connections.
	reg := logsink.NewRegistry(newValkey())
	viewers, leave := context.WithCancel(context.Background())
	fillTailers(viewers, t, reg, logsink.MaxTailers)
	leave()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	refillTailers(ctx, t, reg, logsink.MaxTailers)

	_, err := reg.Subscribe(ctx, "runlog:{run-new}:plan-1", "")

	assert.ErrorIs(t, err, logsink.ErrTooManyTailers)
}

func TestFailedSubscribesGiveTheirTailerSlotBack(t *testing.T) {
	// A backlog read that fails must not leak its slot: MaxTailers failures
	// would otherwise shut live logs off on this replica for good.
	valkey := newValkey()
	reg := logsink.NewRegistry(valkey)
	failSubscribes(t, valkey, reg, logKey, logsink.MaxTailers)

	_, err := reg.Subscribe(context.Background(), "runlog:{run-new}:plan-1", "")

	assert.NoError(t, err)
}

func TestEntryReadsTheEntryAtAnID(t *testing.T) {
	valkey := newValkey()
	valkey.add(logKey, piece(0, "first\n"))
	id := valkey.add(logKey, piece(6, "second\n"))

	entry, found, err := logsink.NewRegistry(valkey).Entry(context.Background(), logKey, id)

	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, logsink.Entry{ID: id, Kind: logsink.KindPiece, Offset: 6, Data: []byte("second\n")}, entry)
}

func TestEntryOfAnIDTheStreamNoLongerHasIsNotFound(t *testing.T) {
	valkey := newValkey()
	valkey.add(logKey, piece(0, "first\n"))

	_, found, err := logsink.NewRegistry(valkey).Entry(context.Background(), logKey, "999999-0")

	require.NoError(t, err)
	assert.False(t, found)
}

func TestEntryOfAnIDThatIsNotAStreamIDIsNotFound(t *testing.T) {
	_, found, err := logsink.NewRegistry(newValkey()).Entry(context.Background(), logKey, "not-an-id")

	require.NoError(t, err)
	assert.False(t, found)
}

func TestEntryThatCannotBeParsedIsNotFound(t *testing.T) {
	// The reader holds nothing it can be told about, so it starts over.
	valkey := newValkey()
	id := valkey.addRaw(logKey, map[string]any{"kind": "piece", "off": "-5", "data": "x"})

	_, found, err := logsink.NewRegistry(valkey).Entry(context.Background(), logKey, id)

	require.NoError(t, err)
	assert.False(t, found)
}

func TestEntryReportsAReadFailure(t *testing.T) {
	valkey := newValkey()
	valkey.failXRange(errValkeyDown)

	_, _, err := logsink.NewRegistry(valkey).Entry(context.Background(), logKey, "1-0")

	assert.ErrorIs(t, err, errValkeyDown)
}

func TestLogPublishedByTheFlusherReachesASubscriberByteForByte(t *testing.T) {
	// End to end through both binaries' halves of the format: the executor's
	// flusher and AppendEnd write, the api's registry reads. Small pieces
	// and a multi-byte rune put several cuts through the content.
	ctx := context.Background()
	valkey, spool := newValkey(), newSpool(t)
	ch := subscribe(t, logsink.NewRegistry(valkey), logKey, "")
	flusher := logsink.NewFlusher(valkey, logKey, spool.path)
	flusher.PieceSize, flusher.Interval = 5, time.Hour
	stop := flusher.Start(ctx)
	spool.write("Plan: 1 to add, 0 to change.\n")
	spool.write("aws_s3_bucket.lögs: Creating...\n")
	stop()
	require.NoError(t, logsink.AppendEnd(ctx, valkey, logKey, domain.TemplateRunLogComplete))

	got := drain(t, ch)

	require.NotEmpty(t, got)
	assert.Equal(t, endComplete, got[len(got)-1])
	assert.Equal(t, "Plan: 1 to add, 0 to change.\naws_s3_bucket.lögs: Creating...\n", string(concatPieces(got)))
}
