package authorization_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// api replicas start together, on a fresh install and on every rollout, and
// each resolves the store and model on its own. Both tests below force the
// interleaving that races -- every replica looks before any creates -- by
// holding inserts into the table bootstrap creates in, and let them go once
// the second replica has got as far as it can: held at the same insert, or
// waiting for the first to finish.

// patience bounds each wait on a replica; one that never comes is the failure.
const patience = 10 * time.Second

func TestReplicasStartingOnAnEmptyDatabaseShareOneStoreAndModel(t *testing.T) {
	pool := testPool(t)
	storeName := newTestStoreName(t)

	first, second := startTogether(t, pool, "store", storeName)

	assert.Equal(t, first.StoreID(), second.StoreID())
	assert.Equal(t, first.ModelID(), second.ModelID())
	assert.Equal(t, 1, countStoresNamed(t, pool, storeName))
	assert.Equal(t, 1, countModels(t, newTestDatastore(t, pool), first.StoreID()))
}

func TestReplicasRollingOutANewModelShareOneModel(t *testing.T) {
	// The store holds only the previous release's model, so each replica
	// finds no match and would write the repository's.
	pool := testPool(t)
	storeName := newTestStoreName(t)
	datastore := newTestDatastore(t, pool)
	storeID := newTestULID(t)
	createStore(t, datastore, storeID, storeName)
	require.NoError(t, datastore.WriteAuthorizationModel(t.Context(), storeID, userOnlyModel(newTestULID(t))))

	first, second := startTogether(t, pool, "authorization_model", storeName)

	assert.Equal(t, first.ModelID(), second.ModelID())
	// The previous release's model and the one both replicas adopted.
	assert.Equal(t, 2, countModels(t, datastore, storeID))
}

// startTogether starts two replicas on storeName, each over a pool of its own,
// with inserts into table held until both have got as far as they can.
func startTogether(t *testing.T, pool *pgxpool.Pool, table, storeName string) (first, second *authorization.Authorization) {
	t.Helper()
	ctx := t.Context()
	hold, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer hold.Rollback(ctx)
	// This mode lets the replicas' reads through and holds their inserts.
	_, err = hold.Exec(ctx, "lock table "+table+" in share row exclusive mode")
	require.NoError(t, err)

	firstName, secondName := "replica-"+randomHex(t, 8), "replica-"+randomHex(t, 8)
	firstDone := startReplica(t, pool, firstName, storeName)
	waitUntil(t, pool, firstName, "held at its insert", `wait_event_type = 'Lock'`)
	secondDone := startReplica(t, pool, secondName, storeName)
	// Either held at its insert too, or trying for the lock the first holds:
	// a try made while the first is held inside bootstrap cannot succeed.
	waitUntil(t, pool, secondName, "held at its insert or waiting for the first",
		`wait_event_type = 'Lock' or query like '%pg_try_advisory_lock%'`)
	require.NoError(t, hold.Rollback(ctx))

	return receive(t, firstDone), receive(t, secondDone)
}

type started struct {
	auth *authorization.Authorization
	err  error
}

// startReplica runs New over a pool of its own whose connections carry name as
// their application_name, so the test can find them in pg_stat_activity.
func startReplica(t *testing.T, pool *pgxpool.Pool, name, storeName string) <-chan started {
	t.Helper()
	config := pool.Config()
	config.ConnConfig.RuntimeParams["application_name"] = name
	replica, err := pgxpool.NewWithConfig(t.Context(), config)
	require.NoError(t, err)
	t.Cleanup(replica.Close)
	done := make(chan started, 1)
	go func() {
		auth, err := authorization.New(t.Context(), replica, storeName)
		done <- started{auth, err}
	}()
	return done
}

// waitUntil waits until a connection of the named replica matches condition,
// a predicate over pg_stat_activity.
func waitUntil(t *testing.T, pool *pgxpool.Pool, name, what, condition string) {
	t.Helper()
	require.Eventually(t, func() bool {
		var matched bool
		err := pool.QueryRow(t.Context(),
			`select exists (select 1 from pg_stat_activity where application_name = $1 and (`+condition+`))`,
			name).Scan(&matched)
		return err == nil && matched
	}, patience, 10*time.Millisecond, "replica %s was never %s", name, what)
}

func receive(t *testing.T, done <-chan started) *authorization.Authorization {
	t.Helper()
	select {
	case result := <-done:
		require.NoError(t, result.err)
		t.Cleanup(result.auth.Close)
		return result.auth
	case <-time.After(patience):
		t.Fatal("timed out waiting for authorization to start")
		return nil
	}
}

func countStoresNamed(t *testing.T, pool *pgxpool.Pool, name string) int {
	t.Helper()
	stores, _, err := newTestDatastore(t, pool).ListStores(t.Context(), storage.ListStoresOptions{
		Name:       name,
		Pagination: storage.NewPaginationOptions(100, ""),
	})
	require.NoError(t, err)
	return len(stores)
}

// newTestULID is a fresh id the server accepts for a store: 26 Crockford
// base32 characters, which upper-case hex digits are.
func newTestULID(t *testing.T) string {
	return "01" + strings.ToUpper(randomHex(t, 12))
}
