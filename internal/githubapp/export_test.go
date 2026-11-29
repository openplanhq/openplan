package githubapp

import "net/http"

// SetTransport routes a Client's requests through transport.
//
// GitHub is a boundary openplan does not own, and Client hard-wires both its
// base URL and its *http.Client with no exported option, so the external tests
// reach the HTTP seam through this one test-only hook rather than through the
// network.
func SetTransport(client *Client, transport http.RoundTripper) {
	client.http = &http.Client{Transport: transport}
}
