package api_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/logsink"
)

// A run's log, read once it is stored and followed live, as server-sent
// events, while its command runs. The live stream is Valkey in production;
// liveStream stands in for it at the LiveLogSubscriber seam.

// liveStream is one log's stream: the entries it holds, in order.
type liveStream struct {
	entries []logsink.Entry
	// staysOpen leaves the channel open after the entries, as a stream whose
	// command is still running does.
	staysOpen bool
	// unreachable, when set, fails every subscribe, as a Valkey outage would.
	unreachable error
	// whileFollowed, when set, runs as the stream is subscribed to: what
	// happens elsewhere while the viewer follows it.
	whileFollowed func()
}

// Subscribe replays the entries after afterID, as XREAD does.
func (s *liveStream) Subscribe(_ context.Context, _, afterID string) (<-chan logsink.Entry, error) {
	if s.unreachable != nil {
		return nil, s.unreachable
	}
	if s.whileFollowed != nil {
		s.whileFollowed()
	}
	replay := s.entries
	for i, entry := range s.entries {
		if entry.ID == afterID {
			replay = s.entries[i+1:]
		}
	}
	entries := make(chan logsink.Entry, len(replay))
	for _, entry := range replay {
		entries <- entry
	}
	if !s.staysOpen {
		close(entries)
	}
	return entries, nil
}

func (s *liveStream) Entry(_ context.Context, _, id string) (logsink.Entry, bool, error) {
	for _, entry := range s.entries {
		if entry.ID == id {
			return entry, true, nil
		}
	}
	return logsink.Entry{}, false, nil
}

func piece(id string, offset int64, data string) logsink.Entry {
	return logsink.Entry{ID: id, Kind: logsink.KindPiece, Offset: offset, Data: []byte(data)}
}

func ended(id string) logsink.Entry {
	return logsink.Entry{ID: id, Kind: logsink.KindEnd, State: domain.TemplateRunLogComplete}
}

// logHarness is run #7, which ann can view, with its plan-1 log in state,
// and stream as the live stream when there is one.
func logHarness(t *testing.T, state domain.TemplateRunLogState, stream *liveStream) *harness {
	t.Helper()
	var options []api.ServerOption
	if stream != nil {
		options = append(options, api.WithLiveLogs(stream))
	}
	h := newHarness(t, options...)
	givenPlan1Log(h.world, "ann", state)
	return h
}

// givenPlan1Log is run #7, which viewer can view, with its plan-1 log in
// state.
func givenPlan1Log(w *apptest.World, viewer string, state domain.TemplateRunLogState) {
	w.GivenPlanWaitingApproval()
	w.GrantStack(viewer, authorization.RelationViewer)
	w.Store.Logs = append(w.Store.Logs, domain.TemplateRunLog{
		TenantID: apptest.Tenant, RunID: apptest.RunID, Name: "plan-1", RunPhase: domain.RunPhasePlan, Seq: 1,
		Command: domain.TerraformCommandPlan, State: state, ObjectKey: "logs/run-7/plan-1",
	})
}

const plan1Events = tenantRoot + "/template-runs/run-7/logs/plan-1/events"

// follow opens the live stream as ann, resuming after lastEventID unless it
// is empty.
func (h *harness) follow(lastEventID string) *httptest.ResponseRecorder {
	request := newRequest(http.MethodGet, plan1Events, "")
	if lastEventID != "" {
		request.Header.Set("Last-Event-ID", lastEventID)
	}
	return serve(h.t, h.server, "ann", request)
}

const endedComplete = "event: log_end\ndata: {\"state\":\"complete\"}\n\n"

func TestLogEvents_FinishedLogIsAStreamOfOneEndEvent(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogComplete, nil)

	response := h.follow("")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, endedComplete, response.Body.String())
}

// An event stream nothing may cache, or a proxy would replay a stale log.
func TestLogEvents_StreamIsAnUncachedEventStream(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogComplete, nil)

	response := h.follow("")

	assert.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
}

// Nobody will finish a live log of a finished run, so it ends as lost.
func TestLogEvents_LiveLogOfAFinishedRunEndsLost(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, nil)
	h.world.GivenRunStatus(domain.TemplateRunFailed)

	response := h.follow("")

	assert.Equal(t, "event: log_end\ndata: {\"state\":\"lost\"}\n\n", response.Body.String())
}

func TestLogEvents_LiveLogWithoutLiveLogsIsUnavailable(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, nil)

	response := h.follow("")

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/live-logs-unavailable","title":"Live logs aren't configured","status":503,`+
		`"detail":"The API was started without live logs. Read the log once its command finishes.","request_id":"req-1"}`, response.Body.String())
}

func TestLogEvents_StrangerGetsNotFoundNotAStream(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogComplete, nil)

	response := serve(t, h.server, "sam", newRequest(http.MethodGet, plan1Events, ""))

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, notFoundBody, response.Body.String())
}

// Each piece is a log event carrying its id, for the browser to resume
// from, and its byte range; the end entry ends the stream.
func TestLogEvents_LiveLogStreamsEachPieceThenItsEnd(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{entries: []logsink.Entry{
		piece("1-0", 0, "hello\n"), piece("1-1", 6, "world\n"), ended("1-2"),
	}})

	response := h.follow("")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "text/event-stream", response.Header().Get("Content-Type"))
	assert.Equal(t, "event: log\nid: 1-0\ndata: {\"offset\":0,\"end\":6,\"data\":\"hello\\n\"}\n\n"+
		"event: log\nid: 1-1\ndata: {\"offset\":6,\"end\":12,\"data\":\"world\\n\"}\n\n"+
		endedComplete, response.Body.String())
}

// A retried append repeats bytes under a new id. The client resuming after
// 1-0 holds bytes 0-6, so of 1-1's "lo\nworld\n" (3 to 12) it is sent only
// "world\n" (6 to 12).
func TestLogEvents_ResumeSendsOnlyTheBytesTheClientLacks(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{entries: []logsink.Entry{
		piece("1-0", 0, "hello\n"), piece("1-1", 3, "lo\nworld\n"), ended("1-2"),
	}})

	response := h.follow("1-0")

	assert.Equal(t, "event: log\nid: 1-1\ndata: {\"offset\":6,\"end\":12,\"data\":\"world\\n\"}\n\n"+endedComplete, response.Body.String())
}

func TestLogEvents_PieceTheClientAlreadyHoldsIsSkipped(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{entries: []logsink.Entry{
		piece("1-0", 0, "hello\n"), piece("1-1", 0, "hello\n"), ended("1-2"),
	}})

	response := h.follow("1-0")

	assert.Equal(t, endedComplete, response.Body.String())
}

// end is counted on the raw bytes: 0xff and "a" are 2 bytes, though the
// replacement character the data carries is 3.
func TestLogEvents_InvalidUTF8IsReplacedButEndCountsTheRawBytes(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{entries: []logsink.Entry{
		piece("1-0", 0, "\xffa"), ended("1-1"),
	}})

	response := h.follow("")

	assert.Equal(t, "event: log\nid: 1-0\ndata: {\"offset\":0,\"end\":2,\"data\":\"�a\"}\n\n"+endedComplete, response.Body.String())
}

func TestLogEvents_TruncationIsItsOwnEvent(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{entries: []logsink.Entry{
		{ID: "1-0", Kind: logsink.KindTruncated}, ended("1-1"),
	}})

	response := h.follow("")

	assert.Equal(t, "event: log_truncated\ndata: {}\n\n"+endedComplete, response.Body.String())
}

// An error status would end EventSource for good; a stream that ends live,
// with a retry delay, has the browser reconnect.
func TestLogEvents_StreamThatCannotBeFollowedAsksTheBrowserToRetry(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{unreachable: errors.New("valkey: connection refused")})

	response := h.follow("")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "retry: 3000\n\nevent: log_end\ndata: {\"state\":\"live\"}\n\n", response.Body.String())
}

// docs/operations.md, "Logs": a tenant route's line names the tenant and
// what it acted on, here the run whose log could not be followed.
func TestLogEvents_LineAboutAStreamNamesItsTenantAndRun(t *testing.T) {
	logs := captureLogs(t)
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{unreachable: errors.New("valkey: connection refused")})

	h.follow("")

	assert.Subset(t, logLine(t, logs, "api: live log stream: follow"), map[string]any{"tenant_id": "tenant-1", "run_id": "run-7", "log": "plan-1"})
}

// A channel that closes with no end entry (the subscriber fell behind)
// leaves the row to say what happened since: here it is still live, so the
// viewer reconnects.
func TestLogEvents_StreamClosedWithoutAnEndEndsLiveWhileTheRowIsLive(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{entries: []logsink.Entry{piece("1-0", 0, "hello\n")}})

	response := h.follow("")

	assert.Equal(t, "event: log\nid: 1-0\ndata: {\"offset\":0,\"end\":6,\"data\":\"hello\\n\"}\n\n"+
		"event: log_end\ndata: {\"state\":\"live\"}\n\n", response.Body.String())
}

// The row is read again when the channel closes: here the command finished
// while the viewer followed, so the stream ends with the row's new state.
func TestLogEvents_StreamClosedWithoutAnEndEndsCompleteWhenTheRowCompleted(t *testing.T) {
	stream := &liveStream{entries: []logsink.Entry{piece("1-0", 0, "hello\n")}}
	h := logHarness(t, domain.TemplateRunLogLive, stream)
	stream.whileFollowed = func() { h.world.Store.Logs[0].State = domain.TemplateRunLogComplete }

	response := h.follow("")

	assert.Equal(t, "event: log\nid: 1-0\ndata: {\"offset\":0,\"end\":6,\"data\":\"hello\\n\"}\n\n"+endedComplete, response.Body.String())
}

func TestLogEvents_StreamClosedWithoutAnEndEndsLostWhenTheRowWasLost(t *testing.T) {
	stream := &liveStream{entries: []logsink.Entry{piece("1-0", 0, "hello\n")}}
	h := logHarness(t, domain.TemplateRunLogLive, stream)
	stream.whileFollowed = func() { h.world.Store.Logs[0].State = domain.TemplateRunLogLost }

	response := h.follow("")

	assert.Equal(t, "event: log\nid: 1-0\ndata: {\"offset\":0,\"end\":6,\"data\":\"hello\\n\"}\n\n"+
		"event: log_end\ndata: {\"state\":\"lost\"}\n\n", response.Body.String())
}

// CloseLiveStreams runs before http.Server.Shutdown, which would otherwise
// wait on every viewer: each open stream ends as live, so its viewer
// reconnects to whatever serves next.
func TestLogEvents_CloseLiveStreamsEndsAnOpenStreamAsLive(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, &liveStream{entries: []logsink.Entry{piece("1-0", 0, "hello\n")}, staysOpen: true})
	viewer := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		principal := authentication.Principal{Subject: "ann"}
		h.server.ServeHTTP(response, request.WithContext(authentication.ContextWithPrincipal(request.Context(), principal)))
	}))
	t.Cleanup(viewer.Close)
	stream, err := http.Get(viewer.URL + plan1Events) //nolint:noctx // the test's own short-lived server
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Body.Close() })
	body := bufio.NewReader(stream.Body)
	// The first event's data line arriving is the condition: the stream is
	// open and waiting on the next entry.
	readUntil(t, body, "data: ")

	h.server.CloseLiveStreams()

	rest, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, "\nevent: log_end\ndata: {\"state\":\"live\"}\n\n", string(rest))
}

// An open stream re-checks its viewer on every tick of its interval and goes
// on only while they could still open it: their session still authenticates
// them and they may still view the stack (docs/security-architecture.md). A
// stream that stops ends as live, so the browser reconnects and meets the
// answer any request would: 401 and sign-in, or 404. These run the server
// as production does, sessions and all, and send the interval's ticks by
// hand.

// liveViewing is uma, signed in through cookie-1, about to follow run #7's
// live plan-1 log, which she may view; stream is the live stream, and ticks
// are its interval's.
func liveViewing(t *testing.T, stream *liveStream, ticks chan time.Time) *authHarness {
	t.Helper()
	h := newAuthHarness(t, nil, api.WithLiveLogs(stream), api.WithLiveLogTicks(ticks))
	givenPlan1Log(h.world, "uma", domain.TemplateRunLogLive)
	h.givenSession("cookie-1", "uma", "sid-1")
	return h
}

// followAsUma opens the stream with uma's cookie and returns once it ends.
// One that doesn't end within ten seconds is cut off, so a stream that
// fails to stop fails its test's assertion instead of hanging it.
func (h *authHarness) followAsUma(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	request := newRequest(http.MethodGet, plan1Events, "").WithContext(ctx)
	return h.send(request, &http.Cookie{Name: authentication.SessionCookieName, Value: "cookie-1"})
}

// oneTick is an interval that has already ticked once, and won't again.
func oneTick() chan time.Time {
	ticks := make(chan time.Time, 1)
	ticks <- apptest.Now
	return ticks
}

const endedLive = "event: log_end\ndata: {\"state\":\"live\"}\n\n"

// The tick is sent while the stream waits on its next entry; the comment it
// writes after the check is what shows the stream went on, until it is
// closed.
// @openspec backend/environment/handling#they-may-still-see-it
func TestLogEvents_ViewerWhoMayStillViewIsStreamedPastACheck(t *testing.T) {
	ticks := make(chan time.Time)
	h := liveViewing(t, &liveStream{entries: []logsink.Entry{piece("1-0", 0, "hello\n")}, staysOpen: true}, ticks)
	viewer := httptest.NewServer(h.server)
	t.Cleanup(viewer.Close)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, viewer.URL+plan1Events, nil)
	require.NoError(t, err)
	request.AddCookie(&http.Cookie{Name: authentication.SessionCookieName, Value: "cookie-1"})
	stream, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Body.Close() })
	body := bufio.NewReader(stream.Body)
	readUntil(t, body, "data: ")

	ticks <- apptest.Now
	h.server.CloseLiveStreams()

	rest, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Equal(t, "\n:\n\n"+endedLive, string(rest))
}

// @openspec backend/environment/handling#their-access-ends
func TestLogEvents_StreamEndsAtTheNextCheckOnceTheViewersRoleIsRevoked(t *testing.T) {
	stream := &liveStream{staysOpen: true}
	h := liveViewing(t, stream, oneTick())
	stream.whileFollowed = func() { h.umaLosesHerRole(t) }

	response := h.followAsUma(t)

	assert.Equal(t, endedLive, response.Body.String())
}

// umaLosesHerRole takes away the one role that lets uma see run #7.
func (h *authHarness) umaLosesHerRole(t *testing.T) {
	t.Helper()
	grant, err := authorization.NewGrant(apptest.SubjectOf(t, "uma"), apptest.StackObject(t), authorization.RelationViewer)
	require.NoError(t, err)
	require.NoError(t, h.world.Auth.Revoke(context.Background(), grant))
}

// The other tests send the checks' ticks by hand. This one leaves them to the
// server, on a clock of the test's own, and gives it a minute.
// @openspec backend/environment/handling#their-access-ends
func TestLogEvents_AnOpenStreamChecksItsViewerByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stream := &liveStream{staysOpen: true}
		h := newAuthHarness(t, nil, api.WithLiveLogs(stream))
		givenPlan1Log(h.world, "uma", domain.TemplateRunLogLive)
		h.givenSession("cookie-1", "uma", "sid-1")
		stream.whileFollowed = func() { h.umaLosesHerRole(t) }
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()

		response := h.send(newRequest(http.MethodGet, plan1Events, "").WithContext(ctx), sessionCookie("cookie-1"))

		assert.Equal(t, endedLive, response.Body.String())
	})
}

// @openspec backend/environment/handling#their-session-ends
func TestLogEvents_StreamEndsAtTheNextCheckOnceTheViewerLogsOut(t *testing.T) {
	stream := &liveStream{staysOpen: true}
	h := liveViewing(t, stream, oneTick())
	stream.whileFollowed = func() {
		require.NoError(t, h.sessions.RevokeSession(context.Background(), authentication.HashSessionID("cookie-1"), apptest.Now))
	}

	response := h.followAsUma(t)

	assert.Equal(t, endedLive, response.Body.String())
}

// uma's session was last seen when the stream opened, and idles out after
// an hour; an hour on, with no request since, it has.
// @openspec backend/environment/handling#their-session-ends
func TestLogEvents_StreamEndsAtTheNextCheckOnceTheSessionIdlesOut(t *testing.T) {
	stream := &liveStream{staysOpen: true}
	h := liveViewing(t, stream, oneTick())
	stream.whileFollowed = func() { h.world.Service.Clock = clockAt(apptest.Now.Add(time.Hour)) }

	response := h.followAsUma(t)

	assert.Equal(t, endedLive, response.Body.String())
}

// A check that can't be made is no answer, but the stream can't vouch for
// its viewer either, so it ends; the reconnect meets 503 while the outage
// lasts.
// @openspec backend/environment/handling#it-cant-be-checked
func TestLogEvents_StreamEndsAtTheNextCheckWhenTheSessionCannotBeRead(t *testing.T) {
	stream := &liveStream{staysOpen: true}
	h := liveViewing(t, stream, oneTick())
	stream.whileFollowed = func() { h.sessions.failLookup = errors.New("connection refused") }

	response := h.followAsUma(t)

	assert.Equal(t, endedLive, response.Body.String())
}

// docs/operations.md, "Logs": an outage that ends streams says so.
func TestLogEvents_CheckThatCannotBeMadeIsLogged(t *testing.T) {
	logs := captureLogs(t)
	stream := &liveStream{staysOpen: true}
	h := liveViewing(t, stream, oneTick())
	stream.whileFollowed = func() { h.sessions.failLookup = errors.New("connection refused") }

	h.followAsUma(t)

	assert.Subset(t, logLine(t, logs, "api: live log stream: re-check"), map[string]any{"log": "plan-1", "error": "connection refused"})
}

// A viewer whose access ended is the check working, not a fault.
func TestLogEvents_CheckThatRefusesTheViewerIsNotLogged(t *testing.T) {
	logs := captureLogs(t)
	stream := &liveStream{staysOpen: true}
	h := liveViewing(t, stream, oneTick())
	stream.whileFollowed = func() {
		require.NoError(t, h.sessions.RevokeSession(context.Background(), authentication.HashSessionID("cookie-1"), apptest.Now))
	}

	h.followAsUma(t)

	assert.NotContains(t, logs.String(), "api: live log stream: re-check")
}

// The row is written before the end entry is appended, so a check can find
// the command finished while its end entry never comes: the stream ends
// with the row's state all the same, once what was queued has gone out.
func TestLogEvents_StreamWhoseRowEndedEndsWithItsStateAtTheNextCheck(t *testing.T) {
	api.WithoutLiveLogDrainGrace(t)
	stream := &liveStream{staysOpen: true}
	h := liveViewing(t, stream, oneTick())
	stream.whileFollowed = func() { h.world.Store.Logs[0].State = domain.TemplateRunLogComplete }

	response := h.followAsUma(t)

	assert.Equal(t, ":\n\n"+endedComplete, response.Body.String())
}

// clockAt is a clock stopped at a moment.
type clockAt time.Time

func (clock clockAt) Now() time.Time { return time.Time(clock) }

// readUntil reads body up to and including the first line that starts with
// prefix, failing if the stream ends first.
func readUntil(t *testing.T, body *bufio.Reader, prefix string) {
	t.Helper()
	for {
		line, err := body.ReadString('\n')
		require.NoError(t, err)
		if strings.HasPrefix(line, prefix) {
			return
		}
	}
}

// A stored log's body is plain text; a live one isn't stored yet, and a
// lost one never will be.

const plan1Body = tenantRoot + "/template-runs/run-7/logs/plan-1"

func TestLogBody_StoredLogIsItsText(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogComplete, nil)
	h.world.Store.LogBodies["logs/run-7/plan-1"] = []byte("Plan: 1 to add, 0 to change, 0 to destroy.\n")

	response := h.call("ann", http.MethodGet, plan1Body, "")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "text/plain; charset=utf-8", response.Header().Get("Content-Type"))
	assert.Equal(t, "Plan: 1 to add, 0 to change, 0 to destroy.\n", response.Body.String())
}

func TestLogBody_LiveLogIsLogLive(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLive, nil)

	response := h.call("ann", http.MethodGet, plan1Body, "")

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/log-live","title":"The log is still being written","status":409,`+
		`"detail":"This command is still running. Follow it live, or try again when it finishes.","request_id":"req-1"}`, response.Body.String())
}

func TestLogBody_LostLogIsLogLost(t *testing.T) {
	h := logHarness(t, domain.TemplateRunLogLost, nil)

	response := h.call("ann", http.MethodGet, plan1Body, "")

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/log-lost","title":"The log was lost","status":404,`+
		`"detail":"This command's output was not stored.","request_id":"req-1"}`, response.Body.String())
}
