package queue_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/logging"
	"github.com/vishu42/openplan/internal/queue"
)

// waitFor bounds how long a test waits for work running on other goroutines.
// It is a failure deadline, never a pause: every wait polls an outcome.
const waitFor = 5 * time.Second

// handler is a Handler whose delivery each test scripts.
type handler struct {
	kind    queue.Kind
	key     func(json.RawMessage) (string, error)
	deliver func(context.Context, queue.Item) ([]queue.Request, error)
}

func (h handler) Spec() queue.Spec {
	return queue.Spec{Kind: h.kind, Mode: queue.ModeJob, Key: h.key}
}

func (h handler) Deliver(ctx context.Context, item queue.Item) ([]queue.Request, error) {
	return h.deliver(ctx, item)
}

func handlerFor(kind queue.Kind, deliver func(context.Context, queue.Item) ([]queue.Request, error)) handler {
	return handler{kind: kind, key: keyFromPayload, deliver: deliver}
}

// timedHandler is a handler that overrides the backoff cap through Timings.
type timedHandler struct {
	handler
	maxBackoff time.Duration
}

func (h timedHandler) MaxBackoff() time.Duration { return h.maxBackoff }

func succeed(context.Context, queue.Item) ([]queue.Request, error) { return nil, nil }

func failWith(err error) func(context.Context, queue.Item) ([]queue.Request, error) {
	return func(context.Context, queue.Item) ([]queue.Request, error) { return nil, err }
}

func followUp(requests ...queue.Request) func(context.Context, queue.Item) ([]queue.Request, error) {
	return func(context.Context, queue.Item) ([]queue.Request, error) { return requests, nil }
}

type claim struct {
	Lease time.Duration
	Limit int
	Kinds []queue.Kind
}

type completion struct {
	ID       int64
	Revision int64
}

type rescheduling struct {
	ID      int64
	Delay   time.Duration
	LastErr string
}

// backend is an in-memory Backend. Claim hands out one scripted batch per
// call and then nothing; settling a row is only recorded. Like the real store,
// settling fails on a done context, so a test sees which context the
// controller settles on.
type backend struct {
	mu          sync.Mutex
	batches     [][]queue.Item
	claimErr    error
	superseded  bool // Complete reports that a newer intent arrived
	completeErr error
	// claimed runs on every Claim, so a Run test can move a fake clock on
	// as each batch is taken. drained runs when Claim finds no batch left,
	// so a Run test can stop the loop at the moment the backlog is empty.
	claimed func()
	drained func()

	claims      []claim
	completions []completion
	reschedules []rescheduling
	prunes      []time.Duration
}

func (b *backend) Claim(_ context.Context, lease time.Duration, limit int, kinds []queue.Kind) ([]queue.Item, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.claims = append(b.claims, claim{Lease: lease, Limit: limit, Kinds: kinds})
	if b.claimed != nil {
		b.claimed()
	}
	if b.claimErr != nil {
		return nil, b.claimErr
	}
	if len(b.batches) == 0 {
		if b.drained != nil {
			b.drained()
		}
		return nil, nil
	}
	batch := b.batches[0]
	b.batches = b.batches[1:]
	return batch, nil
}

func (b *backend) Complete(ctx context.Context, id, revision int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if b.completeErr != nil {
		return false, b.completeErr
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.completions = append(b.completions, completion{ID: id, Revision: revision})
	return !b.superseded, nil
}

func (b *backend) Reschedule(ctx context.Context, id int64, delay time.Duration, lastErr string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reschedules = append(b.reschedules, rescheduling{ID: id, Delay: delay, LastErr: lastErr})
	return nil
}

func (b *backend) Prune(_ context.Context, olderThan time.Duration) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prunes = append(b.prunes, olderThan)
	return 0, nil
}

func (b *backend) claimCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.claims)
}

func (b *backend) completedIDs() []int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := make([]int64, 0, len(b.completions))
	for _, completion := range b.completions {
		ids = append(ids, completion.ID)
	}
	return ids
}

// enqueuer records follow-up work, or fails with err.
type enqueuer struct {
	mu       sync.Mutex
	err      error
	requests []queue.Request
}

func (e *enqueuer) Enqueue(_ context.Context, requests ...queue.Request) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return e.err
	}
	e.requests = append(e.requests, requests...)
	return nil
}

func newController(t *testing.T, b *backend, e queue.Enqueuer, options queue.Options, handlers ...queue.Handler) *queue.Controller {
	t.Helper()
	registry, err := queue.NewRegistry(handlers...)
	require.NoError(t, err)
	return queue.NewController(b, registry, e, options)
}

// noJitter and mostJitter stand in for math/rand's Int63n, which draws from
// [0, n): one always draws the smallest jitter, none, and the other the
// largest, n-1. Between them they pin both ends of a jittered range exactly.
func noJitter(int64) int64     { return 0 }
func mostJitter(n int64) int64 { return n - 1 }

func item(id int64, kind queue.Kind) queue.Item {
	return queue.Item{ID: id, Kind: kind, Key: "stack/network", Payload: json.RawMessage(`{"name":"network"}`), Revision: 1, Attempts: 1}
}

// itemTimeout dispatches one item to a handler that reads its deadline and
// returns the range the controller's item timeout must lie in. The deadline
// was set between the two clock reads around DispatchOnce, so the timeout is
// at least deadline-after and at most deadline-before; neither bound depends
// on how long the dispatch took.
func itemTimeout(t *testing.T, options queue.Options) (lowest, highest time.Duration) {
	t.Helper()
	var deadline time.Time
	read := func(ctx context.Context, _ queue.Item) ([]queue.Request, error) {
		deadline, _ = ctx.Deadline()
		return nil, nil
	}
	b := &backend{batches: [][]queue.Item{{item(1, "stack.apply")}}}
	controller := newController(t, b, nil, options, handlerFor("stack.apply", read))

	before := time.Now()
	_, err := controller.DispatchOnce(context.Background())
	after := time.Now()

	require.NoError(t, err)
	require.False(t, deadline.IsZero(), "delivery ran without a deadline")
	return deadline.Sub(after), deadline.Sub(before)
}

func TestDispatchOnceCompletesADeliveredItemAtItsRevision(t *testing.T) {
	// Complete carries the revision the worker delivered, which is how the
	// store notices a newer intent that arrived in flight.
	delivered := item(7, "stack.apply")
	delivered.Revision = 3
	b := &backend{batches: [][]queue.Item{{delivered}}}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []completion{{ID: 7, Revision: 3}}, b.completions)
	assert.Empty(t, b.reschedules)
}

func TestDispatchOnceReturnsHowManyItemsItHandled(t *testing.T) {
	b := &backend{batches: [][]queue.Item{{item(1, "stack.apply"), item(2, "stack.apply"), item(3, "stack.apply")}}}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", succeed))

	handled, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 3, handled)
}

func TestDispatchOnceDeliversEveryClaimedItemExactlyOnce(t *testing.T) {
	// Five items over two workers: the pool must neither drop nor repeat an
	// item when the batch does not divide evenly.
	b := &backend{batches: [][]queue.Item{{
		item(1, "stack.apply"), item(2, "stack.apply"), item(3, "stack.apply"), item(4, "stack.apply"), item(5, "stack.apply"),
	}}}
	controller := newController(t, b, nil, queue.Options{Workers: 2, BatchSize: 5}, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{1, 2, 3, 4, 5}, b.completedIDs())
}

func TestDispatchOnceRunsAsManyDeliveriesAtOnceAsThereAreWorkers(t *testing.T) {
	// Each delivery waits until all three are in flight together, which only
	// happens if three workers run them in parallel. A pool that ran fewer
	// would hold the first delivery until its context expired and fail it.
	const workers = 3
	var arrived sync.WaitGroup
	arrived.Add(workers)
	allInFlight := make(chan struct{})
	go func() {
		arrived.Wait()
		close(allInFlight)
	}()
	waitForTheOthers := func(ctx context.Context, _ queue.Item) ([]queue.Request, error) {
		arrived.Done()
		select {
		case <-allInFlight:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	b := &backend{batches: [][]queue.Item{{item(1, "stack.apply"), item(2, "stack.apply"), item(3, "stack.apply")}}}
	controller := newController(t, b, nil, queue.Options{Workers: workers}, handlerFor("stack.apply", waitForTheOthers))
	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()

	_, err := controller.DispatchOnce(ctx)

	require.NoError(t, err)
	assert.ElementsMatch(t, []int64{1, 2, 3}, b.completedIDs())
	assert.Empty(t, b.reschedules)
}

func TestDispatchOnceReturnsAFailedClaimsError(t *testing.T) {
	claimErr := errors.New("database unavailable")
	b := &backend{claimErr: claimErr}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", succeed))

	handled, err := controller.DispatchOnce(context.Background())

	assert.ErrorIs(t, err, claimErr)
	assert.Zero(t, handled)
}

func TestDispatchOnceWithNothingToClaimHandlesNothing(t *testing.T) {
	b := &backend{}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", succeed))

	handled, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Zero(t, handled)
}

func TestClaimLeasesForTheDefaultThirtySecondsAndOneBatchPerWorker(t *testing.T) {
	// BatchSize defaults to Workers so no claimed row waits out a lease it
	// never used.
	b := &backend{}
	controller := newController(t, b, nil, queue.Options{Workers: 3}, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []claim{{Lease: 30 * time.Second, Limit: 3}}, b.claims)
}

func TestClaimIsRestrictedToTheConfiguredKinds(t *testing.T) {
	// A hot kind can be sharded onto its own controller only if each
	// controller claims just its own kinds.
	b := &backend{}
	options := queue.Options{Lease: time.Minute, BatchSize: 8, Workers: 2, Kinds: []queue.Kind{"stack.apply"}}
	controller := newController(t, b, nil, options, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []claim{{Lease: time.Minute, Limit: 8, Kinds: []queue.Kind{"stack.apply"}}}, b.claims)
}

func TestFailedDeliveryIsRescheduledWithItsError(t *testing.T) {
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", failWith(errors.New("target unavailable"))))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err, "a per-item failure must not surface as a dispatch error")
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, int64(7), b.reschedules[0].ID)
	assert.Equal(t, "target unavailable", b.reschedules[0].LastErr)
	assert.Empty(t, b.completions)
}

func TestPanickingHandlerIsRescheduledInsteadOfCrashingTheProcess(t *testing.T) {
	// A handler is another package's code; its panic must cost one retry,
	// not the worker process.
	panics := func(context.Context, queue.Item) ([]queue.Request, error) { panic("nil map write") }
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", panics))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, "handler panicked: nil map write", b.reschedules[0].LastErr)
	assert.Empty(t, b.completions)
}

// docs/operations.md, "Logs": a line about a queue item names it, one its
// handler logs too, and its key names what the item acts on.
func TestLineTheHandlerLogsNamesItsItem(t *testing.T) {
	var logs bytes.Buffer
	logger := logging.New(&logs, logging.Options{JSON: true})
	logsALine := func(ctx context.Context, _ queue.Item) ([]queue.Request, error) {
		logger.InfoContext(ctx, "starting workflow")
		return nil, nil
	}
	delivered := item(7, "stack.apply")
	delivered.TenantID = "tenant-1"
	b := &backend{batches: [][]queue.Item{{delivered}}}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", logsALine))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	var line map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &line))
	// JSON numbers decode as float64.
	assert.Subset(t, line, map[string]any{"queue_kind": "stack.apply", "queue_item_id": float64(7), "queue_key": "stack/network", "tenant_id": "tenant-1"})
}

func TestDeliveryThatRunsPastItsTimeoutIsRescheduledWithWhy(t *testing.T) {
	// The handler is cancelled at ItemTimeout, but the row is settled on the
	// outer context, which is still live, so the timeout is recorded rather
	// than lost with the cancelled one.
	untilCancelled := func(ctx context.Context, _ queue.Item) ([]queue.Request, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}}
	controller := newController(t, b, nil, queue.Options{ItemTimeout: time.Millisecond}, handlerFor("stack.apply", untilCancelled))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, "context deadline exceeded", b.reschedules[0].LastErr)
}

func TestItemOfAnUnregisteredKindIsRescheduledNotDropped(t *testing.T) {
	// During a rolling deploy a producer can enqueue a kind this worker does
	// not know yet; completing or dropping the row would lose that work.
	b := &backend{batches: [][]queue.Item{{item(7, "stack.import")}}}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, int64(7), b.reschedules[0].ID)
	assert.Equal(t, "no handler registered for kind stack.import", b.reschedules[0].LastErr)
	assert.Empty(t, b.completions)
}

func TestItemOfAnUnregisteredKindBacksOffToTheFiveMinuteDefaultCap(t *testing.T) {
	// The kind stays unknown until this worker is upgraded, so retrying it
	// faster than the default cap would only spin. Attempt 40 puts the
	// uncapped delay far past 5m, so the cap is exact; the controller's own
	// 10s MaxBackoff is for kinds it can deliver, not this one.
	unknown := item(7, "stack.import")
	unknown.Attempts = 40
	b := &backend{batches: [][]queue.Item{{unknown}}}
	controller := newController(t, b, nil, queue.Options{MaxBackoff: 10 * time.Second}, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, 5*time.Minute, b.reschedules[0].Delay)
}

func TestSupersededItemIsRescheduledToRunAgainImmediately(t *testing.T) {
	// Complete reporting false means a newer intent coalesced onto the row in
	// flight, so it runs again at once, with no delay and no error recorded.
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}, superseded: true}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []rescheduling{{ID: 7, Delay: 0, LastErr: ""}}, b.reschedules)
}

func TestFailedCompleteLeavesTheRowToItsLease(t *testing.T) {
	// The store could not settle the row, so the worker cannot know its
	// state; the lease expiring is what makes it claimable again.
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}, completeErr: errors.New("connection reset")}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Empty(t, b.reschedules)
}

func TestFollowUpWorkIsEnqueuedAndTheItemCompleted(t *testing.T) {
	next := queue.Request{Kind: "stack.notify", Payload: json.RawMessage(`{"name":"network"}`)}
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}}
	e := &enqueuer{}
	controller := newController(t, b, e, queue.Options{}, handlerFor("stack.apply", followUp(next)), handlerFor("stack.notify", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	assert.Equal(t, []queue.Request{next}, e.requests)
	assert.Equal(t, []int64{7}, b.completedIDs())
}

func TestFollowUpWorkThatCannotBeEnqueuedRetriesTheItem(t *testing.T) {
	// Completing the item without its follow-up would lose the chain; the
	// item is retried so the follow-up is enqueued again.
	next := queue.Request{Kind: "stack.notify", Payload: json.RawMessage(`{"name":"network"}`)}
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}}
	e := &enqueuer{err: errors.New("enqueue failed")}
	controller := newController(t, b, e, queue.Options{}, handlerFor("stack.apply", followUp(next)), handlerFor("stack.notify", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, "enqueue failed", b.reschedules[0].LastErr)
	assert.Empty(t, b.completions)
}

func TestFollowUpWorkWithoutAnEnqueuerRetriesTheItem(t *testing.T) {
	next := queue.Request{Kind: "stack.notify", Payload: json.RawMessage(`{"name":"network"}`)}
	b := &backend{batches: [][]queue.Item{{item(7, "stack.apply")}}}
	controller := newController(t, b, nil, queue.Options{}, handlerFor("stack.apply", followUp(next)), handlerFor("stack.notify", succeed))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, "no enqueuer configured for follow-up work", b.reschedules[0].LastErr)
	assert.Empty(t, b.completions)
}

// retryDelay fails one item on its given attempt, with a 100ms base backoff
// and jitter drawn from int63n, and returns the delay it was rescheduled with.
func retryDelay(t *testing.T, attempts int, int63n func(int64) int64) time.Duration {
	t.Helper()
	failing := item(7, "stack.apply")
	failing.Attempts = attempts
	b := &backend{batches: [][]queue.Item{{failing}}}
	controller := newController(t, b, nil, queue.Options{BaseBackoff: 100 * time.Millisecond, MaxBackoff: time.Hour},
		handlerFor("stack.apply", failWith(errors.New("target unavailable"))))
	queue.SetRandom(controller, int63n)

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	return b.reschedules[0].Delay
}

func TestFirstRetryWaitsTheBaseBackoff(t *testing.T) {
	// Attempt 1: 100ms × 2^0 = 100ms.
	assert.Equal(t, 100*time.Millisecond, retryDelay(t, 1, noJitter))
}

func TestBackoffDoublesWithEachAttempt(t *testing.T) {
	// Attempt 4: 100ms × 2^3 = 800ms.
	assert.Equal(t, 800*time.Millisecond, retryDelay(t, 4, noJitter))
}

func TestItemWithNoRecordedAttemptBacksOffLikeAFirstAttempt(t *testing.T) {
	// Attempts 0 is treated as 1: 100ms, never half the base.
	assert.Equal(t, 100*time.Millisecond, retryDelay(t, 0, noJitter))
}

func TestRetryJitterAddsAtMostAQuarterOfTheDelay(t *testing.T) {
	// Attempt 4's 800ms delay draws its jitter from [0, 200ms], so the
	// largest draw adds 200ms: 1s. Spreading the retries of every item stuck
	// behind one outage is what the jitter is for, and a quarter is its cap.
	assert.Equal(t, time.Second, retryDelay(t, 4, mostJitter))
}

func TestBackoffNeverExceedsMaxBackoff(t *testing.T) {
	// Attempt 40: 1s × 2^32 (the exponent is capped at 32) is far past the
	// 10s cap, so the delay is the cap exactly, jitter included.
	failing := item(7, "stack.apply")
	failing.Attempts = 40
	b := &backend{batches: [][]queue.Item{{failing}}}
	controller := newController(t, b, nil, queue.Options{MaxBackoff: 10 * time.Second},
		handlerFor("stack.apply", failWith(errors.New("target unavailable"))))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, 10*time.Second, b.reschedules[0].Delay)
}

func TestBackoffCapHoldsWhereTheUncappedDelayWouldOverflow(t *testing.T) {
	// Attempt 40 with a 2s base: 2s × 2^32 ≈ 8.59e18ns still fits an int64
	// (max ≈ 9.22e18), but adding up to a quarter of it as jitter would wrap
	// negative. Capping the delay before the jitter is what keeps it at 10s.
	failing := item(7, "stack.apply")
	failing.Attempts = 40
	b := &backend{batches: [][]queue.Item{{failing}}}
	controller := newController(t, b, nil, queue.Options{BaseBackoff: 2 * time.Second, MaxBackoff: 10 * time.Second},
		handlerFor("stack.apply", failWith(errors.New("target unavailable"))))

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, 10*time.Second, b.reschedules[0].Delay)
}

func TestHandlerTimingsOverrideTheBackoffCap(t *testing.T) {
	failing := item(7, "stack.apply")
	failing.Attempts = 40
	b := &backend{batches: [][]queue.Item{{failing}}}
	timed := timedHandler{handler: handlerFor("stack.apply", failWith(errors.New("target unavailable"))), maxBackoff: 3 * time.Second}
	controller := newController(t, b, nil, queue.Options{MaxBackoff: time.Hour}, timed)

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, 3*time.Second, b.reschedules[0].Delay)
}

func TestHandlerTimingsOfZeroKeepTheControllersCap(t *testing.T) {
	failing := item(7, "stack.apply")
	failing.Attempts = 40
	b := &backend{batches: [][]queue.Item{{failing}}}
	timed := timedHandler{handler: handlerFor("stack.apply", failWith(errors.New("target unavailable"))), maxBackoff: 0}
	controller := newController(t, b, nil, queue.Options{MaxBackoff: 10 * time.Second}, timed)

	_, err := controller.DispatchOnce(context.Background())

	require.NoError(t, err)
	require.Len(t, b.reschedules, 1)
	assert.Equal(t, 10*time.Second, b.reschedules[0].Delay)
}

// The item timeout tests check the invariant on Options:
// ItemTimeout × ceil(BatchSize / Workers) < Lease, with a sixth of the lease
// held back for dispatch, settling and clock skew.

func TestDefaultItemTimeoutLeavesASixthOfTheLeaseSpare(t *testing.T) {
	// Defaults: 30s lease, 4 workers, batch of 4, so one round:
	// (30s - 30s/6) / 1 = 25s.
	lowest, highest := itemTimeout(t, queue.Options{})

	assert.LessOrEqual(t, lowest, 25*time.Second)
	assert.GreaterOrEqual(t, highest, 25*time.Second)
}

// The next four share one configuration: a 60s lease and a batch of 8 on 2
// workers, which is 4 rounds. The safe timeout is (60s - 60s/6) / 4 =
// 50s / 4 = 12.5s, so 4 rounds take at most 50s and leave 10s of the lease
// spare.

func TestItemTimeoutJustInsideTheSafetyMarginIsKept(t *testing.T) {
	// 12s × 4 rounds = 48s, inside the 50s that may be spent.
	lowest, highest := itemTimeout(t, queue.Options{Lease: time.Minute, BatchSize: 8, Workers: 2, ItemTimeout: 12 * time.Second})

	assert.LessOrEqual(t, lowest, 12*time.Second)
	assert.GreaterOrEqual(t, highest, 12*time.Second)
}

func TestItemTimeoutThatEatsIntoTheSafetyMarginIsClamped(t *testing.T) {
	// 14s × 4 rounds = 56s: inside the 60s lease, but past the 50s that
	// leaves room for dispatch, settling and clock skew. Clamped to 12.5s.
	lowest, highest := itemTimeout(t, queue.Options{Lease: time.Minute, BatchSize: 8, Workers: 2, ItemTimeout: 14 * time.Second})

	assert.LessOrEqual(t, lowest, 12500*time.Millisecond)
	assert.GreaterOrEqual(t, highest, 12500*time.Millisecond)
}

func TestItemTimeoutShorterThanTheLeaseButLongerOverTheBatchIsClamped(t *testing.T) {
	// 20s is a third of the lease, but 4 rounds × 20s = 80s outlive it.
	// Clamped to 12.5s.
	lowest, highest := itemTimeout(t, queue.Options{Lease: time.Minute, BatchSize: 8, Workers: 2, ItemTimeout: 20 * time.Second})

	assert.LessOrEqual(t, lowest, 12500*time.Millisecond)
	assert.GreaterOrEqual(t, highest, 12500*time.Millisecond)
}

func TestItemTimeoutCountsAPartialLastRoundAsARound(t *testing.T) {
	// A batch of 5 on 2 workers takes 3 rounds, not 2:
	// (60s - 10s) / 3 = 16.666666666s (integer nanoseconds). 20s is kept by a
	// 2-round count (safe 25s) and clamped by the 3-round one.
	lowest, highest := itemTimeout(t, queue.Options{Lease: time.Minute, BatchSize: 5, Workers: 2, ItemTimeout: 20 * time.Second})

	assert.LessOrEqual(t, lowest, 16666666666*time.Nanosecond)
	assert.GreaterOrEqual(t, highest, 16666666666*time.Nanosecond)
}

func TestRunDrainsABacklogWithoutWaitingForThePollInterval(t *testing.T) {
	// With an hour-long poll interval, Run only gets through three batches in
	// time if it claims again straight after each non-empty one. The backend
	// stops the loop once the backlog is empty.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &backend{
		batches: [][]queue.Item{{item(1, "stack.apply")}, {item(2, "stack.apply")}, {item(3, "stack.apply")}},
		drained: cancel,
	}
	controller := newController(t, b, nil, queue.Options{PollInterval: time.Hour}, handlerFor("stack.apply", succeed))
	stopped := make(chan struct{})

	go func() {
		controller.Run(ctx)
		close(stopped)
	}()

	require.Eventually(t, func() bool {
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	}, waitFor, time.Millisecond)
	assert.Equal(t, []int64{1, 2, 3}, b.completedIDs())
}

func TestIdleRunWaitsThePollIntervalPlusAtMostATenth(t *testing.T) {
	// A 1s interval draws its jitter from [0, 100ms), so the largest draw
	// waits 1.1s less 1ns. The fake timer stops Run at its first wait.
	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()
	controller := newController(t, &backend{}, nil, queue.Options{PollInterval: time.Second}, handlerFor("stack.apply", succeed))
	queue.SetRandom(controller, mostJitter)
	var waits []time.Duration
	queue.SetTimer(controller, func(wait time.Duration) <-chan time.Time {
		waits = append(waits, wait)
		cancel()
		return nil
	})

	controller.Run(ctx)

	assert.Equal(t, []time.Duration{1100*time.Millisecond - time.Nanosecond}, waits)
}

func TestRunPrunesOncePerPruneIntervalEvenUnderABacklog(t *testing.T) {
	// Each claim moves the fake clock on six minutes and the backlog never
	// lets Run idle, so it checks at 0, 6, 12 and 18 minutes. The interval
	// is 10 minutes plus at most a tenth, so the check at 12 prunes and the
	// next prune is due at 22 at the earliest, after the backlog has run out.
	// Pruning on every pass would prune four times, and a backlog starving
	// it, never.
	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	b := &backend{
		batches: [][]queue.Item{{item(1, "stack.apply")}, {item(2, "stack.apply")}, {item(3, "stack.apply")}},
		claimed: func() { clock = clock.Add(6 * time.Minute) },
		drained: cancel,
	}
	options := queue.Options{PollInterval: time.Hour, PruneInterval: 10 * time.Minute, PruneAfter: 2 * time.Hour}
	controller := newController(t, b, nil, options, handlerFor("stack.apply", succeed))
	queue.SetClock(controller, func() time.Time { return clock })

	controller.Run(ctx)

	assert.Equal(t, []time.Duration{2 * time.Hour}, b.prunes)
}

func TestRunReturnsWhenItsContextIsCancelledWhileIdle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b := &backend{}
	controller := newController(t, b, nil, queue.Options{PollInterval: time.Hour}, handlerFor("stack.apply", succeed))
	stopped := make(chan struct{})
	go func() {
		controller.Run(ctx)
		close(stopped)
	}()
	require.Eventually(t, func() bool { return b.claimCount() > 0 }, waitFor, time.Millisecond)

	cancel()

	require.Eventually(t, func() bool {
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	}, waitFor, time.Millisecond)
}
