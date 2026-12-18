package githubapp_test

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/githubapp"
)

// bearerJWT returns the three segments of the App JWT a request carried.
func bearerJWT(t *testing.T, request sentRequest) []string {
	t.Helper()
	assertion, ok := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	require.True(t, ok, "Authorization is not a Bearer token")
	segments := strings.Split(assertion, ".")
	require.Len(t, segments, 3)
	return segments
}

// decodeSegment reads a JWT segment directly rather than through the JWT
// library the client signs with, so these tests do not trust the code under test.
func decodeSegment(t *testing.T, segment string) map[string]any {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	require.NoError(t, err)
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var fields map[string]any
	require.NoError(t, decoder.Decode(&fields))
	return fields
}

func numericClaim(t *testing.T, claims map[string]any, name string) int64 {
	t.Helper()
	number, ok := claims[name].(json.Number)
	require.True(t, ok, "claim %s is not a number", name)
	value, err := number.Int64()
	require.NoError(t, err)
	return value
}

func installationLookup(client *githubapp.Client) error {
	_, err := client.InstallationForRepo(context.Background(), "acme", "infra")
	return err
}

func tokenMint(client *githubapp.Client) error {
	_, err := client.MintToken(context.Background(), 42, "infra")
	return err
}

func TestInstallationForRepoAsksGitHubForTheRepositorysInstallationAsTheApp(t *testing.T) {
	client, sent := clientServedBy(t, respond(http.StatusOK, `{"id": 42}`))

	_, err := client.InstallationForRepo(context.Background(), "acme", "infra")

	require.NoError(t, err)
	require.Len(t, *sent, 1)
	request := (*sent)[0]
	assert.Equal(t, http.MethodGet, request.Method)
	assert.Equal(t, "https://api.github.com/repos/acme/infra/installation", request.URL)
	assert.Equal(t, "application/vnd.github+json", request.Header.Get("Accept"))
	assert.Equal(t, "2022-11-28", request.Header.Get("X-GitHub-Api-Version"))
	assert.Empty(t, request.Body)
	bearerJWT(t, request)
}

func TestInstallationForRepoReturnsTheInstallationID(t *testing.T) {
	client, _ := clientServedBy(t, respond(http.StatusOK, `{"id": 42, "account": {"login": "acme"}}`))

	id, err := client.InstallationForRepo(context.Background(), "acme", "infra")

	require.NoError(t, err)
	assert.Equal(t, int64(42), id)
}

func TestInstallationForRepoReportsANotFoundRepositoryAsAppNotInstalled(t *testing.T) {
	// Callers treat this as permanent and tell the user to install the App;
	// the message names the repository so they know where.
	client, _ := clientServedBy(t, respond(http.StatusNotFound, `{"message": "Not Found"}`))

	_, err := client.InstallationForRepo(context.Background(), "acme", "infra")

	require.ErrorIs(t, err, githubapp.ErrAppNotInstalled)
	assert.Contains(t, err.Error(), "acme/infra")
}

func TestMintTokenRequestsAReadOnlyTokenForTheOneRepository(t *testing.T) {
	// An installation may cover hundreds of repositories with write access;
	// the request must narrow the token to one repository's contents, read-only.
	client, sent := clientServedBy(t, respond(http.StatusCreated, `{"token": "ghs_example", "expires_at": "2026-11-29T13:00:00Z"}`))

	_, err := client.MintToken(context.Background(), 42, "infra")

	require.NoError(t, err)
	require.Len(t, *sent, 1)
	request := (*sent)[0]
	assert.Equal(t, http.MethodPost, request.Method)
	assert.Equal(t, "https://api.github.com/app/installations/42/access_tokens", request.URL)
	assert.Equal(t, "application/vnd.github+json", request.Header.Get("Accept"))
	assert.Equal(t, "2022-11-28", request.Header.Get("X-GitHub-Api-Version"))
	assert.Equal(t, "application/json", request.Header.Get("Content-Type"))
	assert.JSONEq(t, `{"repositories": ["infra"], "permissions": {"contents": "read"}}`, string(request.Body))
	bearerJWT(t, request)
}

func TestMintTokenReturnsTheTokenAndTheExpiryGitHubStated(t *testing.T) {
	client, _ := clientServedBy(t, respond(http.StatusCreated, `{"token": "ghs_example", "expires_at": "2026-11-29T13:00:00Z"}`))

	token, err := client.MintToken(context.Background(), 42, "infra")

	require.NoError(t, err)
	assert.Equal(t, githubapp.Token{Value: "ghs_example", ExpiresAt: time.Date(2026, 11, 29, 13, 0, 0, 0, time.UTC)}, token)
}

func TestMintTokenNormalisesAnOffsetExpiryToUTC(t *testing.T) {
	// 14:00 at +01:00 is 13:00 UTC; the result is compared in UTC throughout.
	client, _ := clientServedBy(t, respond(http.StatusCreated, `{"token": "ghs_example", "expires_at": "2026-11-29T14:00:00+01:00"}`))

	token, err := client.MintToken(context.Background(), 42, "infra")

	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 11, 29, 13, 0, 0, 0, time.UTC), token.ExpiresAt)
}

func TestMintTokenAcceptsA200AsWellAsA201(t *testing.T) {
	client, _ := clientServedBy(t, respond(http.StatusOK, `{"token": "ghs_example", "expires_at": "2026-11-29T13:00:00Z"}`))

	token, err := client.MintToken(context.Background(), 42, "infra")

	require.NoError(t, err)
	assert.Equal(t, "ghs_example", token.Value)
}

func TestAppJWTIsSignedRS256WithTheAppsKey(t *testing.T) {
	client, sent := clientServedBy(t, respond(http.StatusOK, `{"id": 42}`))
	_, err := client.InstallationForRepo(context.Background(), "acme", "infra")
	require.NoError(t, err)

	segments := bearerJWT(t, (*sent)[0])
	header := decodeSegment(t, segments[0])
	signature, err := base64.RawURLEncoding.DecodeString(segments[2])
	require.NoError(t, err)
	digest := sha256.Sum256([]byte(segments[0] + "." + segments[1]))

	assert.Equal(t, "RS256", header["alg"])
	assert.NoError(t, rsa.VerifyPKCS1v15(&appKey().PublicKey, crypto.SHA256, digest[:], signature))
}

func TestAppJWTIdentifiesTheAppAsIssuer(t *testing.T) {
	client, sent := clientServedBy(t, respond(http.StatusOK, `{"id": 42}`))
	_, err := client.InstallationForRepo(context.Background(), "acme", "infra")
	require.NoError(t, err)

	claims := decodeSegment(t, bearerJWT(t, (*sent)[0])[1])

	assert.Equal(t, appID, claims["iss"])
}

func TestAppJWTIsBackdatedAMinuteAndExpiresNineMinutesOut(t *testing.T) {
	// GitHub rejects an exp more than ten minutes past iat and an iat in its
	// future. Backdating iat by one minute absorbs a fast host clock; exp at
	// nine minutes leaves the request headroom under the ten-minute cap. The
	// claims are whole seconds, so each must fall within the call's window.
	client, sent := clientServedBy(t, respond(http.StatusOK, `{"id": 42}`))
	before := time.Now()
	_, err := client.InstallationForRepo(context.Background(), "acme", "infra")
	after := time.Now()
	require.NoError(t, err)

	claims := decodeSegment(t, bearerJWT(t, (*sent)[0])[1])
	issuedAt := numericClaim(t, claims, "iat")
	expiresAt := numericClaim(t, claims, "exp")

	assert.GreaterOrEqual(t, issuedAt, before.Add(-time.Minute).Unix())
	assert.LessOrEqual(t, issuedAt, after.Add(-time.Minute).Unix())
	assert.GreaterOrEqual(t, expiresAt, before.Add(9*time.Minute).Unix())
	assert.LessOrEqual(t, expiresAt, after.Add(9*time.Minute).Unix())
}

func TestGitHubFailuresReturnExactlyTheirCause(t *testing.T) {
	// Each message is matched whole: these errors reach logs, so nothing may
	// ride along with the cause -- not the App JWT, not a token. None is
	// ErrAppNotInstalled either: callers retry every other failure as
	// transient, and must not tell a user to install an App that is installed
	// because GitHub had an outage.
	cases := []struct {
		name   string
		call   func(*githubapp.Client) error
		status int
		body   string
		want   string
	}{
		{"an unauthorized installation lookup reports its status and message", installationLookup, http.StatusUnauthorized, `{"message": "Bad credentials"}`, `resolve installation: unexpected status 401 Unauthorized: {"message": "Bad credentials"}`},
		{"a failing installation lookup reports its status", installationLookup, http.StatusBadGateway, "upstream down", "resolve installation: unexpected status 502 Bad Gateway: upstream down"},
		{"an installation response with no id is refused", installationLookup, http.StatusOK, `{}`, "resolve installation: response carried no id"},
		{"an unauthorized mint reports its status and message", tokenMint, http.StatusUnauthorized, `{"message": "Bad credentials"}`, `mint installation token: unexpected status 401 Unauthorized: {"message": "Bad credentials"}`},
		{"a mint for a missing installation reports its status", tokenMint, http.StatusNotFound, `{"message": "Not Found"}`, `mint installation token: unexpected status 404 Not Found: {"message": "Not Found"}`},
		{"a failing mint reports its status", tokenMint, http.StatusServiceUnavailable, "try later", "mint installation token: unexpected status 503 Service Unavailable: try later"},
		{"a mint response with no token is refused", tokenMint, http.StatusCreated, `{"expires_at": "2026-11-29T13:00:00Z"}`, "mint installation token: response carried no token"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := clientServedBy(t, respond(tc.status, tc.body))

			err := tc.call(client)

			require.EqualError(t, err, tc.want)
			assert.NotErrorIs(t, err, githubapp.ErrAppNotInstalled)
		})
	}
}

func TestUnreadableGitHubResponsesFailAsDecodeErrors(t *testing.T) {
	// The tail of each message is the JSON or time package's own wording, so
	// only our prefix is matched.
	cases := []struct {
		name   string
		call   func(*githubapp.Client) error
		status int
		body   string
		want   string
	}{
		{"a malformed installation response is a decode failure", installationLookup, http.StatusOK, `{"id": `, "decode installation: "},
		{"a malformed mint response is a decode failure", tokenMint, http.StatusCreated, `not json`, "decode installation token: "},
		{"a mint response with an unreadable expiry is refused", tokenMint, http.StatusCreated, `{"token": "ghs_example", "expires_at": "in an hour"}`, "parse installation token expiry: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := clientServedBy(t, respond(tc.status, tc.body))

			err := tc.call(client)

			require.ErrorContains(t, err, tc.want)
			assert.NotErrorIs(t, err, githubapp.ErrAppNotInstalled)
		})
	}
}

func TestMintErrorsNeverCarryTheTokenGitHubSent(t *testing.T) {
	// A response can hold a live token and still fail to decode. The token
	// must not reach the error, and through it a log.
	cases := []struct {
		name string
		body string
	}{
		{"a token beside an unreadable expiry stays out of the error", `{"token": "ghs_leaked", "expires_at": "in an hour"}`},
		{"a token beside a mistyped expiry stays out of the error", `{"token": "ghs_leaked", "expires_at": 3600}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := clientServedBy(t, respond(http.StatusCreated, tc.body))

			err := tokenMint(client)

			require.Error(t, err)
			assert.NotContains(t, err.Error(), "ghs_leaked")
		})
	}
}

func TestAnUnreachableGitHubIsNotReportedAsAppNotInstalled(t *testing.T) {
	// No response means no status: in particular not the 404 that would
	// make the failure permanent. The message is matched whole so the App
	// JWT cannot ride along with the transport error.
	err := installationLookup(unreachableClient())

	require.EqualError(t, err, `github request failed: Get "https://api.github.com/repos/acme/infra/installation": connection refused`)
	assert.NotErrorIs(t, err, githubapp.ErrAppNotInstalled)
}

func TestErrorBodiesAreCutAt512Bytes(t *testing.T) {
	// A hostile or broken response must not flood a log through the error
	// string: exactly the first 512 bytes of the body survive.
	kept := strings.Repeat("k", 512)
	cases := []struct {
		name string
		call func(*githubapp.Client) error
	}{
		{"installation lookup", installationLookup},
		{"token mint", tokenMint},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := clientServedBy(t, respond(http.StatusInternalServerError, kept+"DROPPED"))

			err := tc.call(client)

			require.Error(t, err)
			assert.True(t, strings.HasSuffix(err.Error(), ": "+kept), "error does not end with the first 512 bytes of the body")
		})
	}
}

// MintToken hands its Token out, so whatever holds one can be logged with any
// verb without printing the token.
func TestATokenNeverFormatsItsValue(t *testing.T) {
	holder := struct{ Token githubapp.Token }{githubapp.Token{Value: "ghs_example", ExpiresAt: time.Date(2026, 11, 29, 13, 0, 0, 0, time.UTC)}}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		t.Run(verb, func(t *testing.T) {
			formatted := fmt.Sprintf(verb, holder)

			assert.NotContains(t, formatted, "ghs_example")
			assert.Contains(t, formatted, "[REDACTED]")
		})
	}
}
