package runner_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/runner"
)

const (
	repoURL = "https://github.com/acme/infra.git"
	dest    = "/work/tenant-a/run-1/src"
	token   = "ghs_exampletoken123"
	// basicAuth is token as it travels on the wire, worked out by hand:
	// printf 'x-access-token:ghs_exampletoken123' | base64
	basicAuth = "eC1hY2Nlc3MtdG9rZW46Z2hzX2V4YW1wbGV0b2tlbjEyMw=="
	commitSHA = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
)

// anonymousEnv is every git command's environment: no prompt that would hang
// until the activity times out, and no trace that would print a header.
var anonymousEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GIT_ASKPASS=true",
	"GIT_TRACE=",
	"GIT_TRACE_PACKET=",
	"GIT_TRACE_CURL=",
	"GIT_TRACE_REDACT=1",
}

// credentialEnv is anonymousEnv plus the token as an Authorization header
// scoped to github.com, after an empty value that clears any extraheader a
// host's gitconfig set.
var credentialEnv = []string{
	"GIT_TERMINAL_PROMPT=0",
	"GIT_ASKPASS=true",
	"GIT_TRACE=",
	"GIT_TRACE_PACKET=",
	"GIT_TRACE_CURL=",
	"GIT_TRACE_REDACT=1",
	"GIT_CONFIG_COUNT=2",
	"GIT_CONFIG_KEY_0=http.extraheader",
	"GIT_CONFIG_VALUE_0=",
	"GIT_CONFIG_KEY_1=http.https://github.com/.extraheader",
	"GIT_CONFIG_VALUE_1=Authorization: Basic " + basicAuth,
}

func TestCloneFetchesOneShallowRefWithTheTokenOnlyInTheEnvironment(t *testing.T) {
	// The token travels as a header through GIT_CONFIG_*, never in the URL
	// or argv, where any process on the host could read it.
	executor := newFakeExecutor()

	err := runner.NewLocalGitRunnerWithExecutor(executor).Clone(context.Background(), repoURL, "main", dest, runner.NewGitCredential(token))

	require.NoError(t, err)
	assert.Equal(t, []call{{
		Env:  credentialEnv,
		Name: "git",
		Args: []string{"clone", "--depth", "1", "--branch", "main", "https://github.com/acme/infra.git", "/work/tenant-a/run-1/src"},
	}}, executor.calls)
}

func TestCloneWithoutACredentialSendsNoAuthorizationHeader(t *testing.T) {
	executor := newFakeExecutor()

	err := runner.NewLocalGitRunnerWithExecutor(executor).Clone(context.Background(), repoURL, "main", dest, runner.NewGitCredential(""))

	require.NoError(t, err)
	require.Len(t, executor.calls, 1)
	assert.Equal(t, anonymousEnv, executor.calls[0].Env)
}

func TestCloneFailureIsAGitCommandErrorCarryingGitsExplanation(t *testing.T) {
	executor := newFakeExecutor(printing("Cloning into '/work/tenant-a/run-1/src'...\n", "fatal: Remote branch main not found in upstream origin\n", exitError{code: 128}))

	err := runner.NewLocalGitRunnerWithExecutor(executor).Clone(context.Background(), repoURL, "main", dest, runner.GitCredential{})

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.Equal(t, runner.GitCommandClone, gitErr.Command)
	assert.Equal(t, "Cloning into '/work/tenant-a/run-1/src'...\nfatal: Remote branch main not found in upstream origin", gitErr.Output)
	assert.ErrorIs(t, err, exitError{code: 128})
}

func TestCheckoutCommitFetchesExactlyThatCommitWithoutRecordingTheURL(t *testing.T) {
	// The URL is fetched positionally, not added as a remote, so it never
	// lands in .git/config of the directory tofu later runs in. Every step
	// gets the credential: a git-LFS checkout fetches too.
	executor := newFakeExecutor()

	err := runner.NewLocalGitRunnerWithExecutor(executor).CheckoutCommit(context.Background(), repoURL, commitSHA, dest, runner.NewGitCredential(token))

	require.NoError(t, err)
	assert.Equal(t, []call{
		{Env: credentialEnv, Name: "git", Args: []string{"init", "--quiet", "/work/tenant-a/run-1/src"}},
		{Env: credentialEnv, Name: "git", Args: []string{"-C", "/work/tenant-a/run-1/src", "fetch", "--depth", "1", "https://github.com/acme/infra.git", "4b825dc642cb6eb9a060e54bf8d69288fbee4904"}},
		{Env: credentialEnv, Name: "git", Args: []string{"-C", "/work/tenant-a/run-1/src", "checkout", "--quiet", "FETCH_HEAD"}},
	}, executor.calls)
}

func TestCheckoutCommitStopsAtTheFirstFailingStepAndNamesIt(t *testing.T) {
	tests := []struct {
		name      string
		steps     []step
		wantCalls int
		want      runner.GitCommand
	}{
		{name: "init", steps: []step{fail(exitError{code: 128})}, wantCalls: 1, want: runner.GitCommandInit},
		{name: "fetch", steps: []step{succeed(), fail(exitError{code: 128})}, wantCalls: 2, want: runner.GitCommandFetch},
		{name: "checkout", steps: []step{succeed(), succeed(), fail(exitError{code: 128})}, wantCalls: 3, want: runner.GitCommandCheckout},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executor := newFakeExecutor(test.steps...)

			err := runner.NewLocalGitRunnerWithExecutor(executor).CheckoutCommit(context.Background(), repoURL, commitSHA, dest, runner.NewGitCredential(token))

			var gitErr *runner.GitCommandError
			require.ErrorAs(t, err, &gitErr)
			assert.Equal(t, test.want, gitErr.Command)
			assert.ErrorIs(t, err, exitError{code: 128})
			assert.Len(t, executor.calls, test.wantCalls)
		})
	}
}

func TestGitFailureOutputHasEveryFormOfTheTokenScrubbed(t *testing.T) {
	// Output is stored as a template sync's error summary and shown in the
	// UI, so neither the raw token nor its Basic form may survive into it.
	output := "fatal: unable to access 'https://x-access-token:ghs_exampletoken123@github.com/acme/infra.git/': " +
		"The requested URL returned error: 403\n" +
		"> Authorization: Basic eC1hY2Nlc3MtdG9rZW46Z2hzX2V4YW1wbGV0b2tlbjEyMw==\n"
	executor := newFakeExecutor(succeed(), printing("", output, exitError{code: 128}))

	err := runner.NewLocalGitRunnerWithExecutor(executor).CheckoutCommit(context.Background(), repoURL, commitSHA, dest, runner.NewGitCredential(token))

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.Equal(t, "fatal: unable to access 'https://x-access-token:******@github.com/acme/infra.git/': "+
		"The requested URL returned error: 403\n"+
		"> Authorization: Basic ******", gitErr.Output)
	assert.NotContains(t, err.Error(), token)
	assert.NotContains(t, err.Error(), basicAuth)
}

func TestResolveHeadReadsTheSHAAndSubjectFromStdoutAlone(t *testing.T) {
	// The SHA is stored and every later run checks it out, so a warning on
	// stderr must not reach it.
	executor := newFakeExecutor(printing(
		"4b825dc642cb6eb9a060e54bf8d69288fbee4904\nfix: pin the aws provider\n",
		"warning: refname 'HEAD' is ambiguous.\n",
		nil,
	))

	commit, err := runner.NewLocalGitRunnerWithExecutor(executor).ResolveHead(context.Background(), dest)

	require.NoError(t, err)
	assert.Equal(t, runner.Commit{SHA: "4b825dc642cb6eb9a060e54bf8d69288fbee4904", Subject: "fix: pin the aws provider"}, commit)
}

// What git prints can be the template author's, at any length: a line for each
// file it can't create, or a commit's subject. The api holds on to it.
func TestACloneFailureKeepsNoMoreThan64KiBOfGitsOutput(t *testing.T) {
	line := "error: unable to create file x: File name too long\n"
	printed := 0
	executor := newFakeExecutor(func(_, stderr io.Writer, _ []string) error {
		for range 10_000 {
			n, err := io.WriteString(stderr, line)
			if err != nil {
				return err
			}
			printed += n
		}
		return errors.New("exit status 128")
	})

	err := runner.NewLocalGitRunnerWithExecutor(executor).Clone(t.Context(), repoURL, "main", dest, runner.GitCredential{})

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.LessOrEqual(t, len(gitErr.Output), 64<<10)
	assert.True(t, strings.HasPrefix(gitErr.Output, line))
	assert.Equal(t, 10_000*len(line), printed, "git goes on: a write that fails would stop it")
}

func TestResolveHeadReadsNoMoreThan64KiBOfTheSubject(t *testing.T) {
	executor := newFakeExecutor(func(stdout, _ io.Writer, _ []string) error {
		_, err := io.WriteString(stdout, commitSHA+"\n"+strings.Repeat("a ", 1<<20))
		return err
	})

	head, err := runner.NewLocalGitRunnerWithExecutor(executor).ResolveHead(t.Context(), dest)

	require.NoError(t, err)
	assert.Equal(t, commitSHA, head.SHA)
	assert.LessOrEqual(t, len(head.Subject), 64<<10)
}

func TestResolveHeadReadsTheLocalCloneWithoutACredentialOrSignatureCheck(t *testing.T) {
	// --no-show-signature: a host's log.showSignature would print a
	// signature check ahead of the SHA.
	executor := newFakeExecutor(printing(commitSHA+"\nfix: pin the aws provider\n", "", nil))

	_, err := runner.NewLocalGitRunnerWithExecutor(executor).ResolveHead(context.Background(), dest)

	require.NoError(t, err)
	assert.Equal(t, []call{{
		Env:  anonymousEnv,
		Name: "git",
		Args: []string{"-C", "/work/tenant-a/run-1/src", "log", "-1", "--no-show-signature", "--format=%H%n%s"},
	}}, executor.calls)
}

func TestResolveHeadOfACommitWithAnEmptyMessageHasAnEmptySubject(t *testing.T) {
	// git prints "%H%n%s" of an empty message as the SHA and a blank line.
	executor := newFakeExecutor(printing(commitSHA+"\n\n", "", nil))

	commit, err := runner.NewLocalGitRunnerWithExecutor(executor).ResolveHead(context.Background(), dest)

	require.NoError(t, err)
	assert.Equal(t, runner.Commit{SHA: commitSHA}, commit)
}

func TestResolveHeadFailureReportsBothStreams(t *testing.T) {
	executor := newFakeExecutor(printing("partial\n", "fatal: your current branch 'main' does not have any commits yet\n", exitError{code: 128}))

	commit, err := runner.NewLocalGitRunnerWithExecutor(executor).ResolveHead(context.Background(), dest)

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.Equal(t, runner.GitCommandResolveHead, gitErr.Command)
	assert.Equal(t, "partial\nfatal: your current branch 'main' does not have any commits yet", gitErr.Output)
	assert.Equal(t, runner.Commit{}, commit)
}

func TestBranchHeadsAsksForExactlyTheBranchesWithTheTokenOnlyInTheEnvironment(t *testing.T) {
	// --heads makes GitHub send branches only: a pattern alone is matched on
	// the client, after every tag and pull request ref came over the wire.
	executor := newFakeExecutor()

	_, err := runner.NewLocalGitRunnerWithExecutor(executor).BranchHeads(context.Background(), repoURL, []string{"main", "release"}, runner.NewGitCredential(token))

	require.NoError(t, err)
	assert.Equal(t, []call{{
		Env:  credentialEnv,
		Name: "git",
		Args: []string{"ls-remote", "--heads", "https://github.com/acme/infra.git", "refs/heads/main", "refs/heads/release"},
	}}, executor.calls)
}

// @openspec backend/templates/catalogue#no-such-branch
func TestBranchHeadsReadsOnlyTheAskedBranchesFromStdout(t *testing.T) {
	// ls-remote matches a pattern against a ref's tail, so a branch named
	// feature/refs/heads/main answers for main too: only the exact name
	// counts. A branch the remote lacks prints nothing.
	executor := newFakeExecutor(printing(
		"1111111111111111111111111111111111111111\trefs/heads/main\n"+
			"2222222222222222222222222222222222222222\trefs/heads/feature/refs/heads/main\n",
		"warning: redirecting to https://github.com/acme/infra.git/\n",
		nil,
	))

	heads, err := runner.NewLocalGitRunnerWithExecutor(executor).BranchHeads(context.Background(), repoURL, []string{"main", "gone"}, runner.GitCredential{})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"main": "1111111111111111111111111111111111111111"}, heads)
}

// ls-remote matches a name against a ref's tail, so it can list any number of
// branches nobody asked about, and it writes in pieces of its own choosing.
func TestBranchHeadsFindsABranchAmongManyThatLookLikeIt(t *testing.T) {
	executor := newFakeExecutor(func(stdout, _ io.Writer, _ []string) error {
		lines := strings.Repeat(commitSHA+"\trefs/heads/x/refs/heads/main\n", 1000)
		lines += "0123456789abcdef0123456789abcdef01234567\trefs/heads/main\n" + lines
		for lines != "" {
			piece := lines[:min(37, len(lines))]
			if _, err := io.WriteString(stdout, piece); err != nil {
				return err
			}
			lines = lines[len(piece):]
		}
		return nil
	})

	heads, err := runner.NewLocalGitRunnerWithExecutor(executor).BranchHeads(t.Context(), repoURL, []string{"main"}, runner.GitCredential{})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"main": "0123456789abcdef0123456789abcdef01234567"}, heads)
}

func TestBranchHeadsFailureLeavesOutTheBranchesItListed(t *testing.T) {
	executor := newFakeExecutor(func(stdout, stderr io.Writer, _ []string) error {
		_, _ = io.WriteString(stdout, strings.Repeat(commitSHA+"\trefs/heads/x\n", 1000))
		_, _ = io.WriteString(stderr, "fatal: the remote end hung up unexpectedly\n")
		return errors.New("exit status 128")
	})

	_, err := runner.NewLocalGitRunnerWithExecutor(executor).BranchHeads(t.Context(), repoURL, []string{"main"}, runner.GitCredential{})

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.Equal(t, "fatal: the remote end hung up unexpectedly", gitErr.Output)
}

// A file's name is bytes to git, and Temporal carries only UTF-8.
func TestAGitFailureIsAlwaysUTF8(t *testing.T) {
	executor := newFakeExecutor(func(_, stderr io.Writer, _ []string) error {
		_, _ = io.WriteString(stderr, "error: unable to create file a\xff\xffb\n")
		return errors.New("exit status 128")
	})

	err := runner.NewLocalGitRunnerWithExecutor(executor).Clone(t.Context(), repoURL, "main", dest, runner.GitCredential{})

	assert.True(t, utf8.ValidString(err.Error()))
	assert.Contains(t, err.Error(), "unable to create file a")
}

func TestBranchHeadsFailureIsAGitCommandErrorWithTheTokenScrubbed(t *testing.T) {
	executor := newFakeExecutor(printing("", "fatal: unable to access with "+token+" and "+basicAuth+"\n", exitError{code: 128}))

	_, err := runner.NewLocalGitRunnerWithExecutor(executor).BranchHeads(context.Background(), repoURL, []string{"main"}, runner.NewGitCredential(token))

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.Equal(t, runner.GitCommandLsRemote, gitErr.Command)
	assert.NotContains(t, gitErr.Output, token)
	assert.NotContains(t, gitErr.Output, basicAuth)
}

// @openspec ui/change-revision#leaving-a-branch-merged-by-squash-or-rebase
func TestInHistoryAnswersForEveryCommitAsked(t *testing.T) {
	executor := newFakeExecutor(printing("", "", nil), printing("latest\naaa\nroot\n", "", nil))

	answers, err := runner.NewLocalGitRunnerWithExecutor(executor).InHistory(context.Background(), "/work/repo", "latest", []string{"aaa", "ccc"}, runner.GitCredential{})

	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"aaa": true, "ccc": false}, answers)
}

func TestInHistoryFetchesCommitsWithoutTheirFiles(t *testing.T) {
	// tree:0 leaves out every tree and file: only the commits are read. The
	// depth is git's own word for all of it, and unlike --unshallow a clone
	// that is already complete accepts it.
	executor := newFakeExecutor()

	_, err := runner.NewLocalGitRunnerWithExecutor(executor).InHistory(context.Background(), "/work/repo", "latest", []string{"aaa"}, runner.NewGitCredential(token))

	require.NoError(t, err)
	assert.Equal(t, []call{
		{Env: credentialEnv, Name: "git", Args: []string{"-C", "/work/repo", "fetch", "--quiet", "--no-tags", "--depth=2147483647", "--filter=tree:0", "origin", "latest"}},
		{Env: anonymousEnv, Name: "git", Args: []string{"-C", "/work/repo", "rev-list", "latest"}},
	}, executor.calls)
}

func TestInHistoryFailureIsAGitCommandErrorWithTheTokenScrubbed(t *testing.T) {
	executor := newFakeExecutor(printing("", "fatal: unable to access with "+token+" and "+basicAuth+"\n", exitError{code: 128}))

	_, err := runner.NewLocalGitRunnerWithExecutor(executor).InHistory(context.Background(), "/work/repo", "latest", []string{"aaa"}, runner.NewGitCredential(token))

	var gitErr *runner.GitCommandError
	require.ErrorAs(t, err, &gitErr)
	assert.Equal(t, runner.GitCommandHistory, gitErr.Command)
	assert.NotContains(t, gitErr.Output, token)
	assert.NotContains(t, gitErr.Output, basicAuth)
}

func TestInHistoryFailsWhenTheHistoryCannotBeListed(t *testing.T) {
	// Half a list would read as commits that aren't there.
	executor := newFakeExecutor(printing("", "", nil), printing("latest\n", "fatal: bad object\n", exitError{code: 128}))

	answers, err := runner.NewLocalGitRunnerWithExecutor(executor).InHistory(context.Background(), "/work/repo", "latest", []string{"aaa"}, runner.GitCredential{})

	require.Error(t, err)
	assert.Nil(t, answers)
}

func TestCancellingTheCallerStopsEveryGitCommand(t *testing.T) {
	// A cancelled sync or fetch must stop git, not leave it fetching.
	ctx := cancelled()
	// Clone, then CheckoutCommit's init, fetch and checkout, then ResolveHead.
	executor := newFakeExecutor(append(succeedTimes(4), printing(commitSHA+"\nfix: pin the aws provider\n", "", nil))...)
	git := runner.NewLocalGitRunnerWithExecutor(executor)

	errClone := git.Clone(ctx, repoURL, "main", dest, runner.NewGitCredential(token))
	errCheckout := git.CheckoutCommit(ctx, repoURL, commitSHA, dest, runner.NewGitCredential(token))
	_, errResolve := git.ResolveHead(ctx, dest)

	require.NoError(t, errClone)
	require.NoError(t, errCheckout)
	require.NoError(t, errResolve)
	require.Len(t, executor.calls, 5)
	assertEveryCallCouldBeCancelled(t, executor)
}

func TestGitCommandErrorReadsAsCommandErrorThenOutput(t *testing.T) {
	tests := []struct {
		name string
		err  *runner.GitCommandError
		want string
	}{
		{
			name: "with output",
			err:  &runner.GitCommandError{Command: runner.GitCommandFetch, Output: "fatal: couldn't find remote ref", Err: errors.New("exit status 128")},
			want: "fetch: exit status 128: fatal: couldn't find remote ref",
		},
		{
			name: "without output",
			err:  &runner.GitCommandError{Command: runner.GitCommandFetch, Err: errors.New("signal: killed")},
			want: "fetch: signal: killed",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, test.err.Error())
		})
	}
}

func TestGitCredentialNeverFormatsItsToken(t *testing.T) {
	// A struct holding a credential can be logged with any verb.
	holder := struct{ Credential runner.GitCredential }{runner.NewGitCredential(token)}
	tests := []struct {
		name string
		verb string
	}{
		{name: "v", verb: "%v"},
		{name: "plus v", verb: "%+v"},
		{name: "sharp v", verb: "%#v"},
		{name: "s", verb: "%s"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			formatted := fmt.Sprintf(test.verb, holder)

			assert.NotContains(t, formatted, token)
			assert.Contains(t, formatted, "[REDACTED]")
		})
	}
}

func TestGitCredentialIsEmptyExactlyWhenItHasNoToken(t *testing.T) {
	assert.True(t, runner.NewGitCredential("").Empty())
	assert.True(t, runner.GitCredential{}.Empty())
	assert.False(t, runner.NewGitCredential(token).Empty())
}
