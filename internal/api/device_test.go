package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/api"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/encryption"
)

// Signing a command line in. The command line asks for a pair of codes, a
// person approves the short one in a browser where they are already signed in,
// and the command line's next poll is answered with a session of its own.
//
// The clock starts at apptest.Now, 2026-11-29T12:00:00Z, and moves only when a
// test moves it.

// movableClock is the clock the server reads.
type movableClock struct{ now time.Time }

func (clock *movableClock) Now() time.Time { return clock.now }

func (clock *movableClock) advance(by time.Duration) { clock.now = clock.now.Add(by) }

// deviceAuthorizations is the table of waiting sign-ins, keyed by the hash of
// the device code, with the Postgres store's semantics.
type deviceAuthorizations struct {
	rows map[string]authentication.DeviceAuthorization
	// full, when set, refuses every new request, as the table at its cap does.
	full bool
}

func (d *deviceAuthorizations) CreateDeviceAuthorization(_ context.Context, authorization authentication.DeviceAuthorization) error {
	if d.full {
		return authentication.ErrTooManyDeviceAuthorizations
	}
	d.rows[authorization.DeviceCodeHash] = authorization
	return nil
}

func (d *deviceAuthorizations) PendingDeviceAuthorization(_ context.Context, userCode string, now time.Time) (authentication.DeviceAuthorization, error) {
	for _, row := range d.rows {
		if row.UserCode == userCode && row.Status == authentication.DeviceAuthorizationPending && now.Before(row.ExpiresAt) {
			return row, nil
		}
	}
	return authentication.DeviceAuthorization{}, authentication.ErrDeviceAuthorizationNotFound
}

func (d *deviceAuthorizations) DecideDeviceAuthorization(ctx context.Context, userCode string, decision authentication.DeviceAuthorization, now time.Time) error {
	row, err := d.PendingDeviceAuthorization(ctx, userCode, now)
	if err != nil {
		return err
	}
	row.Status = decision.Status
	row.Subject, row.Name, row.PreferredUsername, row.Email = decision.Subject, decision.Name, decision.PreferredUsername, decision.Email
	d.rows[row.DeviceCodeHash] = row
	return nil
}

// PollDeviceAuthorization hands a pending request back as it stood before this
// poll and notes the poll; a decided one is handed back once and removed.
func (d *deviceAuthorizations) PollDeviceAuthorization(_ context.Context, deviceCodeHash string, now time.Time) (authentication.DeviceAuthorization, error) {
	row, ok := d.rows[deviceCodeHash]
	if !ok || !now.Before(row.ExpiresAt) {
		return authentication.DeviceAuthorization{}, authentication.ErrDeviceAuthorizationNotFound
	}
	if row.Status != authentication.DeviceAuthorizationPending {
		delete(d.rows, deviceCodeHash)
		return row, nil
	}
	polled := row
	polled.LastPolledAt = now
	d.rows[deviceCodeHash] = polled
	return row, nil
}

// deviceCodes is what a command line is given when it starts a sign-in.
type deviceCodes struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// startDevice starts a sign-in from a machine called priya-macbook, with no
// session, as a command line does.
func (h *authHarness) startDevice(t *testing.T) deviceCodes {
	t.Helper()
	response := h.send(newRequest(http.MethodPost, "/v1/auth/device", `{"client_name":"priya-macbook"}`))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var codes deviceCodes
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &codes))
	return codes
}

// poll is the command line asking whether its sign-in was decided.
func (h *authHarness) poll(deviceCode string) *httptest.ResponseRecorder {
	return h.send(newRequest(http.MethodPost, "/v1/auth/device/token", `{"device_code":"`+deviceCode+`"}`))
}

// inBrowser sends method path from the browser session the cookie value names.
func (h *authHarness) inBrowser(cookie, method, path string) *httptest.ResponseRecorder {
	return h.send(newRequest(method, path, ""), &http.Cookie{Name: authentication.SessionCookieName, Value: cookie})
}

// approvedSession starts a sign-in, has uma approve it in her browser, and
// returns the session value the command line's poll is answered with.
func (h *authHarness) approvedSession(t *testing.T) string {
	t.Helper()
	h.givenSession("browser", "uma", "sid-1")
	codes := h.startDevice(t)
	approved := h.inBrowser("browser", http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/approve")
	require.Equal(t, http.StatusNoContent, approved.Code, approved.Body.String())
	response := h.poll(codes.DeviceCode)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Session string `json:"session"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	return body.Session
}

const (
	codeNotWaitingBody = `{"type":"about:blank","title":"Not Found","status":404,` +
		`"detail":"That code isn't waiting. It may have expired or been used already.","request_id":"req-1"}`
	signInPendingBody = `{"type":"https://openplan.run/problems/device-authorization-pending","title":"The sign-in is waiting for approval","status":409,` +
		`"detail":"Nobody has approved or denied the sign-in in a browser yet. Ask again after the interval.","request_id":"req-1"}`
)

func TestDeviceStart_GivesACodeToTypeAndWhereToTypeIt(t *testing.T) {
	h := newAuthHarness(t, nil)

	codes := h.startDevice(t)

	// Eight letters with no vowels, in two groups of four.
	assert.Regexp(t, `^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`, codes.UserCode)
	assert.Equal(t, "https://openplan.example/cli", codes.VerificationURI)
	assert.Equal(t, "https://openplan.example/cli?code="+codes.UserCode, codes.VerificationURIComplete)
}

func TestDeviceStart_SaysHowLongTheCodeLastsAndHowOftenToAsk(t *testing.T) {
	h := newAuthHarness(t, nil)

	codes := h.startDevice(t)

	// Ten minutes, and a poll every five seconds.
	assert.Equal(t, 600, codes.ExpiresIn)
	assert.Equal(t, 5, codes.Interval)
}

func TestDeviceStart_WithoutABodyStillStartsASignIn(t *testing.T) {
	h := newAuthHarness(t, nil)

	response := h.send(newRequest(http.MethodPost, "/v1/auth/device", ""))

	assert.Equal(t, http.StatusOK, response.Code)
}

func TestDeviceStart_WhenTooManySignInsAreWaitingIs503WithWhenToRetry(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.devices.full = true

	response := h.send(newRequest(http.MethodPost, "/v1/auth/device", ""))

	// Every waiting sign-in is gone within its ten minutes.
	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.Equal(t, "600", response.Header().Get("Retry-After"))
}

func TestDevicePoll_BeforeAnyoneDecidesSaysTheSignInIsPending(t *testing.T) {
	h := newAuthHarness(t, nil)
	codes := h.startDevice(t)

	response := h.poll(codes.DeviceCode)

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, signInPendingBody, response.Body.String())
}

func TestDevicePoll_SoonerThanTheIntervalIsToldToSlowDown(t *testing.T) {
	h := newAuthHarness(t, nil)
	codes := h.startDevice(t)
	h.poll(codes.DeviceCode)
	h.clock.advance(4 * time.Second)

	response := h.poll(codes.DeviceCode)

	assert.Equal(t, http.StatusTooManyRequests, response.Code)
	assert.Equal(t, "5", response.Header().Get("Retry-After"))
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/device-slow-down","title":"Polling too often","status":429,`+
		`"detail":"Wait the interval the start of the sign-in gave before asking again.","request_id":"req-1"}`, response.Body.String())
}

func TestDevicePoll_AtTheIntervalIsAnsweredAgain(t *testing.T) {
	h := newAuthHarness(t, nil)
	codes := h.startDevice(t)
	h.poll(codes.DeviceCode)
	h.clock.advance(5 * time.Second)

	response := h.poll(codes.DeviceCode)

	assert.JSONEq(t, signInPendingBody, response.Body.String())
}

func TestDevicePoll_WithACodeThatWasNeverGivenOutIs404(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.startDevice(t)

	response := h.poll("not-a-device-code")

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDevicePoll_WithoutACodeIs404(t *testing.T) {
	h := newAuthHarness(t, nil)

	response := h.send(newRequest(http.MethodPost, "/v1/auth/device/token", `{}`))

	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDevicePoll_AfterTheCodeExpiresIs404(t *testing.T) {
	h := newAuthHarness(t, nil)
	codes := h.startDevice(t)
	h.clock.advance(10 * time.Minute)

	response := h.poll(codes.DeviceCode)

	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDevicePoll_AfterApprovalGivesASessionThatEndsInSevenDaysIfUnused(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")
	codes := h.startDevice(t)
	h.inBrowser("browser", http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/approve")

	response := h.poll(codes.DeviceCode)

	// The earlier bound: idle (29 Nov + 7 days) beats absolute (+ 30 days).
	var body struct {
		Session          string `json:"session"`
		SessionExpiresAt string `json:"session_expires_at"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	assert.Equal(t, "2026-12-06T12:00:00Z", body.SessionExpiresAt)
	assert.NotEmpty(t, body.Session)
}

func TestDevicePoll_TheSessionItGivesIsTheApproversOwnIdentity(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)

	response := h.meWithSession(session)

	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"sub":"uma","display_name":"Uma","email":"uma@example.com",`+
		`"global_capabilities":{"can_create_stack":false,"can_manage_templates":false,"can_manage_platform_access":false},`+
		`"tenant_id":"tenant-1","session_expires_at":"2026-12-06T12:00:00Z"}`, response.Body.String())
}

func TestDevicePoll_ADeviceCodeGivesItsSessionOnce(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")
	codes := h.startDevice(t)
	h.inBrowser("browser", http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/approve")
	h.poll(codes.DeviceCode)

	response := h.poll(codes.DeviceCode)

	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDevicePoll_AfterDenialSaysTheSignInWasDenied(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")
	codes := h.startDevice(t)
	h.inBrowser("browser", http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/deny")

	response := h.poll(codes.DeviceCode)

	assert.Equal(t, http.StatusConflict, response.Code)
	assert.JSONEq(t, `{"type":"https://openplan.run/problems/device-authorization-denied","title":"The sign-in was denied","status":409,`+
		`"detail":"The sign-in was denied in the browser. Start again if that was a mistake.","request_id":"req-1"}`, response.Body.String())
}

func TestDeviceCode_ShowsTheBrowserWhichMachineAskedAndWhatApprovingHandsOut(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")
	codes := h.startDevice(t)

	response := h.inBrowser("browser", http.MethodGet, "/v1/auth/device/codes/"+codes.UserCode)

	// Asked at 12:00, waiting until 12:10; the session would last 30 days
	// (2592000 s) at most and 7 days (604800 s) unused.
	assert.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"user_code":"`+codes.UserCode+`","client_name":"priya-macbook",`+
		`"created_at":"2026-11-29T12:00:00Z","expires_at":"2026-11-29T12:10:00Z",`+
		`"session_absolute_seconds":2592000,"session_idle_seconds":604800}`, response.Body.String())
}

func TestDeviceCode_IsFoundHoweverThePersonTypedIt(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")
	h.devices.rows["hash-1"] = authentication.DeviceAuthorization{
		DeviceCodeHash: "hash-1", UserCode: "WDJBMJHT", ClientName: "priya-macbook",
		Status:    authentication.DeviceAuthorizationPending,
		CreatedAt: apptest.Now, ExpiresAt: apptest.Now.Add(10 * time.Minute),
	}

	response := h.inBrowser("browser", http.MethodGet, "/v1/auth/device/codes/wdjbmjht")

	assert.Equal(t, http.StatusOK, response.Code)
}

func TestDeviceCode_ThatNamesNoWaitingSignInIs404(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")

	response := h.inBrowser("browser", http.MethodGet, "/v1/auth/device/codes/WDJB-MJHT")

	assert.Equal(t, http.StatusNotFound, response.Code)
	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDeviceCode_ThatCouldNotBeACodeIs404(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")

	response := h.inBrowser("browser", http.MethodGet, "/v1/auth/device/codes/12345678")

	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDeviceCode_AfterItExpiresCanNoLongerBeApproved(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")
	codes := h.startDevice(t)
	h.clock.advance(10 * time.Minute)
	// The browser's own session is an hour from idle, so it is still live.

	response := h.inBrowser("browser", http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/approve")

	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDeviceCode_IsDecidedOnce(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.givenSession("browser", "uma", "sid-1")
	codes := h.startDevice(t)
	h.inBrowser("browser", http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/deny")

	response := h.inBrowser("browser", http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/approve")

	assert.JSONEq(t, codeNotWaitingBody, response.Body.String())
}

func TestDeviceCode_WithoutASessionIs401(t *testing.T) {
	routes := map[string]string{
		"/v1/auth/device/codes/WDJB-MJHT":         http.MethodGet,
		"/v1/auth/device/codes/WDJB-MJHT/approve": http.MethodPost,
		"/v1/auth/device/codes/WDJB-MJHT/deny":    http.MethodPost,
	}
	for path, method := range routes {
		t.Run(method+" "+path, func(t *testing.T) {
			h := newAuthHarness(t, nil)

			response := h.send(newRequest(method, path, ""))

			assert.Equal(t, http.StatusUnauthorized, response.Code)
			assert.JSONEq(t, unauthorizedBody, response.Body.String())
		})
	}
}

// Otherwise a command line could approve its own next sign-in, and so stay
// signed in past its 30 days with no browser involved again.
func TestDeviceCode_ACommandLinesSessionCannotApproveASignIn(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)
	codes := h.startDevice(t)

	response := h.inBrowser(session, http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/approve")

	assert.Equal(t, http.StatusForbidden, response.Code)
	assert.JSONEq(t, `{"type":"about:blank","title":"Forbidden","status":403,`+
		`"detail":"A command line's session can't approve a sign-in. Open this in a browser.","request_id":"req-1"}`, response.Body.String())
}

func TestDeviceCode_ACommandLinesRefusedApprovalLeavesTheSignInWaiting(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)
	codes := h.startDevice(t)

	h.inBrowser(session, http.MethodPost, "/v1/auth/device/codes/"+codes.UserCode+"/approve")

	assert.JSONEq(t, signInPendingBody, h.poll(codes.DeviceCode).Body.String())
}

// A browser's session would be dead an hour after its last request.
func TestCLISession_OutlivesABrowsersIdleBound(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)
	h.clock.advance(6 * 24 * time.Hour)

	response := h.meWithSession(session)

	assert.Equal(t, http.StatusOK, response.Code)
}

func TestCLISession_EndsAfterSevenDaysUnused(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)
	h.clock.advance(7 * 24 * time.Hour)

	response := h.meWithSession(session)

	assert.Equal(t, http.StatusUnauthorized, response.Code)
}

func TestCLISession_EndsAfterThirtyDaysHoweverOftenItIsUsed(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)
	// Used every six days, so never idle for seven: days 6, 12, 18, 24.
	for range 4 {
		h.clock.advance(6 * 24 * time.Hour)
		require.Equal(t, http.StatusOK, h.meWithSession(session).Code)
	}
	h.clock.advance(6 * 24 * time.Hour)

	response := h.meWithSession(session)

	assert.Equal(t, http.StatusUnauthorized, response.Code)
}

func TestCLISession_LogoutEndsIt(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)

	h.inBrowser(session, http.MethodPost, "/v1/auth/logout")

	assert.Equal(t, http.StatusUnauthorized, h.meWithSession(session).Code)
}

func TestCLISession_SurvivesTheLogoutOfTheBrowserThatApprovedIt(t *testing.T) {
	h := newAuthHarness(t, nil)
	session := h.approvedSession(t)

	h.inBrowser("browser", http.MethodPost, "/v1/auth/logout")

	assert.Equal(t, http.StatusOK, h.meWithSession(session).Code)
}

// A logout token that names a browser by sid is about that browser. The
// fallback for a sid that matches nothing reaches browser sessions without
// one, not a command line, which never has one.
func TestCLISession_SurvivesABackchannelLogoutThatNamesABrowser(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	session := h.approvedSession(t)

	h.send(postLogoutToken("logout_token=token-sid-9"))

	assert.Equal(t, http.StatusOK, h.meWithSession(session).Code)
}

func TestCLISession_EndsOnABackchannelLogoutOfThePerson(t *testing.T) {
	h := newAuthHarness(t, umasTokens)
	session := h.approvedSession(t)

	h.send(postLogoutToken("logout_token=token-no-sid"))

	assert.Equal(t, http.StatusUnauthorized, h.meWithSession(session).Code)
}

func TestWithAuth_DeviceSignInWithoutCLISessionBoundsPanics(t *testing.T) {
	world := apptest.NewWorld(t)
	provider := &idp{subject: "uma"}
	sealer, err := encryption.NewCipher(strings.Repeat("k", 32))
	require.NoError(t, err)
	config := api.AuthConfig{
		Flow: provider, Verifier: provider, Sealer: sealer, PublicURL: "https://openplan.example",
		Sessions:           &sessions{rows: map[string]authentication.Session{}},
		SessionAbsoluteTTL: 8 * time.Hour, SessionIdleTTL: time.Hour,
		DeviceAuthorizations: &deviceAuthorizations{rows: map[string]authentication.DeviceAuthorization{}},
	}

	assert.Panics(t, func() {
		api.NewAuthenticatedServer(world.Service, apptest.Tenant, false, api.WithAuth(config))
	})
}
