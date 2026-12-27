package api

import (
	"testing"
	"time"
)

// WithRequestIDs has the server give every request the id next returns, in
// place of a random one, so a test can assert a body that repeats it.
func WithRequestIDs(next func() string) ServerOption {
	return func(server *Server) { server.newRequestID = next }
}

// WithLiveLogTicks has every live log stream run its re-check on the ticks
// sent to ticks, in place of its interval's timer.
func WithLiveLogTicks(ticks <-chan time.Time) ServerOption {
	return func(server *Server) {
		server.liveLogTicks = func() (<-chan time.Time, func()) { return ticks, func() {} }
	}
}

// WithoutLiveLogDrainGrace has a stream whose row has ended stop waiting for
// the rest of its log at once, for the rest of the test.
func WithoutLiveLogDrainGrace(t *testing.T) {
	previous := liveLogDrainGrace
	liveLogDrainGrace = 0
	t.Cleanup(func() { liveLogDrainGrace = previous })
}
