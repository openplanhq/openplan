package githubapp_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/githubapp"
)

// fakeGitHub answers the two App endpoints: every repository is covered by
// installation 7, and each mint returns a new token, numbered in order, that
// expires tokenLifetime after the real current time.
//
// The expiries are relative to the real clock because TokenSource reads
// time.Now itself. Each test keeps its expiry minutes away from the
// five-minute margin so it cannot flake; the exact boundary needs a clock seam.
type fakeGitHub struct {
	tokenLifetime      time.Duration
	installationStatus int
	mints              int
}

func (fake *fakeGitHub) serve(writer http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodGet:
		writer.WriteHeader(fake.installationStatus)
		_, _ = fmt.Fprint(writer, `{"id": 7}`)
	case http.MethodPost:
		fake.mints++
		writer.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(writer, `{"token": "token-%d", "expires_at": %q}`, fake.mints, time.Now().Add(fake.tokenLifetime).UTC().Format(time.RFC3339))
	}
}

func tokenSourceServedBy(t *testing.T, fake *fakeGitHub) (*githubapp.TokenSource, *[]sentRequest) {
	t.Helper()
	client, sent := clientServedBy(t, fake.serve)
	return githubapp.NewTokenSource(client), sent
}

func requestLines(sent []sentRequest) []string {
	lines := make([]string, 0, len(sent))
	for _, request := range sent {
		lines = append(lines, request.Method+" "+request.URL)
	}
	return lines
}

func TestANilTokenSourceYieldsNoCredential(t *testing.T) {
	// A deployment with no GitHub App configured holds a nil source and must
	// keep cloning public repositories unauthenticated.
	var source *githubapp.TokenSource

	token, err := source.Token(context.Background(), "acme", "infra")

	require.NoError(t, err)
	assert.Empty(t, token)
}

func TestANewTokenSourceWithNoClientYieldsNoCredential(t *testing.T) {
	source := githubapp.NewTokenSource(nil)

	token, err := source.Token(context.Background(), "acme", "infra")

	require.NoError(t, err)
	assert.Empty(t, token)
}

func TestTokenMintsForTheInstallationCoveringTheRepository(t *testing.T) {
	source, sent := tokenSourceServedBy(t, &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusOK})

	token, err := source.Token(context.Background(), "acme", "infra")

	require.NoError(t, err)
	assert.Equal(t, "token-1", token)
	assert.Equal(t, []string{
		"GET https://api.github.com/repos/acme/infra/installation",
		"POST https://api.github.com/app/installations/7/access_tokens",
	}, requestLines(*sent))
}

func TestTokenAsksForAReadOnlyTokenScopedToTheRepositoryName(t *testing.T) {
	// GitHub scopes the token by bare repository name within the
	// installation; owner/repo or the owner alone would not narrow it.
	source, sent := tokenSourceServedBy(t, &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusOK})

	_, err := source.Token(context.Background(), "acme", "infra")

	require.NoError(t, err)
	require.Len(t, *sent, 2)
	assert.JSONEq(t, `{"repositories": ["infra"], "permissions": {"contents": "read"}}`, string((*sent)[1].Body))
}

func TestTokenServesARepositorysUnexpiredTokenFromCache(t *testing.T) {
	// An hour out is 55 minutes clear of the margin.
	fake := &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusOK}
	source, _ := tokenSourceServedBy(t, fake)
	_, err := source.Token(context.Background(), "acme", "infra")
	require.NoError(t, err)

	token, err := source.Token(context.Background(), "acme", "infra")

	require.NoError(t, err)
	assert.Equal(t, "token-1", token)
	assert.Equal(t, 1, fake.mints)
}

func TestTokenRemintsATokenWithinFiveMinutesOfExpiry(t *testing.T) {
	// A token with one minute left is four minutes inside the margin: handing
	// it out would start a clone that fails partway through.
	fake := &fakeGitHub{tokenLifetime: time.Minute, installationStatus: http.StatusOK}
	source, _ := tokenSourceServedBy(t, fake)
	_, err := source.Token(context.Background(), "acme", "infra")
	require.NoError(t, err)

	token, err := source.Token(context.Background(), "acme", "infra")

	require.NoError(t, err)
	assert.Equal(t, "token-2", token)
}

func TestTokenDoesNotServeOneRepositorysTokenForAnother(t *testing.T) {
	// The minted token is scoped to one repository, so the same installation
	// covering both does not let them share it.
	fake := &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusOK}
	source, _ := tokenSourceServedBy(t, fake)
	_, err := source.Token(context.Background(), "acme", "infra")
	require.NoError(t, err)

	token, err := source.Token(context.Background(), "acme", "network")

	require.NoError(t, err)
	assert.Equal(t, "token-2", token)
}

func TestTokenDoesNotServeOneOwnersTokenForAnotherOwnersSameNamedRepository(t *testing.T) {
	fake := &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusOK}
	source, _ := tokenSourceServedBy(t, fake)
	_, err := source.Token(context.Background(), "acme", "infra")
	require.NoError(t, err)

	token, err := source.Token(context.Background(), "globex", "infra")

	require.NoError(t, err)
	assert.Equal(t, "token-2", token)
}

func TestTokenDoesNotServeATokenForANameThatOnlyConcatenatesTheSame(t *testing.T) {
	// acme/infra and ac/meinfra are both valid GitHub names that join to
	// "acmeinfra"; one organisation's token must never reach the other's repo.
	fake := &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusOK}
	source, _ := tokenSourceServedBy(t, fake)
	_, err := source.Token(context.Background(), "acme", "infra")
	require.NoError(t, err)

	token, err := source.Token(context.Background(), "ac", "meinfra")

	require.NoError(t, err)
	assert.Equal(t, "token-2", token)
}

func TestTokenPassesAppNotInstalledThrough(t *testing.T) {
	// Template sync matches on it to tell an admin to install the App.
	source, _ := tokenSourceServedBy(t, &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusNotFound})

	_, err := source.Token(context.Background(), "acme", "infra")

	assert.ErrorIs(t, err, githubapp.ErrAppNotInstalled)
}

func TestTokenRetriesAfterAFailedLookup(t *testing.T) {
	// A failure is not cached: an outage must not outlive itself.
	fake := &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusServiceUnavailable}
	source, _ := tokenSourceServedBy(t, fake)
	_, err := source.Token(context.Background(), "acme", "infra")
	require.Error(t, err)
	fake.installationStatus = http.StatusOK

	token, err := source.Token(context.Background(), "acme", "infra")

	require.NoError(t, err)
	assert.Equal(t, "token-1", token)
}

// An installation token reads repositories. One log line that formats a
// source, added while debugging, must not print the tokens it caches.
func TestATokenSourceNeverFormatsItsCachedTokens(t *testing.T) {
	source, _ := tokenSourceServedBy(t, &fakeGitHub{tokenLifetime: time.Hour, installationStatus: http.StatusOK})
	_, err := source.Token(context.Background(), "acme", "infra")
	require.NoError(t, err)

	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		t.Run(verb, func(t *testing.T) {
			formatted := fmt.Sprintf(verb, source)

			assert.NotContains(t, formatted, "token-1")
			assert.Contains(t, formatted, "[REDACTED]")
		})
	}
}
