package githubapp_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/githubapp"
)

// appKey is the App's signing key. RSA generation is slow, so the package
// shares one; no test mutates it.
var appKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

const appID = "123456"

// sentRequest is what the client put on the wire, captured before the
// handler answers.
type sentRequest struct {
	Method string
	URL    string
	Header http.Header
	Body   []byte
}

// roundTripFunc serves a request in process: GitHub is a boundary we do not
// own, so these tests answer for it instead of reaching the network.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

// clientServedBy returns a Client whose requests handler answers, and the
// requests it sent, in order.
func clientServedBy(t *testing.T, handler http.HandlerFunc) (*githubapp.Client, *[]sentRequest) {
	t.Helper()
	var sent []sentRequest
	client := githubapp.NewClient(appID, appKey())
	githubapp.SetTransport(client, roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body []byte
		if request.Body != nil {
			read, err := io.ReadAll(request.Body)
			require.NoError(t, err)
			body = read
			request.Body = io.NopCloser(bytes.NewReader(read))
		}
		sent = append(sent, sentRequest{Method: request.Method, URL: request.URL.String(), Header: request.Header.Clone(), Body: body})
		recorder := httptest.NewRecorder()
		handler(recorder, request)
		return recorder.Result(), nil
	}))
	return client, &sent
}

// unreachableClient fails every request before a response arrives, as a
// timeout or a refused connection would.
func unreachableClient() *githubapp.Client {
	client := githubapp.NewClient(appID, appKey())
	githubapp.SetTransport(client, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	}))
	return client
}

// respond answers every request with status and body.
func respond(status int, body string) http.HandlerFunc {
	return func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(status)
		_, _ = io.WriteString(writer, body)
	}
}
