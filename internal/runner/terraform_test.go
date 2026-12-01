package runner_test

import (
	"bytes"
	"context"
	"errors"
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

const (
	workspacePath = "/work/tenant-a/stack-1/root"
	workspaceName = "tenant-a-stack-1"
)

// command is a well-formed request for kind. Its writers are set so that no
// test's output falls through to the process's own stdout.
func command(kind domain.TerraformCommandType) runner.TerraformCommand {
	return runner.TerraformCommand{
		WorkspacePath: workspacePath,
		WorkspaceName: workspaceName,
		Command:       kind,
		Stdout:        io.Discard,
		Stderr:        io.Discard,
	}
}

// isolateTempDir points TMPDIR, where the runner writes its var file, at a
// directory of this test's own and returns it.
func isolateTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

// varFile is the -var-file a command was handed, as it stood while the
// command ran.
type varFile struct {
	path    string
	content []byte
	mode    fs.FileMode
}

// readingVarFile records the call's -var-file, which the runner appends last,
// then returns err.
func readingVarFile(t *testing.T, into *varFile, err error) step {
	return func(_, _ io.Writer, args []string) error {
		path, ok := strings.CutPrefix(args[len(args)-1], "-var-file=")
		require.True(t, ok, "last argument is not a -var-file: %q", args)
		content, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		*into = varFile{path: path, content: content, mode: info.Mode().Perm()}
		return err
	}
}

func TestInitRunsTofuInitInTheWorkspaceDirectory(t *testing.T) {
	executor := newFakeExecutor()

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandInit))

	require.NoError(t, err)
	assert.Equal(t, runner.Result{}, result)
	assert.Equal(t, []call{{
		Dir:  "/work/tenant-a/stack-1/root",
		Name: "tofu",
		Args: []string{"init", "-input=false", "-no-color"},
	}}, executor.calls)
}

func TestSelectWorkspaceSelectsOrCreatesTheNamedWorkspaceInOneCommand(t *testing.T) {
	// One command, not select-then-new: a failed select would put a
	// "doesn't exist" error first in the run's log (issue 522).
	executor := newFakeExecutor()

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandSelectWorkspace))

	require.NoError(t, err)
	assert.Equal(t, []call{{
		Dir:  "/work/tenant-a/stack-1/root",
		Name: "tofu",
		Args: []string{"workspace", "select", "-or-create=true", "-no-color", "tenant-a-stack-1"},
	}}, executor.calls)
}

func TestCredentialsReachTofuAsEnvironmentEntriesSortedByName(t *testing.T) {
	// Sorted so the same credentials always build the same command.
	input := command(domain.TerraformCommandInit)
	input.Environment = map[string]string{
		"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example",
		"ARM_CLIENT_ID":         "00000000-0000-0000-0000-000000000000",
		"AWS_ACCESS_KEY_ID":     "AKIAEXAMPLE",
		"GOOGLE_CREDENTIALS":    `{"type":"service_account","key":"a=b"}`,
	}
	executor := newFakeExecutor()

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, executor.calls, 1)
	assert.Equal(t, []string{
		"ARM_CLIENT_ID=00000000-0000-0000-0000-000000000000",
		"AWS_ACCESS_KEY_ID=AKIAEXAMPLE",
		"AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI-example",
		`GOOGLE_CREDENTIALS={"type":"service_account","key":"a=b"}`,
	}, executor.calls[0].Env)
}

func TestPlanWithNoChangesSavesThePlanAndReportsNoChanges(t *testing.T) {
	// Exit 0 under -detailed-exitcode is "no changes": nothing to count, so
	// the saved plan is not read back.
	executor := newFakeExecutor(succeed())

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandPlan))

	require.NoError(t, err)
	assert.Equal(t, runner.Result{}, result)
	assert.Equal(t, []call{{
		Dir:  "/work/tenant-a/stack-1/root",
		Name: "tofu",
		Args: []string{"plan", "-input=false", "-no-color", "-detailed-exitcode", "-out=tfplan"},
	}}, executor.calls)
}

func TestPlanDestroySavesADestroyPlan(t *testing.T) {
	executor := newFakeExecutor(succeed())

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandPlanDestroy))

	require.NoError(t, err)
	require.Len(t, executor.calls, 1)
	assert.Equal(t, []string{"plan", "-input=false", "-no-color", "-detailed-exitcode", "-out=tfplan", "-destroy"}, executor.calls[0].Args)
}

// savedPlanJSON is a minimal `tofu show -json` of a saved plan: one create,
// one update and one replace. Counted the way tofu's "Plan:" line counts, a
// replace is one add and one destroy, so this is 2 to add, 1 to change, 1 to
// destroy.
const savedPlanJSON = `{
  "format_version": "1.2",
  "resource_changes": [
    {"address": "aws_s3_bucket.logs", "mode": "managed", "type": "aws_s3_bucket", "name": "logs",
     "change": {"actions": ["create"], "after": {"bucket": "logs"}}},
    {"address": "aws_iam_role.ci", "mode": "managed", "type": "aws_iam_role", "name": "ci",
     "change": {"actions": ["update"], "before": {"name": "ci"}, "after": {"name": "ci-2"}}},
    {"address": "aws_instance.web", "mode": "managed", "type": "aws_instance", "name": "web",
     "change": {"actions": ["delete", "create"], "before": {"ami": "ami-1"}, "after": {"ami": "ami-2"}}}
  ]
}`

func TestPlanWithChangesCountsThemFromTheSavedPlan(t *testing.T) {
	// Exit 2 under -detailed-exitcode is a successful plan with changes.
	input := command(domain.TerraformCommandPlan)
	input.Environment = map[string]string{"AWS_ACCESS_KEY_ID": "AKIAEXAMPLE"}
	executor := newFakeExecutor(fail(exitError{code: 2}), printing(savedPlanJSON, "", nil))

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	assert.True(t, result.HasChanges)
	assert.Equal(t, domain.PlanSummary{Add: 2, Change: 1, Destroy: 1}, result.Summary)
	require.NotNil(t, result.Changes)
	assert.Equal(t, 3, result.Changes.Total)
}

func TestPlanWithChangesReadsBackTheFileItJustSaved(t *testing.T) {
	// The counts must be of the plan that will be applied: the same file, in
	// the same directory, under the same credentials.
	input := command(domain.TerraformCommandPlan)
	input.Environment = map[string]string{"AWS_ACCESS_KEY_ID": "AKIAEXAMPLE"}
	executor := newFakeExecutor(fail(exitError{code: 2}), printing(savedPlanJSON, "", nil))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, executor.calls, 2)
	assert.Equal(t, call{
		Dir:  "/work/tenant-a/stack-1/root",
		Env:  []string{"AWS_ACCESS_KEY_ID=AKIAEXAMPLE"},
		Name: "tofu",
		Args: []string{"show", "-json", "-no-color", "tfplan"},
	}, executor.calls[1])
}

func TestPlanThatExitsOneFailsWithoutReadingThePlan(t *testing.T) {
	executor := newFakeExecutor(fail(exitError{code: 1}))

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandPlan))

	var commandErr *runner.CommandError
	require.ErrorAs(t, err, &commandErr)
	assert.Equal(t, domain.TerraformCommandPlan, commandErr.Command)
	assert.ErrorIs(t, err, exitError{code: 1})
	assert.Equal(t, runner.Result{}, result)
	assert.Len(t, executor.calls, 1)
}

func TestPlanThatCouldNotStartFails(t *testing.T) {
	// No exit code at all, such as tofu missing from PATH, is a failure, not
	// "no changes".
	notFound := errors.New(`exec: "tofu": executable file not found in $PATH`)
	executor := newFakeExecutor(fail(notFound))

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandPlan))

	assert.ErrorIs(t, err, notFound)
	assert.Equal(t, runner.Result{}, result)
	assert.Len(t, executor.calls, 1)
}

func TestPlanFailsWhenTheSavedPlanCannotBeShown(t *testing.T) {
	// The counts are the plan's own, so failing to read them fails the plan,
	// with tofu's explanation from stderr.
	executor := newFakeExecutor(
		fail(exitError{code: 2}),
		printing("", "Error: Failed to read the given file as a state or plan file\n", exitError{code: 1}),
	)

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandPlan))

	var commandErr *runner.CommandError
	require.ErrorAs(t, err, &commandErr)
	assert.Equal(t, domain.TerraformCommandPlan, commandErr.Command)
	assert.ErrorIs(t, err, exitError{code: 1})
	assert.Contains(t, err.Error(), "Error: Failed to read the given file as a state or plan file")
	assert.Equal(t, runner.Result{}, result)
}

func TestPlanFailsWhenTheShownPlanIsNotJSON(t *testing.T) {
	executor := newFakeExecutor(fail(exitError{code: 2}), printing("Plan: 1 to add, 0 to change, 0 to destroy.\n", "", nil))

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandPlan))

	var commandErr *runner.CommandError
	require.ErrorAs(t, err, &commandErr)
	assert.Equal(t, domain.TerraformCommandPlan, commandErr.Command)
	assert.Equal(t, runner.Result{}, result)
}

// planWithConfig runs a plan with config, in a TMPDIR of the test's own,
// and returns the var file tofu was handed and the TMPDIR.
func planWithConfig(t *testing.T, config string) (varFile, string, []call) {
	t.Helper()
	tempDir := isolateTempDir(t)
	input := command(domain.TerraformCommandPlan)
	input.ConfigJSON = []byte(config)
	var seen varFile
	executor := newFakeExecutor(readingVarFile(t, &seen, nil))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	return seen, tempDir, executor.calls
}

func TestPlanHandsTheConfigToTofuAsAVarFile(t *testing.T) {
	seen, _, calls := planWithConfig(t, `{"region":"eu-west-1"}`)

	require.Len(t, calls, 1)
	assert.Equal(t, []string{"plan", "-input=false", "-no-color", "-detailed-exitcode", "-out=tfplan", "-var-file=" + seen.path}, calls[0].Args)
}

func TestVarFileHoldsTheConfigByteForByte(t *testing.T) {
	// A JSON var file takes "${team}" as a literal string, where a TF_VAR_
	// would read it as HCL; the spacing shows nothing re-encoded it.
	config := `{"region": "eu-west-1", "tags": {"owner": "${team}"}}`

	seen, _, _ := planWithConfig(t, config)

	assert.Equal(t, config, string(seen.content))
}

func TestVarFileIsWrittenInTMPDIROutsideTheTemplateTree(t *testing.T) {
	// The template tree is a hostile template's to shape; TMPDIR is the
	// sandbox's own.
	seen, tempDir, _ := planWithConfig(t, `{"region":"eu-west-1"}`)

	assert.Equal(t, tempDir, filepath.Dir(seen.path))
}

func TestVarFileIsNamedSoTofuReadsItAsJSON(t *testing.T) {
	// tofu reads a var file as JSON only by its .tfvars.json suffix.
	seen, _, _ := planWithConfig(t, `{"region":"eu-west-1"}`)

	assert.True(t, strings.HasSuffix(seen.path, ".tfvars.json"), seen.path)
}

func TestVarFileIsReadableByItsOwnerOnly(t *testing.T) {
	// The config can hold secrets a stack was given as variables.
	seen, _, _ := planWithConfig(t, `{"region":"eu-west-1"}`)

	assert.Equal(t, fs.FileMode(0o600), seen.mode)
}

func TestVarFileIsRemovedOnceThePlanSucceeds(t *testing.T) {
	isolateTempDir(t)
	input := command(domain.TerraformCommandPlan)
	input.ConfigJSON = []byte(`{"region":"eu-west-1"}`)
	var seen varFile
	executor := newFakeExecutor(readingVarFile(t, &seen, nil))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	assert.NoFileExists(t, seen.path)
}

func TestVarFileIsRemovedWhenThePlanFails(t *testing.T) {
	isolateTempDir(t)
	input := command(domain.TerraformCommandPlan)
	input.ConfigJSON = []byte(`{"region":"eu-west-1"}`)
	var seen varFile
	executor := newFakeExecutor(readingVarFile(t, &seen, exitError{code: 1}))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.Error(t, err)
	assert.NoFileExists(t, seen.path)
}

func TestPlanWithoutVariablesPassesNoVarFile(t *testing.T) {
	tests := []struct {
		name   string
		config []byte
	}{
		{name: "no config", config: nil},
		{name: "empty object", config: []byte(`{}`)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tempDir := isolateTempDir(t)
			input := command(domain.TerraformCommandPlan)
			input.ConfigJSON = test.config
			executor := newFakeExecutor()

			_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

			require.NoError(t, err)
			require.Len(t, executor.calls, 1)
			assert.Equal(t, []string{"plan", "-input=false", "-no-color", "-detailed-exitcode", "-out=tfplan"}, executor.calls[0].Args)
			entries, readErr := os.ReadDir(tempDir)
			require.NoError(t, readErr)
			assert.Empty(t, entries)
		})
	}
}

func TestConfigThatIsNotAJSONObjectFailsThePlanBeforeTofuRuns(t *testing.T) {
	tests := []struct {
		name   string
		config string
	}{
		{name: "null", config: `null`},
		{name: "array", config: `[{"region":"eu-west-1"}]`},
		{name: "string", config: `"eu-west-1"`},
		{name: "malformed", config: `{"region":`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			isolateTempDir(t)
			input := command(domain.TerraformCommandPlan)
			input.ConfigJSON = []byte(test.config)
			executor := newFakeExecutor()

			_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

			var commandErr *runner.CommandError
			require.ErrorAs(t, err, &commandErr)
			assert.Equal(t, domain.TerraformCommandPlan, commandErr.Command)
			assert.Empty(t, executor.calls)
		})
	}
}

func TestApplyRunsExactlyTheSavedPlanAndNoVariables(t *testing.T) {
	// What was approved is what runs: the saved plan file and nothing else.
	// The variables are inside the plan, so the run's config must not be
	// handed over again even when the request carries it.
	tests := []struct {
		name    string
		command domain.TerraformCommandType
	}{
		{name: "apply", command: domain.TerraformCommandApply},
		{name: "destroy", command: domain.TerraformCommandDestroy},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			isolateTempDir(t)
			input := command(test.command)
			input.ConfigJSON = []byte(`{"region":"eu-west-1"}`)
			executor := newFakeExecutor()

			_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, []call{{
				Dir:  "/work/tenant-a/stack-1/root",
				Name: "tofu",
				Args: []string{"apply", "-input=false", "-auto-approve", "-no-color", "tfplan"},
			}}, executor.calls)
		})
	}
}

func TestAutoApprovedApplyPlansAndAppliesWithTheRunsVariablesAndNoSavedPlan(t *testing.T) {
	isolateTempDir(t)
	config := `{"region":"eu-west-1"}`
	input := command(domain.TerraformCommandApplyAutoApprove)
	input.ConfigJSON = []byte(config)
	var seen varFile
	executor := newFakeExecutor(readingVarFile(t, &seen, nil))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, executor.calls, 1)
	assert.Equal(t, []string{"apply", "-input=false", "-auto-approve", "-no-color", "-var-file=" + seen.path}, executor.calls[0].Args)
	assert.Equal(t, config, string(seen.content))
}

// The closing lines below are OpenTofu's own, from the format strings in
// internal/command/views/apply.go (ResourceCount, matched against v1.12.5),
// as printed under -no-color. Each is preceded by the kind of resource
// progress lines a real apply prints, which must not be mistaken for counts.
// A destroy here is `tofu apply tfplan` of a destroy plan, so it closes with
// "Apply complete!" too; "Destroy complete!" is `tofu destroy`'s line, which
// openplan never runs, so it is not a case here.
func TestApplyCountsWhatItDidFromTofusClosingLine(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   runner.Result
	}{
		{
			name: "added changed destroyed",
			output: "aws_s3_bucket.logs: Creating...\n" +
				"aws_s3_bucket.logs: Creation complete after 2s [id=logs]\n" +
				"\n" +
				"Apply complete! Resources: 2 added, 1 changed, 3 destroyed.\n",
			want: runner.Result{HasChanges: true, Summary: domain.PlanSummary{Add: 2, Change: 1, Destroy: 3}},
		},
		{
			name: "imports are not counted",
			output: "aws_s3_bucket.logs: Importing... [id=logs]\n" +
				"aws_s3_bucket.logs: Import complete [id=logs]\n" +
				"\n" +
				"Apply complete! Resources: 1 imported, 0 added, 0 changed, 0 destroyed.\n",
			want: runner.Result{},
		},
		{
			name:   "imports beside changes",
			output: "Apply complete! Resources: 1 imported, 2 added, 0 changed, 1 destroyed.\n",
			want:   runner.Result{HasChanges: true, Summary: domain.PlanSummary{Add: 2, Destroy: 1}},
		},
		{
			name: "destroy plan applied",
			output: "aws_instance.web: Destroying... [id=i-0abc]\n" +
				"aws_instance.web: Destruction complete after 31s\n" +
				"\n" +
				"Apply complete! Resources: 0 added, 0 changed, 3 destroyed.\n",
			want: runner.Result{HasChanges: true, Summary: domain.PlanSummary{Destroy: 3}},
		},
		{
			name:   "forgotten resources are not counted",
			output: "Apply complete! Resources: 0 added, 0 changed, 1 destroyed, 2 forgotten.\n",
			want:   runner.Result{HasChanges: true, Summary: domain.PlanSummary{Destroy: 1}},
		},
		{
			name:   "nothing to do",
			output: "\nNo changes. Your infrastructure matches the configuration.\n\nApply complete! Resources: 0 added, 0 changed, 0 destroyed.\n",
			want:   runner.Result{},
		},
		{
			name:   "no closing line",
			output: "aws_s3_bucket.logs: Refreshing state... [id=logs]\n",
			want:   runner.Result{},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executor := newFakeExecutor(printing(test.output, "", nil))

			result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandApply))

			require.NoError(t, err)
			assert.Equal(t, test.want, result)
		})
	}
}

func TestApplyOutputStillReachesTheCommandsWriters(t *testing.T) {
	// The counts are read from a copy; the run's log must get every line.
	output := "aws_s3_bucket.logs: Creating...\n\nApply complete! Resources: 1 added, 0 changed, 0 destroyed.\n"
	var stdout, stderr bytes.Buffer
	input := command(domain.TerraformCommandApply)
	input.Stdout = &stdout
	input.Stderr = &stderr
	executor := newFakeExecutor(printing(output, "Warning: Argument is deprecated\n", nil))

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, output, stdout.String())
	assert.Equal(t, "Warning: Argument is deprecated\n", stderr.String())
}

func TestFailedApplyReportsNothingApplied(t *testing.T) {
	// A failure is the error alone, even after tofu printed a closing line:
	// a caller must not record counts for an apply that did not finish.
	executor := newFakeExecutor(printing("Apply complete! Resources: 1 added, 0 changed, 0 destroyed.\n", "", exitError{code: 1}))

	result, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandApply))

	require.Error(t, err)
	assert.Equal(t, runner.Result{}, result)
}

func TestEachCommandsFailureNamesThatCommand(t *testing.T) {
	// Callers branch on the failed command through errors.As, so each one
	// must carry its own name and keep tofu's error underneath.
	tests := []struct {
		name    string
		command domain.TerraformCommandType
	}{
		{name: "init", command: domain.TerraformCommandInit},
		{name: "select workspace", command: domain.TerraformCommandSelectWorkspace},
		{name: "plan", command: domain.TerraformCommandPlan},
		{name: "plan destroy", command: domain.TerraformCommandPlanDestroy},
		{name: "apply", command: domain.TerraformCommandApply},
		{name: "destroy", command: domain.TerraformCommandDestroy},
		{name: "auto-approved apply", command: domain.TerraformCommandApplyAutoApprove},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executor := newFakeExecutor(fail(exitError{code: 1}))

			_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(test.command))

			var commandErr *runner.CommandError
			require.ErrorAs(t, err, &commandErr)
			assert.Equal(t, test.command, commandErr.Command)
			assert.ErrorIs(t, err, exitError{code: 1})
		})
	}
}

func TestCancellingTheCallerStopsEveryTofuCommand(t *testing.T) {
	// A cancelled activity must stop tofu, not leave it planning or
	// applying. A plan with changes runs show as well, so it is scripted to
	// exit 2 and both of its calls are checked.
	tests := []struct {
		name    string
		command domain.TerraformCommandType
		steps   []step
	}{
		{name: "init", command: domain.TerraformCommandInit},
		{name: "select workspace", command: domain.TerraformCommandSelectWorkspace},
		{name: "plan and show", command: domain.TerraformCommandPlan, steps: []step{fail(exitError{code: 2}), printing(savedPlanJSON, "", nil)}},
		{name: "apply", command: domain.TerraformCommandApply},
		{name: "auto-approved apply", command: domain.TerraformCommandApplyAutoApprove},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executor := newFakeExecutor(test.steps...)

			_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(cancelled(), command(test.command))

			require.NoError(t, err)
			assertEveryCallCouldBeCancelled(t, executor)
		})
	}
}

func TestRequestWithoutWhereOrWhichWorkspaceIsRejectedBeforeTofuRuns(t *testing.T) {
	// Without a workspace name tofu would act on the "default" workspace's
	// state, which belongs to no stack.
	tests := []struct {
		name          string
		workspacePath string
		workspaceName string
	}{
		{name: "no path", workspacePath: "", workspaceName: workspaceName},
		{name: "blank path", workspacePath: " \t", workspaceName: workspaceName},
		{name: "no workspace name", workspacePath: workspacePath, workspaceName: ""},
		{name: "blank workspace name", workspacePath: workspacePath, workspaceName: "  "},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := command(domain.TerraformCommandSelectWorkspace)
			input.WorkspacePath = test.workspacePath
			input.WorkspaceName = test.workspaceName
			executor := newFakeExecutor()

			_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), input)

			require.Error(t, err)
			assert.Empty(t, executor.calls)
		})
	}
}

func TestUnsupportedCommandIsRejectedBeforeTofuRuns(t *testing.T) {
	executor := newFakeExecutor()

	_, err := runner.NewLocalTerraformRunnerWithExecutor(executor).Run(context.Background(), command(domain.TerraformCommandType("import")))

	require.Error(t, err)
	assert.Empty(t, executor.calls)
}

func TestCommandErrorReadsAsTheCommandThenItsError(t *testing.T) {
	err := &runner.CommandError{Command: domain.TerraformCommandPlan, Err: errors.New("exit status 1")}

	assert.Equal(t, "plan: exit status 1", err.Error())
}
