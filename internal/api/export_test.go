package api

import "time"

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
