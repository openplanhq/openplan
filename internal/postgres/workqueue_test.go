package postgres_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
	"github.com/vishu42/openplan/internal/queue"
)

// The work queue's timing is the database's clock, so leases are arranged as
// already over (a zero lease, a zero delay) or as far from over (an hour),
// never by waiting.

const hour = time.Hour

func enqueue(f fixture, kind queue.Kind, payload string) {
	f.t.Helper()
	require.NoError(f.t, f.store.Enqueue(f.t.Context(), queue.Request{
		Kind: kind, Payload: json.RawMessage(payload), ActorSubject: "user-1", TenantID: string(tenantA),
	}))
}

func claimOne(f fixture, lease time.Duration) queue.Item {
	f.t.Helper()
	items, err := f.store.Claim(f.t.Context(), lease, 10, nil)
	require.NoError(f.t, err)
	require.Len(f.t, items, 1)
	return items[0]
}

func TestEnqueueingAReconcileAgainCoalescesOntoTheNewestPayload(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1", "role": "viewer"}`)

	enqueue(f, keyedKind, `{"key": "stack-1", "role": "owner"}`)

	// One row, its revision bumped once, holding the second payload.
	assert.Equal(t, 1, f.count(`select count(*) from work_queue
		where revision = 2 and payload = '{"key": "stack-1", "role": "owner"}'::jsonb`))
	assert.Equal(t, 1, f.count(`select count(*) from work_queue`))
}

func TestEnqueueingAJobAgainKeepsTheFirst(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, jobKind, `{"key": "export-1", "attempt": "first"}`)

	enqueue(f, jobKind, `{"key": "export-1", "attempt": "second"}`)

	assert.Equal(t, 1, f.count(`select count(*) from work_queue
		where revision = 1 and payload = '{"key": "export-1", "attempt": "first"}'::jsonb`))
	assert.Equal(t, 1, f.count(`select count(*) from work_queue`))
}

func TestEnqueueingWithADelayHoldsTheItemBack(t *testing.T) {
	t.Parallel()
	for name, kind := range map[string]queue.Kind{"reconcile": keyedKind, "job": jobKind} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := queueStore(t)

			require.NoError(t, f.store.Enqueue(t.Context(), queue.Request{Kind: kind, Payload: json.RawMessage(`{"key": "sync-1"}`), Delay: hour}))

			items, err := f.store.Claim(t.Context(), hour, 10, nil)
			require.NoError(t, err)
			assert.Empty(t, items)
		})
	}
}

func TestEnqueueingWithoutQueueSpecsIsRefused(t *testing.T) {
	t.Parallel()
	pool := postgrestest.MigratedPool(t)
	store := postgres.NewStore(pool)

	err := store.Enqueue(t.Context(), queue.Request{Kind: keyedKind, Payload: json.RawMessage(`{"key": "stack-1"}`)})

	assert.Error(t, err)
}

func TestClaimingLeasesAnItemSoASecondClaimGetsNothing(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1"}`)
	claimOne(f, hour)

	items, err := f.store.Claim(t.Context(), hour, 10, nil)
	require.NoError(t, err)

	assert.Empty(t, items)
}

func TestClaimingAfterTheLeaseRanOutClaimsTheItemAgain(t *testing.T) {
	t.Parallel()
	// The first worker died holding a lease that has run out.
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1"}`)
	claimOne(f, 0)

	item := claimOne(f, hour)

	assert.Equal(t, 2, item.Attempts)
}

func TestClaimingOnlySomeKindsLeavesTheOthers(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1"}`)
	enqueue(f, jobKind, `{"key": "export-1"}`)

	items, err := f.store.Claim(t.Context(), hour, 10, []queue.Kind{jobKind})
	require.NoError(t, err)

	require.Len(t, items, 1)
	assert.Equal(t, jobKind, items[0].Kind)
}

func TestCompletingAnItemAtItsRevisionDeliversIt(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1"}`)
	item := claimOne(f, 0)

	completed, err := f.store.Complete(t.Context(), item.ID, item.Revision)
	require.NoError(t, err)

	assert.True(t, completed)
	assert.Equal(t, 1, f.count(`select count(*) from work_queue where processed_at is not null`))
}

func TestCompletingAnItemANewerIntentCoalescedOntoIsRefused(t *testing.T) {
	t.Parallel()
	// The worker delivered revision 1 while revision 2 arrived: marking the
	// row delivered would drop the newer intent.
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1", "role": "viewer"}`)
	item := claimOne(f, 0)
	enqueue(f, keyedKind, `{"key": "stack-1", "role": "owner"}`)

	completed, err := f.store.Complete(t.Context(), item.ID, item.Revision)
	require.NoError(t, err)

	assert.False(t, completed)
	assert.Equal(t, 0, f.count(`select count(*) from work_queue where processed_at is not null`))
}

func TestTheNewerIntentIsWhatTheNextClaimDelivers(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1", "role": "viewer"}`)
	stale := claimOne(f, 0)
	enqueue(f, keyedKind, `{"key": "stack-1", "role": "owner"}`)
	_, err := f.store.Complete(t.Context(), stale.ID, stale.Revision)
	require.NoError(t, err)

	item := claimOne(f, hour)

	assert.Equal(t, int64(2), item.Revision)
	assert.JSONEq(t, `{"key": "stack-1", "role": "owner"}`, string(item.Payload))
}

func TestReschedulingAnItemHoldsItBackForTheDelayAndKeepsItsError(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1"}`)
	item := claimOne(f, hour)

	require.NoError(t, f.store.Reschedule(t.Context(), item.ID, hour, "provider timed out"))

	items, err := f.store.Claim(t.Context(), hour, 10, nil)
	require.NoError(t, err)
	assert.Empty(t, items)
	assert.Equal(t, 1, f.count(`select count(*) from work_queue where last_error = 'provider timed out'`))
}

func TestReschedulingAnItemWithNoDelayReleasesItsLease(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "stack-1"}`)
	item := claimOne(f, hour)

	require.NoError(t, f.store.Reschedule(t.Context(), item.ID, 0, "retry"))

	assert.Equal(t, item.ID, claimOne(f, hour).ID)
}

func TestPruningDeletesOnlyItemsDeliveredLongerAgoThanTheRetention(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "old"}`)
	enqueue(f, keyedKind, `{"key": "recent"}`)
	enqueue(f, keyedKind, `{"key": "pending"}`)
	f.exec(`update work_queue set processed_at = now() - interval '2 hours' where resource_key = 'old'`)
	f.exec(`update work_queue set processed_at = now() - interval '10 minutes' where resource_key = 'recent'`)

	pruned, err := f.store.Prune(t.Context(), hour)
	require.NoError(t, err)

	assert.Equal(t, int64(1), pruned)
	assert.Equal(t, 0, f.count(`select count(*) from work_queue where resource_key = 'old'`))
	assert.Equal(t, 2, f.count(`select count(*) from work_queue`))
}

// @openspec backend/auth/visibility#what-someone-asked-openplan-to-do
func TestListingByActorShowsOnlyTheActorsItemsInTheTenant(t *testing.T) {
	t.Parallel()
	f := queueStore(t)
	enqueue(f, keyedKind, `{"key": "mine"}`)
	require.NoError(t, f.store.Enqueue(t.Context(),
		queue.Request{Kind: keyedKind, Payload: json.RawMessage(`{"key": "theirs"}`), ActorSubject: "user-2", TenantID: string(tenantA)},
		queue.Request{Kind: keyedKind, Payload: json.RawMessage(`{"key": "elsewhere"}`), ActorSubject: "user-1", TenantID: string(tenantB)},
	))

	statuses, err := f.store.ListByActor(t.Context(), string(tenantA), "user-1", nil, 10)
	require.NoError(t, err)

	require.Len(t, statuses, 1)
	assert.Equal(t, queue.StatePending, statuses[0].State)
}
