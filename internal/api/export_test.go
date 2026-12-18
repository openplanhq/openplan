package api

// WithRequestIDs has the server give every request the id next returns, in
// place of a random one, so a test can assert a body that repeats it.
func WithRequestIDs(next func() string) ServerOption {
	return func(server *Server) { server.newRequestID = next }
}
