package authentication_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authentication"
)

// reapedStore records each sweep's cutoff. Which rows a cutoff removes is
// the Postgres store's query (absolute_expires_at < cutoff), outside a unit
// test's reach; the reaper's half of "expired sessions only" is the cutoff.
type reapedStore struct {
	authentication.SessionStore
	cutoffs chan time.Time
	err     error
}

func newReapedStore(err error) *reapedStore {
	return &reapedStore{cutoffs: make(chan time.Time), err: err}
}

func (s *reapedStore) DeleteSessionsExpiredBefore(ctx context.Context, cutoff time.Time) (int, error) {
	select {
	case s.cutoffs <- cutoff:
	case <-ctx.Done():
	}
	return 0, s.err
}

// nextCutoff waits for the reaper's next sweep, failing the test rather than
// hanging if none comes.
func (s *reapedStore) nextCutoff(t *testing.T) time.Time {
	t.Helper()
	select {
	case cutoff := <-s.cutoffs:
		return cutoff
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the reaper did not sweep")
		return time.Time{}
	}
}

// startReaper runs ReapSessions until the test ends and waits for it to
// return, so no sweep outlives its test.
func startReaper(t *testing.T, sessions authentication.SessionStore, interval time.Duration, clock func() time.Time) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		authentication.ReapSessions(ctx, sessions, interval, clock)
	}()
	t.Cleanup(func() {
		cancel()
		awaitReturn(t, done)
	})
}

// awaitReturn fails the test if the reaper has not returned within a
// generous deadline, rather than hanging the run.
func awaitReturn(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the reaper did not stop when its context was cancelled")
	}
}

func TestReaperSweepsAtStartWithTheCurrentTimeAsCutoff(t *testing.T) {
	// Sweeping as soon as it starts covers a process that restarts more often
	// than the interval. The cutoff is now itself: any later and it would take
	// sessions whose absolute bound has not yet passed.
	sessions := newReapedStore(nil)
	startReaper(t, sessions, time.Hour, func() time.Time { return requestTime })

	assert.Equal(t, requestTime, sessions.nextCutoff(t))
}

func TestReaperKeepsSweepingAfterAFailedSweep(t *testing.T) {
	sessions := newReapedStore(errors.New("connection refused"))
	startReaper(t, sessions, time.Millisecond, func() time.Time { return requestTime })

	sessions.nextCutoff(t)

	assert.Equal(t, requestTime, sessions.nextCutoff(t))
}

func TestReaperReturnsWhenItsContextIsCancelled(t *testing.T) {
	sessions := newReapedStore(nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		authentication.ReapSessions(ctx, sessions, time.Hour, nil)
	}()
	sessions.nextCutoff(t)

	cancel()

	awaitReturn(t, done)
}
