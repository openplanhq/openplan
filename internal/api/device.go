package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authentication"
)

// The device flow's five routes. Two are the command line's and need no
// session: it has none yet, and the device code it holds is the credential.
// Three are the browser's and need one, since approving is how a person lends
// their identity to the command line that asked.

// deviceUserCodeAttempts is how many codes a start mints before giving up.
// One clash needs a code already waiting among 2.6e10, so a second is a bug
// or a broken random source, not bad luck.
const deviceUserCodeAttempts = 3

type startDeviceAuthorizationRequest struct {
	// ClientName is the machine the command line runs on, for the person who
	// approves to recognise. Optional.
	ClientName string `json:"client_name"`
}

// startDeviceAuthorizationResponse is RFC 8628's device authorization
// response, by its field names.
type startDeviceAuthorizationResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// handleStartDeviceAuthorization gives a command line its pair of codes.
func (server *Server) handleStartDeviceAuthorization(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	var body startDeviceAuthorizationRequest
	if !decodeOptionalRequestBody(response, request, &body) {
		return
	}

	deviceCode, err := authentication.NewRandomToken()
	if err != nil {
		writeInternalError(response, fmt.Errorf("start device authorization: generate device code: %w", err))
		return
	}
	now := server.service.Clock.Now()
	authorization := authentication.DeviceAuthorization{
		DeviceCodeHash: authentication.HashSessionID(deviceCode),
		ClientName:     authentication.NormalizeDeviceClientName(body.ClientName),
		Status:         authentication.DeviceAuthorizationPending,
		CreatedAt:      now,
		ExpiresAt:      now.Add(authentication.DeviceAuthorizationTTL),
	}
	for attempt := 1; ; attempt++ {
		authorization.UserCode, err = authentication.NewDeviceUserCode()
		if err != nil {
			writeInternalError(response, fmt.Errorf("start device authorization: generate user code: %w", err))
			return
		}
		err = server.auth.DeviceAuthorizations.CreateDeviceAuthorization(request.Context(), authorization)
		if !errors.Is(err, authentication.ErrDeviceUserCodeTaken) || attempt == deviceUserCodeAttempts {
			break
		}
	}
	switch {
	case errors.Is(err, authentication.ErrTooManyDeviceAuthorizations):
		response.Header().Set("Retry-After", strconv.Itoa(int(authentication.DeviceAuthorizationTTL.Seconds())))
		writeProblem(response, blankProblem(http.StatusServiceUnavailable,
			"Too many sign-ins from a command line are waiting to be approved. Try again in a few minutes."))
		return
	case err != nil:
		writeInternalError(response, fmt.Errorf("start device authorization: %w", err))
		return
	}

	userCode := authentication.FormatDeviceUserCode(authorization.UserCode)
	verificationURI := server.auth.PublicURL + "/cli"
	writeJSON(response, http.StatusOK, startDeviceAuthorizationResponse{
		DeviceCode:              deviceCode,
		UserCode:                userCode,
		VerificationURI:         verificationURI,
		VerificationURIComplete: verificationURI + "?code=" + userCode,
		ExpiresIn:               int(authentication.DeviceAuthorizationTTL.Seconds()),
		Interval:                int(authentication.DevicePollInterval.Seconds()),
	})
}

type deviceTokenRequest struct {
	DeviceCode string `json:"device_code"`
}

type deviceTokenResponse struct {
	// Session is the value of the openplan_session cookie the command line
	// sends from now on. It is the session, so it is shown once, here.
	Session string `json:"session"`
	// SessionExpiresAt is when the session ends if it is never used again.
	SessionExpiresAt string `json:"session_expires_at"`
}

// handleDeviceToken answers a command line's poll: not yet, slow down, no, or
// the session a person approved.
func (server *Server) handleDeviceToken(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	var body deviceTokenRequest
	if !decodeRequestBody(response, request, &body) {
		return
	}
	if body.DeviceCode == "" {
		writeDeviceAuthorizationNotFound(response)
		return
	}

	now := server.service.Clock.Now()
	authorization, err := server.auth.DeviceAuthorizations.PollDeviceAuthorization(
		request.Context(), authentication.HashSessionID(body.DeviceCode), now)
	if errors.Is(err, authentication.ErrDeviceAuthorizationNotFound) {
		writeDeviceAuthorizationNotFound(response)
		return
	}
	if err != nil {
		writeInternalError(response, fmt.Errorf("device token: %w", err))
		return
	}

	switch authorization.Status {
	case authentication.DeviceAuthorizationApproved:
		server.signInDevice(response, request, authorization, now)
	case authentication.DeviceAuthorizationDenied:
		writeProblem(response, problemDocument{
			Type: problemTypeURI("device-authorization-denied"), Title: "The sign-in was denied",
			Status: http.StatusConflict, Detail: "The sign-in was denied in the browser. Start again if that was a mistake.",
		})
	case authentication.DeviceAuthorizationPending:
		if !authorization.LastPolledAt.IsZero() && now.Sub(authorization.LastPolledAt) < authentication.DevicePollInterval {
			response.Header().Set("Retry-After", strconv.Itoa(int(authentication.DevicePollInterval.Seconds())))
			writeProblem(response, problemDocument{
				Type: problemTypeURI("device-slow-down"), Title: "Polling too often",
				Status: http.StatusTooManyRequests, Detail: "Wait the interval the start of the sign-in gave before asking again.",
			})
			return
		}
		writeProblem(response, problemDocument{
			Type: problemTypeURI("device-authorization-pending"), Title: "The sign-in is waiting for approval",
			Status: http.StatusConflict, Detail: "Nobody has approved or denied the sign-in in a browser yet. Ask again after the interval.",
		})
	default:
		// The table's check constraint allows no other status.
		writeInternalError(response, fmt.Errorf("device token: unknown status %q", authorization.Status))
	}
}

// signInDevice mints the command line's session from the identity its
// approver lent it, and answers the poll with it.
//
// The poll that got here has already removed the request, which is what makes
// a device code redeem once. If the session then fails to store, the sign-in
// is lost and the command line starts again: the alternative, storing before
// removing, could answer two polls with two sessions.
func (server *Server) signInDevice(
	response http.ResponseWriter,
	request *http.Request,
	authorization authentication.DeviceAuthorization,
	now time.Time,
) {
	sessionID, err := authentication.NewRandomToken()
	if err != nil {
		writeInternalError(response, fmt.Errorf("device token: generate session id: %w", err))
		return
	}
	session := authentication.Session{
		IDHash:            authentication.HashSessionID(sessionID),
		Kind:              authentication.SessionKindCLI,
		Label:             authorization.ClientName,
		Subject:           authorization.Subject,
		Name:              authorization.Name,
		PreferredUsername: authorization.PreferredUsername,
		Email:             authorization.Email,
		// No IdP session id and no ID token. This session was not made by a
		// sign-in at the provider, so there is none of either to keep, and
		// ending it never needs the provider.
		CreatedAt:         now,
		LastSeenAt:        now,
		AbsoluteExpiresAt: now.Add(server.auth.CLISessionAbsoluteTTL),
	}
	if err := server.auth.Sessions.CreateSession(request.Context(), session); err != nil {
		writeInternalError(response, fmt.Errorf("device token: persist session: %w", err))
		return
	}
	writeJSON(response, http.StatusOK, deviceTokenResponse{
		Session:          sessionID,
		SessionExpiresAt: session.ExpiresAt(server.auth.CLISessionIdleTTL).UTC().Format(time.RFC3339),
	})
}

type deviceAuthorizationResponse struct {
	UserCode   string `json:"user_code"`
	ClientName string `json:"client_name"`
	CreatedAt  string `json:"created_at"`
	ExpiresAt  string `json:"expires_at"`
	// The two bounds of the session approving would create, so the person
	// approving knows what they hand out.
	SessionAbsoluteSeconds int `json:"session_absolute_seconds"`
	SessionIdleSeconds     int `json:"session_idle_seconds"`
}

// handleGetDeviceAuthorization is what the confirmation page shows before a
// person decides: which machine asked, and when.
func (server *Server) handleGetDeviceAuthorization(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	userCode, ok := server.deviceUserCode(response, request)
	if !ok {
		return
	}
	authorization, err := server.auth.DeviceAuthorizations.PendingDeviceAuthorization(
		request.Context(), userCode, server.service.Clock.Now())
	if errors.Is(err, authentication.ErrDeviceAuthorizationNotFound) {
		writeDeviceAuthorizationNotFound(response)
		return
	}
	if err != nil {
		writeInternalError(response, fmt.Errorf("get device authorization: %w", err))
		return
	}
	writeJSON(response, http.StatusOK, deviceAuthorizationResponse{
		UserCode:               authentication.FormatDeviceUserCode(authorization.UserCode),
		ClientName:             authorization.ClientName,
		CreatedAt:              authorization.CreatedAt.UTC().Format(time.RFC3339),
		ExpiresAt:              authorization.ExpiresAt.UTC().Format(time.RFC3339),
		SessionAbsoluteSeconds: int(server.auth.CLISessionAbsoluteTTL.Seconds()),
		SessionIdleSeconds:     int(server.auth.CLISessionIdleTTL.Seconds()),
	})
}

// handleApproveDeviceAuthorization lends the caller's identity to the command
// line that holds the request's device code.
func (server *Server) handleApproveDeviceAuthorization(response http.ResponseWriter, request *http.Request) {
	server.decideDeviceAuthorization(response, request, authentication.DeviceAuthorizationApproved)
}

// handleDenyDeviceAuthorization ends a request, so the command line stops
// waiting and is told no.
func (server *Server) handleDenyDeviceAuthorization(response http.ResponseWriter, request *http.Request) {
	server.decideDeviceAuthorization(response, request, authentication.DeviceAuthorizationDenied)
}

func (server *Server) decideDeviceAuthorization(
	response http.ResponseWriter,
	request *http.Request,
	status authentication.DeviceAuthorizationStatus,
) {
	response.Header().Set("Cache-Control", "no-store")
	userCode, ok := server.deviceUserCode(response, request)
	if !ok {
		return
	}
	principal, _ := authentication.PrincipalFromContext(request.Context())
	decision := authentication.DeviceAuthorization{Status: status}
	if status == authentication.DeviceAuthorizationApproved {
		decision.Subject = principal.Subject
		decision.Name = principal.Name
		decision.PreferredUsername = principal.PreferredUsername
		decision.Email = principal.Email
	}
	err := server.auth.DeviceAuthorizations.DecideDeviceAuthorization(
		request.Context(), userCode, decision, server.service.Clock.Now())
	if errors.Is(err, authentication.ErrDeviceAuthorizationNotFound) {
		writeDeviceAuthorizationNotFound(response)
		return
	}
	if err != nil {
		writeInternalError(response, fmt.Errorf("decide device authorization: %w", err))
		return
	}
	response.WriteHeader(http.StatusNoContent)
}

// deviceUserCode is the guard the browser's three routes share: the caller is
// a person in a browser, and the path names something that could be a code.
//
// Only a browser's session may look at or decide a request. If a command
// line's session could approve one, it could approve its own next sign-in and
// so outlive its absolute bound for ever, with no browser and no provider
// involved again.
func (server *Server) deviceUserCode(response http.ResponseWriter, request *http.Request) (string, bool) {
	principal, ok := authentication.PrincipalFromContext(request.Context())
	if !ok {
		writeAppError(response, app.ErrUnauthenticated)
		return "", false
	}
	if principal.SessionKind == authentication.SessionKindCLI {
		writeProblem(response, blankProblem(http.StatusForbidden,
			"A command line's session can't approve a sign-in. Open this in a browser."))
		return "", false
	}
	userCode, ok := authentication.NormalizeDeviceUserCode(request.PathValue("user_code"))
	if !ok {
		writeDeviceAuthorizationNotFound(response)
		return "", false
	}
	return userCode, true
}

// writeDeviceAuthorizationNotFound is the one answer for a code that names no
// waiting request, whichever way it came not to: never given out, expired,
// already decided or already used.
func writeDeviceAuthorizationNotFound(response http.ResponseWriter) {
	writeProblem(response, blankProblem(http.StatusNotFound,
		"That code isn't waiting. It may have expired or been used already."))
}
