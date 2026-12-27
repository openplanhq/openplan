// Package githubrepo is the one place openplan reaches a template's GitHub
// repository: its URL, the credential for it, and where its branches point.
// The template sync, runs and the template poll all go through it, so nothing
// else builds a GitHub URL or asks for a token.
package githubrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/runner"
)

// TokenSource resolves a short-lived token granting read access to one
// repository.
//
// It is an interface so callers depend on the capability rather than on
// githubapp's concrete client -- and so tests can supply a token without an
// HTTP server.
type TokenSource interface {
	Token(ctx context.Context, owner string, repo string) (string, error)
}

// URL builds the clone URL for owner/repo.
//
// The identifiers are checked again rather than trusted: registration already
// refused anything else, but a value carrying a slash, a query, a fragment or
// a dot segment would produce a URL that is not the repository the caller
// named. The authority is fixed before the first path separator, so no value
// can redirect the request to another host -- but a malformed one still
// deserves a clear rejection instead of an obscure git failure.
func URL(owner string, repo string) (string, error) {
	for _, identifier := range []struct{ field, value string }{
		{"repository owner", owner},
		{"repository name", repo},
	} {
		if !domain.ValidGitHubName(identifier.value) {
			return "", fmt.Errorf("%s %q is not a valid GitHub name", identifier.field, identifier.value)
		}
	}
	return fmt.Sprintf("https://github.com/%s/%s.git", owner, repo), nil
}

// Credential resolves the credential for one repository.
//
// It runs inside an activity, never in workflow code, so the token stays out
// of Temporal history -- the same boundary CredentialDecryptor already
// establishes for Terraform credentials. With no token source configured it
// returns the zero credential and git proceeds unauthenticated.
func Credential(ctx context.Context, tokens TokenSource, owner string, repo string) (runner.GitCredential, error) {
	if tokens == nil {
		return runner.GitCredential{}, nil
	}
	token, err := tokens.Token(ctx, owner, repo)
	if err != nil {
		return runner.GitCredential{}, err
	}
	return runner.NewGitCredential(token), nil
}

// headsTimeout bounds one repository's answer, so a host that stops
// answering costs a poll one repository, not the rest of its interval.
const headsTimeout = 30 * time.Second

// Repos asks templates' repositories about their branches. Tokens is nil
// without a GitHub App.
type Repos struct {
	Git    *runner.LocalGitRunner
	Tokens TokenSource
}

// BranchHeads is the commit each of owner/repo's branches names now; a branch
// the repository lacks is absent. The credential is best effort, as the
// sync's is: a public repository answers without one, and when git fails the
// error names the lookup's failure too.
func (repos Repos) BranchHeads(ctx context.Context, owner string, repo string, branches []string) (map[string]string, error) {
	url, err := URL(owner, repo)
	if err != nil {
		return nil, err
	}
	credential, credentialErr := Credential(ctx, repos.Tokens, owner, repo)
	ctx, cancel := context.WithTimeout(ctx, headsTimeout)
	defer cancel()
	heads, err := repos.Git.BranchHeads(ctx, url, branches, credential)
	if err != nil {
		return nil, errors.Join(err, credentialErr)
	}
	return heads, nil
}
