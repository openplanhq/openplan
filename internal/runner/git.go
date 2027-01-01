package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// LocalGitRunner runs git as a subprocess via the shared CommandExecutor boundary.
//
// Clone and CheckoutCommit take a credential because the remote may be private.
// It is a parameter rather than runner state on purpose: one runner serves every
// repository, and the token is scoped to a single one, so holding it would be
// both wrong and a data race. ResolveHead needs none -- it reads a local clone.
type LocalGitRunner struct {
	executor CommandExecutor
}

// NewLocalGitRunner returns a runner that starts git as this process, with
// only the allowlisted environment. The api's template sync uses it; on the
// executor git runs inside an activity's sandbox.
func NewLocalGitRunner() *LocalGitRunner {
	return NewLocalGitRunnerWithExecutor(ProcessExecutor{})
}

// NewLocalGitRunnerWithExecutor returns a Git runner backed by executor.
func NewLocalGitRunnerWithExecutor(executor CommandExecutor) *LocalGitRunner {
	return &LocalGitRunner{executor: executor}
}

func (runner *LocalGitRunner) Clone(ctx context.Context, repoURL string, ref string, dest string, credential GitCredential) error {
	environment := gitEnvironment(credential)
	output, err := runner.combinedOutput(ctx, environment, "git", "clone", "--depth", "1", "--branch", ref, repoURL, dest)
	if err != nil {
		return newGitCommandError(GitCommandClone, output, credential, err)
	}
	return nil
}

// CheckoutCommit materialises one exact commit, which is what a run needs:
// a revision is identified by its resolved commit, and a ref is a moving
// target that can point somewhere else by the time the run executes.
//
// It cannot be a `git clone --branch` — that flag takes a branch or tag name
// and rejects a commit SHA — so this fetches the commit directly instead.
// The fetch stays shallow; only the one commit is transferred.
//
// The URL is passed to the fetch positionally rather than registered as a
// remote. Nothing reads remote.origin.url from this clone, and keeping it out
// of .git/config keeps the run workspace free of the repository URL -- which
// matters once that URL, or a credential alongside it, would otherwise persist
// in the directory Terraform executes from.
func (runner *LocalGitRunner) CheckoutCommit(ctx context.Context, repoURL string, commitSHA string, dest string, credential GitCredential) error {
	steps := []struct {
		command GitCommand
		args    []string
	}{
		{GitCommandInit, []string{"init", "--quiet", dest}},
		{GitCommandFetch, []string{"-C", dest, "fetch", "--depth", "1", repoURL, commitSHA}},
		{GitCommandCheckout, []string{"-C", dest, "checkout", "--quiet", "FETCH_HEAD"}},
	}
	// Every step gets the environment, not only the networked fetch. Restricting
	// it to the fetch would be correct today and silently wrong the moment a
	// checkout reaches the network -- which it does for a repository using
	// git-LFS, whose smudge filter fetches during checkout.
	environment := gitEnvironment(credential)
	for _, step := range steps {
		output, err := runner.combinedOutput(ctx, environment, "git", step.args...)
		if err != nil {
			return newGitCommandError(step.command, output, credential, err)
		}
	}
	return nil
}

// Commit is a clone's HEAD: its SHA and its subject line as git prints it,
// the first paragraph of the message joined onto one line. The subject is
// the template author's text, so callers clean it before storing it.
type Commit struct {
	SHA     string
	Subject string
}

// ResolveHead reads the clone's HEAD in one git call. Nothing but the SHA and
// the subject may reach stdout, since the SHA is stored and every later run
// checks it out: stdout is parsed alone, so a warning on stderr can't leak in,
// and --no-show-signature stops a host's log.showSignature from printing a
// signature check first. A failure still reports both streams, since git
// explains itself on stderr.
func (runner *LocalGitRunner) ResolveHead(ctx context.Context, repoPath string) (Commit, error) {
	var stdout, stderr cappedOutput
	err := runner.executor.Run(ctx, "", gitEnvironment(GitCredential{}), &stdout, &stderr, "git", "-C", repoPath, "log", "-1", "--no-show-signature", "--format=%H%n%s")
	if err != nil {
		return Commit{}, newGitCommandError(GitCommandResolveHead, stdout.String()+stderr.String(), GitCredential{}, err)
	}
	sha, subject, _ := strings.Cut(strings.TrimRight(stdout.String(), "\n"), "\n")
	return Commit{SHA: strings.TrimSpace(sha), Subject: subject}, nil
}

// ContentHash is a hash of everything in folders at the clone's HEAD: names,
// contents, modes and links. Two commits have the same one exactly when those
// folders are the same in both. "." is the whole repository.
//
// git keeps a hash of each folder in the commit, so this reads no file and
// works on a shallow clone. It lists the folders in an order of its own,
// whatever order they are given in. A folder's name is the template author's, and
// git would read one like ":(glob)x" as a pattern without --literal-pathspecs.
// That git lists every folder isn't checked: for one inside another it lists
// the outer one's entries in place of the folder, which says the same.
func (runner *LocalGitRunner) ContentHash(ctx context.Context, repoPath string, folders []string) (string, error) {
	args := append([]string{"-C", repoPath, "--literal-pathspecs", "ls-tree", "-z", "HEAD", "--"}, folders...)
	hash := sha256.New()
	var stderr cappedOutput
	if err := runner.executor.Run(ctx, "", gitEnvironment(GitCredential{}), hash, &stderr, "git", args...); err != nil {
		return "", newGitCommandError(GitCommandListTree, stderr.String(), GitCredential{}, err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// BranchHeads asks the remote which commit each branch names now, without
// cloning: one round trip, whatever the repository's size. A branch the
// remote lacks is absent from the answer. --heads has the server send
// branches only: patterns are matched on the client, so without it every tag
// and pull request ref would cross the wire (4505 refs against 10 for
// git/git, measured 2026-12-21). Each branch is asked by its full ref, and
// only an exact name is read back, because ls-remote matches a pattern
// against a ref's tail. stdout is parsed alone, as ResolveHead's is.
func (runner *LocalGitRunner) BranchHeads(ctx context.Context, repoURL string, branches []string, credential GitCredential) (map[string]string, error) {
	args := []string{"ls-remote", "--heads", repoURL}
	wanted := make(map[string]string, len(branches))
	for _, branch := range branches {
		ref := "refs/heads/" + branch
		args = append(args, ref)
		wanted[ref] = branch
	}
	heads := map[string]string{}
	stdout := lineReader{read: func(line string) {
		sha, ref, _ := strings.Cut(line, "\t")
		if branch, ok := wanted[ref]; ok {
			heads[branch] = sha
		}
	}}
	var stderr cappedOutput
	if err := runner.executor.Run(ctx, "", gitEnvironment(credential), &stdout, &stderr, "git", args...); err != nil {
		return nil, newGitCommandError(GitCommandLsRemote, stderr.String(), credential, err)
	}
	return heads, nil
}

// InHistory says, for each of commits, whether it is in the history of tip,
// itself included. It fetches that history into the clone at repoPath, which
// may hold another branch, with every commit and no tree or file (tree:0):
// 2.6 seconds and 1.2 MB for openplan's 2063 commits, measured 2026-12-23. The
// depth is git's own word for all of it; --unshallow says the same but fails
// on a clone that is already complete. A commit the history lacks need not
// exist any more, so a deleted branch is no different.
func (runner *LocalGitRunner) InHistory(ctx context.Context, repoPath string, tip string, commits []string, credential GitCredential) (map[string]bool, error) {
	output, err := runner.combinedOutput(ctx, gitEnvironment(credential), "git", "-C", repoPath, "fetch", "--quiet", "--no-tags", "--depth=2147483647", "--filter=tree:0", "origin", tip)
	if err != nil {
		return nil, newGitCommandError(GitCommandHistory, output, credential, err)
	}
	answers := make(map[string]bool, len(commits))
	for _, commit := range commits {
		answers[commit] = false
	}
	stdout := lineReader{read: func(commit string) {
		if _, asked := answers[commit]; asked {
			answers[commit] = true
		}
	}}
	var stderr cappedOutput
	if err := runner.executor.Run(ctx, "", gitEnvironment(GitCredential{}), &stdout, &stderr, "git", "-C", repoPath, "rev-list", tip); err != nil {
		return nil, newGitCommandError(GitCommandHistory, stderr.String(), GitCredential{}, err)
	}
	return answers, nil
}

// maxGitOutput is far more than git says of one failure, or a commit's subject
// needs to be.
const maxGitOutput = 64 << 10

// cappedOutput keeps the first maxGitOutput bytes written to it and lets the
// rest go by: how much git prints can be the repository's to say, and a write
// that failed would stop it.
type cappedOutput struct {
	kept bytes.Buffer
}

func (output *cappedOutput) Write(p []byte) (int, error) {
	output.kept.Write(p[:min(len(p), maxGitOutput-output.kept.Len())])
	return len(p), nil
}

func (output *cappedOutput) String() string { return output.kept.String() }

// maxGitLine is more than any line a lineReader looks for.
const maxGitLine = 4 << 10

// lineReader hands read each line written to it, without its newline and cut at
// maxGitLine, and keeps none: a repository can have any number of branches and
// commits.
type lineReader struct {
	read func(line string)
	line []byte
}

func (reader *lineReader) Write(p []byte) (int, error) {
	written := len(p)
	for {
		piece, rest, ended := bytes.Cut(p, []byte("\n"))
		reader.line = append(reader.line, piece[:min(len(piece), maxGitLine-len(reader.line))]...)
		if !ended {
			return written, nil
		}
		reader.read(string(reader.line))
		reader.line, p = reader.line[:0], rest
	}
}

// combinedOutput runs a git command and returns its combined stdout/stderr,
// mirroring exec.Cmd.CombinedOutput on top of the shared CommandExecutor.
func (runner *LocalGitRunner) combinedOutput(ctx context.Context, env []string, name string, args ...string) (string, error) {
	var output cappedOutput
	err := runner.executor.Run(ctx, "", env, &output, &output, name, args...)
	return output.String(), err
}
