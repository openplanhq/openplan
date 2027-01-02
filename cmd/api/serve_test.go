package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Asked to stop, the api answers the requests it is serving before it returns
// to the caller that closes the pool and the rest behind them.
// @openspec backend/operations/stopping#a-request-is-in-flight
func TestServe_ReturnsOnlyOnceTheRequestsInFlightAreAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := requestInFlight(t)

		r.stop()
		synctest.Wait()

		select {
		case err := <-r.served:
			t.Fatalf("serve returned %v with a request in flight", err)
		default:
		}
		close(r.release)
		status, _ := receive(t, r.client)
		assert.Equal(t, http.StatusOK, status)
		assert.NoError(t, <-r.served)
	})
}

// A request that won't finish holds the stop for 5 seconds, no longer: after
// them the api stops anyway.
// @openspec backend/operations/stopping#a-request-outlasts-the-wait
func TestServe_GivesARequestThatWontFinish5Seconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		waited, err := stopUnderAStuckRequest(t)

		assert.Equal(t, 5*time.Second, waited)
		assert.NoError(t, err)
	})
}

// The requests cut short fail as what they use closes, so the log says there
// were some, and on which listener.
// @openspec backend/operations/stopping#a-request-outlasts-the-wait
func TestServe_SaysWhenItStoppedWithRequestsInFlight(t *testing.T) {
	logged := captureLog(t)

	synctest.Test(t, func(t *testing.T) { _, _ = stopUnderAStuckRequest(t) })

	assert.Contains(t, logged(), "WARN api stopped with requests still in flight")
}

// A listener that fails under serve is an error it returns at once: nothing
// asked it to stop, so there is no drain to wait for. The context is one
// nobody cancels: a goroutine left waiting on it would hold the bubble, and
// so the test, for good.
func TestServe_ReturnsWhenItsListenerFailsBeforeItIsStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		listener := newPipeListener()
		require.NoError(t, listener.Close())

		err := serve(context.Background(), "api", listener, http.NotFoundHandler())

		assert.ErrorIs(t, err, net.ErrClosed)
	})
}

// aRequestInFlight is serve with one request in its handler, held there until
// release is closed: what a stop has to wait for.
type aRequestInFlight struct {
	client  net.Conn
	release chan struct{}
	stop    context.CancelFunc
	served  <-chan error // what serve returned
}

func requestInFlight(t *testing.T) aRequestInFlight {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	held := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	})
	listener := newPipeListener()
	ctx, stop := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- serve(ctx, "api", listener, held) }()
	client := listener.dial(t)
	send(t, client, "/stacks")
	<-entered
	return aRequestInFlight{client: client, release: release, stop: stop, served: served}
}

// stopUnderAStuckRequest asks serve to stop while the request it is serving
// never finishes, and returns how long serve took and what it returned.
func stopUnderAStuckRequest(t *testing.T) (waited time.Duration, err error) {
	t.Helper()
	r := requestInFlight(t)
	// The bubble ends once every goroutine has, the handler's among them: let
	// go of it last, with nobody left to read its answer.
	defer func() { _ = r.client.Close(); close(r.release) }()
	start := time.Now()

	r.stop()
	err = <-r.served

	return time.Since(start), err
}

// send writes a GET for path on conn, as a client would, and returns once the
// server has read it.
func send(t *testing.T, conn net.Conn, path string) {
	t.Helper()
	_, err := io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: api\r\n\r\n")
	require.NoError(t, err)
}

// receive reads the answer on conn: its status and its body.
func receive(t *testing.T, conn net.Conn) (status int, body string) {
	t.Helper()
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	read, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response.StatusCode, string(read)
}

// pipeListener is a net.Listener whose connections are net.Pipes, so a test
// of serve runs on channels alone and synctest's clock stands in for the real
// one: a socket would hold the bubble in a syscall.
type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

// dial is the client's end of a connection the server accepts.
func (l *pipeListener) dial(t *testing.T) net.Conn {
	t.Helper()
	client, server := net.Pipe()
	select {
	case l.conns <- server:
	case <-l.closed:
		t.Fatal("dialled a closed listener")
	}
	return client
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (*pipeListener) Addr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }
