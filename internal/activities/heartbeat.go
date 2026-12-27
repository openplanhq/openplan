package activities

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"

	"github.com/vishu42/openplan/internal/domain"
)

// Heartbeating is work, reporting liveness to Temporal for as long as it runs.
func Heartbeating(work func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		defer startHeartbeat(ctx)()
		return work(ctx)
	}
}

// startHeartbeat reports liveness to Temporal until the returned stop function
// is called. Outside an activity, as in tests that call an activity's method
// directly, there is nothing to report to and it does nothing.
//
// The ticker is what keeps a long apply alive: Temporal fails an activity that
// misses its heartbeat timeout, so a command that runs for the better part of
// an hour has to say so on its own, and only its worker knows it is still
// there. Stopping is synchronous -- the goroutine has ended before stop
// returns -- so no heartbeat is recorded after the activity has returned.
//
// The heartbeat carries no details. Temporal does not read them: what keeps an
// activity alive is that a heartbeat arrived, not what it said. Progress
// reporting is worth adding the day someone needs to diagnose a stalled run
// from the Temporal UI.
func startHeartbeat(ctx context.Context) (stop func()) {
	if !activity.IsActivity(ctx) {
		return func() {}
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(domain.HeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				activity.RecordHeartbeat(ctx)
			}
		}
	}()

	return func() {
		close(done)
		<-stopped
	}
}
