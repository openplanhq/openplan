package runner_test

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/runner"
)

// A command's workload identity token reaches tofu as a file, named by the
// variable the cloud's SDK reads, which it re-reads whenever it refreshes.

const tokenVariable = "AWS_WEB_IDENTITY_TOKEN_FILE"

func withToken(input runner.TerraformCommand) runner.TerraformCommand {
	input.IdentityToken = &domain.IdentityToken{Value: "eyJ.token", FileVariable: tokenVariable}
	return input
}

// tokenFile is the token file a process was pointed at, as it stood while the
// process ran.
type tokenFile struct {
	path    string
	content string
	mode    fs.FileMode
}

// envValue is name's value in a process environment, and whether it is set.
func envValue(env []string, name string) (string, bool) {
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// readingTokenFile records the token file the call it answers was pointed at,
// then returns err. The executor has recorded the call before it runs a step.
func readingTokenFile(t *testing.T, executor **fakeExecutor, into *[]tokenFile, err error) step {
	return func(io.Writer, io.Writer, []string) error {
		calls := (*executor).calls
		path, ok := envValue(calls[len(calls)-1].Env, tokenVariable)
		require.True(t, ok, "the process has no %s", tokenVariable)
		content, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		*into = append(*into, tokenFile{path: path, content: string(content), mode: info.Mode().Perm()})
		return err
	}
}

func TestEveryProcessOfACommandSeesTheTokenFile(t *testing.T) {
	// A plan with changes is two processes: the plan, and the show that
	// counts it.
	tempDir := isolateTempDir(t)
	var executor *fakeExecutor
	var seen []tokenFile
	executor = newFakeExecutor(
		readingTokenFile(t, &executor, &seen, exitError{code: 2}),
		func(stdout, stderr io.Writer, args []string) error {
			require.NoError(t, readingTokenFile(t, &executor, &seen, nil)(stdout, stderr, args))
			return printing(savedPlanJSON, "", nil)(stdout, stderr, args)
		},
	)

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), withToken(command(domain.TerraformCommandPlan)))

	require.NoError(t, err)
	require.Len(t, seen, 2)
	for _, file := range seen {
		assert.Equal(t, "eyJ.token", file.content)
		assert.Equal(t, fs.FileMode(0o600), file.mode)
		// TMPDIR is the sandbox's own tmpfs, outside the template tree.
		assert.Equal(t, tempDir, filepath.Dir(file.path))
	}
}

// The runner's file wins over a path the Environment names: a token file
// the template planted is not the one the cloud should get.
func TestTheTokenFileReplacesOneTheEnvironmentNames(t *testing.T) {
	isolateTempDir(t)
	var executor *fakeExecutor
	var seen []tokenFile
	executor = newFakeExecutor(readingTokenFile(t, &executor, &seen, nil))
	input := withToken(command(domain.TerraformCommandInit))
	input.Environment = map[string]string{tokenVariable: "/workspace/planted-token"}

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, seen, 1)
	assert.NotEqual(t, "/workspace/planted-token", seen[0].path)
	assert.Equal(t, "eyJ.token", seen[0].content)
}

func TestTheTokenFileIsGoneOnceTheCommandSucceeds(t *testing.T) {
	isolateTempDir(t)
	var executor *fakeExecutor
	var seen []tokenFile
	executor = newFakeExecutor(readingTokenFile(t, &executor, &seen, nil))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), withToken(command(domain.TerraformCommandInit)))

	require.NoError(t, err)
	require.Len(t, seen, 1)
	assert.NoFileExists(t, seen[0].path)
}

func TestTheTokenFileIsGoneWhenTheCommandFails(t *testing.T) {
	isolateTempDir(t)
	var executor *fakeExecutor
	var seen []tokenFile
	executor = newFakeExecutor(readingTokenFile(t, &executor, &seen, exitError{code: 1}))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), withToken(command(domain.TerraformCommandInit)))

	require.Error(t, err)
	require.Len(t, seen, 1)
	assert.NoFileExists(t, seen[0].path)
}

func TestNoTokenMeansNoTokenVariable(t *testing.T) {
	executor := newFakeExecutor()

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandInit))

	require.NoError(t, err)
	_, set := envValue(executor.calls[0].Env, tokenVariable)
	assert.False(t, set)
}

// Without its token the command must not run: the SDK would fall through its
// credential chain to whatever else it finds, such as the node's own role.
func TestACommandWhoseTokenCannotBeWrittenRunsNothing(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "gone"))
	executor := newFakeExecutor()

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), withToken(command(domain.TerraformCommandInit)))

	assert.ErrorContains(t, err, "workload identity token")
	assert.Empty(t, executor.calls)
}
