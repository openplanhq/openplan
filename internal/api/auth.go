package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authentication"
)

// authFailureBody is the single response every authentication failure renders.
// Distinguishing "bad state" from "expired code" from "nonce mismatch" would
// tell an attacker which check they tripped.
const authFailureBody = `<!doctype html><meta charset="utf-8"><title>Sign-in failed</title>` +
	`<p>Sign-in could not be completed. <a href="/v1/auth/login">Try again</a>.</p>`

// handleAuthLogin starts the flow. It makes no network call: the authorization
// endpoint comes from discovery the verifier already cached.
func (server *Server) handleAuthLogin(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")

	state, stateErr := authentication.NewRandomToken()
	nonce, nonceErr := authentication.NewRandomToken()
	if stateErr != nil || nonceErr != nil {
		server.failAuth(response, request, "auth login: failed to generate state/nonce token", "state_error", stateErr, "nonce_error", nonceErr)
		return
	}
	transaction := authentication.Transaction{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: authentication.GenerateVerifier(),
		ReturnTo:     authentication.SafeReturnTo(request.URL.Query().Get("return_to")),
	}

	sealed, err := authentication.SealTransaction(server.auth.Sealer, transaction)
	if err != nil {
		server.failAuth(response, request, "auth login: failed to seal transaction cookie", "error", err)
		return
	}
	authorizationURL, err := server.auth.Flow.AuthorizationURL(transaction.State, transaction.Nonce, transaction.CodeVerifier)
	if err != nil {
		server.failAuth(response, request, "auth login: failed to build authorization URL", "error", err)
		return
	}

	http.SetCookie(response, authentication.TransactionCookie(sealed, server.auth.SecureCookies))
	http.Redirect(response, request, authorizationURL, http.StatusFound)
}

// handleAuthCallback finishes the flow: redeem the code on the back channel,
// verify the ID token, and hand the browser a session cookie. It redirects
// rather than rendering, so the authorization code leaves the address bar and
// the browser history.
func (server *Server) handleAuthCallback(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	http.SetCookie(response, authentication.ClearedTransactionCookie(server.auth.SecureCookies))

	returnTo, err := server.completeSignIn(response, request)
	if err != nil {
		server.failAuth(response, request, "auth callback", "error", err)
		return
	}
	// The new cookie replaces any this browser held, so the session that one
	// names ends too: a later logout would revoke only the new session, and a
	// copy of the old cookie would go on working. Every failed sign-in has
	// returned by now, so none of them signs anyone out.
	if held, err := request.Cookie(authentication.SessionCookieName); err == nil && held.Value != "" {
		server.endSession(request.Context(), authentication.HashSessionID(held.Value), "auth callback: failed to revoke the previous session")
	}
	http.Redirect(response, request, authentication.SafeReturnTo(returnTo), http.StatusFound) //nolint:gosec // SafeReturnTo reduces return_to to a same-origin path
}

// completeSignIn checks the callback against the login it answers, redeems the
// code, verifies the ID token, and establishes the session, returning the
// login's return_to. Its error is for the log alone: the caller renders every
// failure as the same page, so no check can be told apart from another.
func (server *Server) completeSignIn(response http.ResponseWriter, request *http.Request) (string, error) {
	query := request.URL.Query()
	if query.Get("error") != "" {
		// %q escapes control characters, so the IdP's text cannot forge log lines.
		return "", fmt.Errorf("idp returned error=%q error_description=%q", query.Get("error"), query.Get("error_description"))
	}
	cookie, err := request.Cookie(authentication.TransactionCookieName)
	if err != nil || cookie.Value == "" {
		return "", errors.New("missing or unreadable transaction cookie")
	}
	transaction, err := authentication.OpenTransaction(server.auth.Sealer, cookie.Value)
	if err != nil {
		return "", fmt.Errorf("failed to open transaction cookie: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(transaction.State), []byte(query.Get("state"))) != 1 {
		return "", errors.New("state mismatch")
	}
	code := query.Get("code")
	if code == "" {
		return "", errors.New("no authorization code in callback")
	}

	rawIDToken, err := server.auth.Flow.Exchange(request.Context(), code, transaction.CodeVerifier)
	if err != nil {
		return "", fmt.Errorf("token exchange failed: %w", err)
	}
	verified, err := server.auth.Verifier.Verify(request.Context(), rawIDToken)
	if err != nil {
		return "", fmt.Errorf("id token verification failed: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(verified.Nonce), []byte(transaction.Nonce)) != 1 {
		return "", errors.New("nonce mismatch")
	}

	if err := server.establishSession(request.Context(), response, authentication.Session{
		Subject:           verified.Subject,
		Name:              verified.Name,
		PreferredUsername: verified.PreferredUsername,
		Email:             verified.Email,
		IDPSessionID:      verified.SessionID,
		IDToken:           rawIDToken,
	}, verified.DisplayName()); err != nil {
		return "", err
	}
	return transaction.ReturnTo, nil
}

// establishSession is the tail of a sign-in once the callback has verified the
// identity: project the user, mint the session row, hand the browser its
// cookie.
//
// identity supplies only the claim-bearing fields of the session — the caller
// fills Subject, Name, PreferredUsername, Email, the IdP's session id and the
// ID token. The lifetimes and the id hash are set here,
// because they are openplan's to decide rather than the caller's.
//
// The projection happens before the session exists, so that a session row
// implies a projected user rather than merely coinciding with one. That
// ordering is what makes "signed in at least once" a fact the grants UI can
// rely on instead of a hope.
//
// A failed projection fails the sign-in. It is tempting to log and continue, as
// a failed session touch does in the middleware, but the cases are not alike: a
// failed touch shortens a session that still works, whereas a failed projection
// would sign someone in who is then invisible to search and cannot be granted a
// role, with nothing anywhere saying why. It also costs nothing to be strict —
// this is a single-row upsert into the same database the session row is about
// to go into, so if it fails, the session write was going to fail too.
func (server *Server) establishSession(
	ctx context.Context,
	response http.ResponseWriter,
	identity authentication.Session,
	displayName string,
) error {
	if err := server.service.RecordSignIn(ctx, app.UserProfile{
		Sub:         identity.Subject,
		DisplayName: displayName,
		Email:       identity.Email,
	}); err != nil {
		return fmt.Errorf("failed to project signed-in user: %w", err)
	}

	sessionID, err := authentication.NewRandomToken()
	if err != nil {
		return fmt.Errorf("failed to generate session id: %w", err)
	}
	now := server.service.Clock.Now()
	session := identity
	session.IDHash = authentication.HashSessionID(sessionID)
	session.CreatedAt = now
	session.LastSeenAt = now
	// The IdP's token lifetime deliberately does not appear here. How long a
	// openplan session lasts is openplan's to decide; the token's exp bounded only
	// the authentication that just completed.
	session.AbsoluteExpiresAt = now.Add(server.auth.SessionAbsoluteTTL)

	if err := server.auth.Sessions.CreateSession(ctx, session); err != nil {
		return fmt.Errorf("failed to persist session: %w", err)
	}

	http.SetCookie(response, authentication.SessionCookie(sessionID, server.auth.SecureCookies))
	return nil
}

// handleAuthLogout revokes our session and sends the browser on to end the
// IdP's. Without that second half, logging out and back in silently returns
// the same user, because the provider's SSO session still stands.
//
// Revoking the row rather than only clearing the cookie is what makes logout
// real: a copy of the cookie taken beforehand stops working too.
//
// The URL it redirects to carries the raw ID token as id_token_hint, which is
// how RP-initiated logout is specified and what stops the provider interrupting
// with a confirmation page. That token is an identity assertion and nothing
// more — the middleware authenticates against the session store alone, so a
// copy read out of browser history or an access log opens nothing.
//
// It still redirects rather than returning the URL in a body, because a body
// would be readable by any script on the origin and there is no reason to hand
// the token to script. A Location header on a 303 is not script-readable, and
// http.Redirect writes no body for a POST.
func (server *Server) handleAuthLogout(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")

	var idTokenHint string
	if cookie, err := request.Cookie(authentication.SessionCookieName); err == nil && cookie.Value != "" {
		idHash := authentication.HashSessionID(cookie.Value)
		if session, err := server.auth.Sessions.SessionByHash(request.Context(), idHash); err == nil {
			idTokenHint = session.IDToken
		}
		server.endSession(request.Context(), idHash, "auth logout: failed to revoke session")
	}
	http.SetCookie(response, authentication.ClearedSessionCookie(server.auth.SecureCookies))

	destination := server.auth.PublicURL + "/"
	if idTokenHint != "" {
		if logoutURL := server.auth.Flow.EndSessionURL(idTokenHint, server.auth.PublicURL+"/"); logoutURL != "" {
			destination = logoutURL
		}
	}
	http.Redirect(response, request, destination, http.StatusSeeOther)
}

// endSession revokes the session stored under idHash, if one stands. A
// failure is logged as failure and goes no further: the browser loses that
// session's cookie either way, and the row outliving it is what the log says.
func (server *Server) endSession(ctx context.Context, idHash, failure string) {
	if err := server.auth.Sessions.RevokeSession(ctx, idHash, server.service.Clock.Now()); err != nil {
		slog.ErrorContext(ctx, failure, "error", err)
	}
}

// failAuth logs why a sign-in step failed, message and its fields as
// slog.Log takes them, then renders the one response every such failure gets.
func (server *Server) failAuth(response http.ResponseWriter, request *http.Request, message string, args ...any) {
	slog.WarnContext(request.Context(), message, args...)
	response.Header().Set("Content-Type", "text/html; charset=utf-8")
	response.WriteHeader(http.StatusUnauthorized)
	_, _ = response.Write([]byte(authFailureBody))
}
