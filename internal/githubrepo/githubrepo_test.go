package githubrepo_test

import (
	"context"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/githubapp"
	"github.com/vishu42/openplan/internal/githubrepo"
	"github.com/vishu42/openplan/internal/runner"
)

// gitProcess stands in for the git subprocess: it records what it was run
// with and prints stdout.
type gitProcess struct {
	stdout string
	args   []string
	env    []string
	ctx    context.Context
}

func (g *gitProcess) Run(ctx context.Context, _ string, env []string, stdout io.Writer, _ io.Writer, _ string, args ...string) error {
	g.ctx, g.env, g.args = ctx, env, args
	_, err := io.WriteString(stdout, g.stdout)
	return err
}

type tokens struct {
	token string
	err   error
}

func (t tokens) Token(context.Context, string, string) (string, error) { return t.token, t.err }

func TestURLIsTheRepositorysCloneURL(t *testing.T) {
	url, err := githubrepo.URL("acme", "infra")

	require.NoError(t, err)
	assert.Equal(t, "https://github.com/acme/infra.git", url)
}

func TestURLRefusesANameThatWouldLeaveTheRepository(t *testing.T) {
	for _, name := range []string{"infra/../x", "infra?x=1", ""} {
		_, err := githubrepo.URL("acme", name)

		assert.Error(t, err, name)
	}
}

func TestCredentialWithoutATokenSourceIsEmpty(t *testing.T) {
	credential, err := githubrepo.Credential(context.Background(), nil, "acme", "infra")

	require.NoError(t, err)
	assert.True(t, credential.Empty())
}

func TestBranchHeadsAsksGitWithTheRepositorysTokenAndURL(t *testing.T) {
	git := &gitProcess{stdout: "1111111111111111111111111111111111111111\trefs/heads/main\n"}
	repos := githubrepo.Repos{Git: runner.NewLocalGitRunnerWithExecutor(git), Tokens: tokens{token: "ghs_exampletoken123"}}

	heads, err := repos.BranchHeads(context.Background(), "acme", "infra", []string{"main"})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"main": "1111111111111111111111111111111111111111"}, heads)
	assert.Equal(t, []string{"ls-remote", "--heads", "https://github.com/acme/infra.git", "refs/heads/main"}, git.args)
	// printf 'x-access-token:ghs_exampletoken123' | base64
	assert.Contains(t, git.env, "GIT_CONFIG_VALUE_1=Authorization: Basic eC1hY2Nlc3MtdG9rZW46Z2hzX2V4YW1wbGV0b2tlbjEyMw==")
}

func TestBranchHeadsAsksUnauthenticatedWhenTheAppIsNotInstalled(t *testing.T) {
	// A public repository answers without a token, so an App missing from it
	// is no reason not to ask.
	git := &gitProcess{stdout: "1111111111111111111111111111111111111111\trefs/heads/main\n"}
	repos := githubrepo.Repos{Git: runner.NewLocalGitRunnerWithExecutor(git), Tokens: tokens{err: githubapp.ErrAppNotInstalled}}

	heads, err := repos.BranchHeads(context.Background(), "acme", "infra", []string{"main"})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"main": "1111111111111111111111111111111111111111"}, heads)
	assert.False(t, slices.ContainsFunc(git.env, func(entry string) bool { return entry == "GIT_CONFIG_COUNT=2" }))
}

func TestBranchHeadsGivesUpOnARepositoryAfterThirtySeconds(t *testing.T) {
	git := &gitProcess{}
	repos := githubrepo.Repos{Git: runner.NewLocalGitRunnerWithExecutor(git)}

	_, err := repos.BranchHeads(context.Background(), "acme", "infra", []string{"main"})

	require.NoError(t, err)
	deadline, ok := git.ctx.Deadline()
	require.True(t, ok)
	assert.LessOrEqual(t, time.Until(deadline), 30*time.Second)
}
