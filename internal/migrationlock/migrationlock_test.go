package migrationlock_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/migrationlock"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// patience bounds every wait on another Hold. A wait that should succeed
// takes at most one poll interval (250ms); one that never ends is the
// failure, so it surfaces as a timeout instead of a hung test.
const patience = 10 * time.Second

func TestHoldRunsTheMigration(t *testing.T) {
	config := postgrestest.Config(t)
	ran := false

	err := migrationlock.Hold(t.Context(), config, func() error {
		ran = true
		return nil
	})

	require.NoError(t, err)
	assert.True(t, ran)
}

func TestHoldReturnsTheMigrationsError(t *testing.T) {
	// Both migrators return their failure through Hold, so the api's startup
	// error is the migration's, not the lock's.
	config := postgrestest.Config(t)
	failure := errors.New("migration 0042 failed")

	err := migrationlock.Hold(t.Context(), config, func() error { return failure })

	assert.ErrorIs(t, err, failure)
}

func TestASecondHoldOnTheSameSchemaRunsOnlyAfterTheFirstReturns(t *testing.T) {
	config := postgrestest.Config(t)
	observer := postgrestest.Pool(t)
	firstIn, release, firstReturning := make(chan struct{}), make(chan struct{}), make(chan struct{})
	firstDone := holdInBackground(t, config, func() error {
		close(firstIn)
		// Not waitFor: t.Fatal must not run off the test's goroutine.
		select {
		case <-release:
		case <-t.Context().Done():
		}
		close(firstReturning)
		return nil
	})
	waitFor(t, firstIn)
	secondConfig, secondName := named(t, config)
	secondRan := make(chan struct{})
	overlapped := true
	secondDone := holdInBackground(t, secondConfig, func() error {
		overlapped = !isClosed(firstReturning)
		close(secondRan)
		return nil
	})

	waitUntilPolling(t, observer, secondName)
	ranWhileFirstHeld := isClosed(secondRan)
	close(release)

	assert.False(t, ranWhileFirstHeld, "second migration ran while the first held the lock")
	require.NoError(t, receive(t, firstDone))
	require.NoError(t, receive(t, secondDone))
	assert.False(t, overlapped, "second migration started before the first returned")
}

func TestHoldsOnDifferentSchemasDoNotWaitOnEachOther(t *testing.T) {
	// Advisory locks are per database; the key is derived from the schema so
	// test schemas, and deployments sharing a database, don't serialise.
	held := postgrestest.Config(t)
	other := postgrestest.Config(t)
	holdUntilTestEnds(t, held)
	ran := false

	err := holdWithin(t, other, func() error {
		ran = true
		return nil
	})

	require.NoError(t, err)
	assert.True(t, ran)
}

func TestTheLockIsReleasedWhenTheMigrationFails(t *testing.T) {
	config := postgrestest.Config(t)
	require.Error(t, migrationlock.Hold(t.Context(), config, func() error {
		return errors.New("migration 0042 failed")
	}))

	requireLockIsFree(t, config)
}

func TestTheLockIsReleasedWhenTheMigrationPanics(t *testing.T) {
	config := postgrestest.Config(t)
	// Hold does not recover: the panic is migrate's to surface, the release
	// is Hold's.
	require.PanicsWithValue(t, "migration bug", func() {
		_ = migrationlock.Hold(t.Context(), config, func() error { panic("migration bug") })
	})

	requireLockIsFree(t, config)
}

func TestTheLockIsReleasedWhenTheContextEndsMidMigration(t *testing.T) {
	config := postgrestest.Config(t)
	ctx, cancel := context.WithCancel(t.Context())
	err := migrationlock.Hold(ctx, config, func() error {
		cancel()
		return ctx.Err()
	})
	require.ErrorIs(t, err, context.Canceled)

	requireLockIsFree(t, config)
}

func TestAWaitingHoldGivesUpWhenItsContextEnds(t *testing.T) {
	config := postgrestest.Config(t)
	observer := postgrestest.Pool(t)
	holdUntilTestEnds(t, config)
	waiterConfig, waiterName := named(t, config)
	ctx, cancel := context.WithCancel(t.Context())
	ran := false
	waiterDone := make(chan error, 1)
	go func() {
		waiterDone <- migrationlock.Hold(ctx, waiterConfig, func() error {
			ran = true
			return nil
		})
	}()
	waitUntilPolling(t, observer, waiterName)

	cancel()
	err := receive(t, waiterDone)

	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, ran)
}

func TestAWaitingHoldIsIdleBetweenTries(t *testing.T) {
	// A waiter mid-statement would hold a snapshot, and OpenFGA's CREATE
	// INDEX CONCURRENTLY waits for every older snapshot: a deadlock through
	// this process that Postgres can't see. Blocked in pg_advisory_lock the
	// waiter would stay 'active' for the whole wait and never be seen idle
	// after its try. Idle (outside any transaction) has no snapshot by
	// definition, so its backend_xmin is null.
	config := postgrestest.Config(t)
	observer := postgrestest.Pool(t)
	holdUntilTestEnds(t, config)
	waiterConfig, waiterName := named(t, config)

	holdInBackground(t, waiterConfig, func() error { return nil })

	waitUntilPolling(t, observer, waiterName)
}

func TestHoldFailsWithoutRunningWhenNoSchemaOnTheSearchPathExists(t *testing.T) {
	config := postgrestest.Config(t).Copy()
	config.RuntimeParams["search_path"] = "no_such_schema"
	ran := false

	err := migrationlock.Hold(t.Context(), config, func() error {
		ran = true
		return nil
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "no schema on the connection's search_path exists")
	assert.False(t, ran)
}

func TestHoldFailsWithoutRunningWhenItCannotConnect(t *testing.T) {
	// Port 1 is reserved (tcpmux) and nothing listens on it, so the
	// connection is refused at once; no Postgres is needed for this one.
	config, err := pgx.ParseConfig("postgres://openplan@127.0.0.1:1/openplan?connect_timeout=5")
	require.NoError(t, err)
	ran := false

	err = migrationlock.Hold(t.Context(), config, func() error {
		ran = true
		return nil
	})

	require.Error(t, err)
	assert.False(t, ran)
}

// holdInBackground runs Hold on its own goroutine and hands back its result.
func holdInBackground(t *testing.T, config *pgx.ConnConfig, migrate func() error) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- migrationlock.Hold(t.Context(), config, migrate) }()
	return done
}

// holdUntilTestEnds takes the schema's lock and keeps it until the test's
// context ends, returning once the lock is held.
func holdUntilTestEnds(t *testing.T, config *pgx.ConnConfig) {
	t.Helper()
	held := make(chan struct{})
	holdInBackground(t, config, func() error {
		close(held)
		<-t.Context().Done()
		return nil
	})
	waitFor(t, held)
}

// holdWithin runs Hold with a deadline, so a lock that is never released
// fails the test instead of hanging it.
func holdWithin(t *testing.T, config *pgx.ConnConfig, migrate func() error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	return migrationlock.Hold(ctx, config, migrate)
}

// requireLockIsFree proves the schema's lock was released: a fresh Hold gets
// it and runs its migration.
func requireLockIsFree(t *testing.T, config *pgx.ConnConfig) {
	t.Helper()
	ran := false
	err := holdWithin(t, config, func() error {
		ran = true
		return nil
	})
	require.NoError(t, err, "the lock was not released")
	require.True(t, ran)
}

// named returns a copy of config whose connections carry a unique
// application_name, so the test can find that Hold's lock connection in
// pg_stat_activity.
func named(t *testing.T, config *pgx.ConnConfig) (*pgx.ConnConfig, string) {
	t.Helper()
	raw := make([]byte, 8)
	_, err := rand.Read(raw)
	require.NoError(t, err)
	name := "migrationlock-test-" + hex.EncodeToString(raw)
	named := config.Copy()
	named.RuntimeParams["application_name"] = name
	return named, name
}

// waitUntilPolling waits until the named connection has tried the lock and
// sits idle, holding no snapshot, waiting to try again. Its last statement
// being the try while another Hold holds the lock means that try failed.
func waitUntilPolling(t *testing.T, observer *pgxpool.Pool, name string) {
	t.Helper()
	require.Eventually(t, func() bool {
		var polling bool
		err := observer.QueryRow(t.Context(), `
			select exists (
				select 1 from pg_stat_activity
				where application_name = $1
				  and state = 'idle'
				  and backend_xmin is null
				  and query like '%pg_try_advisory_lock%'
			)`, name).Scan(&polling)
		return err == nil && polling
	}, patience, 10*time.Millisecond, "the waiting Hold was never seen idle after a try")
}

func waitFor(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(patience):
		t.Fatal("timed out waiting for a migration to start or be released")
	}
}

func receive(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(patience):
		t.Fatal("timed out waiting for Hold to return")
		return nil
	}
}

// isClosed reports, without blocking, whether ch has been closed.
func isClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
