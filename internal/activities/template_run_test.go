package activities_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"

	"github.com/vishu42/openplan/internal/activities"
	"github.com/vishu42/openplan/internal/artifacts"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/runseal"
)

// terraformRun is one run on one executor whose Terraform commands print and
// return what the test scripts.
type terraformRun struct {
	t        *testing.T
	sandbox  *bodiesSandbox
	executor *activities.TemplateRunActivities
	prepared domain.PrepareWorkspaceActivityOutput
	sealed   []byte
	store    artifacts.PlanChangesStore
	// artifactRoot is the filesystem store's root, shared with the control
	// plane.
	artifactRoot string
}

// newTerraformRun prepares a run whose commands get credentials, sealed to
// the run's key as the control plane seals them.
func newTerraformRun(t *testing.T, credentials domain.RunCredentials) *terraformRun {
	t.Helper()
	store := artifactStore(t)
	sandbox := newBodiesSandbox()
	executor := newExecutor(t, sandbox, store)
	prepared := prepareRun(t, executor, run)
	sealed, err := runseal.Seal(prepared.PublicKey, credentials)
	require.NoError(t, err)
	return &terraformRun{
		t: t, sandbox: sandbox, executor: executor, prepared: prepared, sealed: sealed,
		store:        artifacts.NewPlanChangesStore(artifacts.NewFilesystemStore(store.FilesystemRoot)),
		artifactRoot: store.FilesystemRoot,
	}
}

// plan runs a plan command as plan-1, its sandbox running script on the
// request the body would get.
func (r *terraformRun) plan(script func(request terraformRequest, output io.Writer) (json.RawMessage, error)) error {
	_, err := r.planned(script)
	return err
}

// planned is plan, with what the command reported.
func (r *terraformRun) planned(script func(request terraformRequest, output io.Writer) (json.RawMessage, error)) (domain.RunTerraformActivityOutput, error) {
	r.sandbox.terraform = script
	return r.executor.RunTerraform(context.Background(), domain.RunTerraformActivityInput{
		TenantID: tenant, RunID: run, TerraformPath: r.prepared.WorkspacePath, WorkspaceName: "default",
		Command: domain.TerraformCommandPlan, LogName: "plan-1", SealedEnvironment: r.sealed,
	})
}

// planShowing runs a plan command as plan-1 through the run-terraform body
// itself, with tofu finding changes and showing the saved plan as show.
func (r *terraformRun) planShowing(show string) error {
	bodies := activities.NewBodies()
	activities.SetTerraformExecutor(bodies, tofuShowing(show))
	r.sandbox.handlers = bodies.Handlers()
	return r.plan(nil)
}

// tofuShowing is tofu whose plan has changes, exit 2 under
// -detailed-exitcode, and whose show prints the saved plan as the string.
type tofuShowing string

func (show tofuShowing) Run(_ context.Context, _ string, _ []string, stdout, _ io.Writer, _ string, args ...string) error {
	switch args[0] {
	case "plan":
		return exitCode(2)
	case "show":
		_, err := io.WriteString(stdout, string(show))
		return err
	}
	return nil
}

// exitCode is os/exec's error for a command that exited non-zero, reduced to
// the ExitCode method the runner reads.
type exitCode int

func (code exitCode) Error() string { return "exit status " + strconv.Itoa(int(code)) }

func (code exitCode) ExitCode() int { return int(code) }

// creating is a saved plan's `show -json` that creates one database whose
// after is after, with nothing in it marked sensitive.
func creating(after string) string {
	return `{"format_version":"1.2","resource_changes":[{"address":"aws_db_instance.main","mode":"managed",` +
		`"type":"aws_db_instance","name":"main","change":{"actions":["create"],"before":null,"after":` + after +
		`,"after_unknown":{},"before_sensitive":false,"after_sensitive":{}}}]}`
}

// uploadedChanges takes plan-1 through UploadLog and returns the change list
// it put in the artifact store, the copy FinishPlan records and the API
// serves.
func (r *terraformRun) uploadedChanges() string {
	r.t.Helper()
	require.NoError(r.t, r.uploadLog("plan-1"))
	body, err := r.store.GetPlanChanges(context.Background(), tenant, run)
	require.NoError(r.t, err)
	return string(body)
}

// uploadedAfter is the uploaded change list creating(after) gives, the after
// value aside: the row as PlanResourceChange encodes it.
func uploadedAfter(after string) string {
	return `{"changes":[{"address":"aws_db_instance.main","mode":"managed","type":"aws_db_instance","name":"main",` +
		`"provider_name":"","action":"create","after":` + after + `}],"total":1}`
}

// fullDisk puts plan-1's spool on a disk with no space left, /dev/full,
// where every write fails.
func (r *terraformRun) fullDisk() {
	r.t.Helper()
	if _, err := os.Stat("/dev/full"); err != nil {
		r.t.Skip("needs /dev/full, the device whose writes fail with no space left on device")
	}
	require.NoError(r.t, os.Symlink("/dev/full", filepath.Join(filepath.Dir(r.prepared.WorkspacePath), "logs", "plan-1.log")))
}

// log is what plan-1 spooled: the run's logs/ sits beside its workspace.
func (r *terraformRun) log() string {
	r.t.Helper()
	content, err := os.ReadFile(filepath.Join(filepath.Dir(r.prepared.WorkspacePath), "logs", "plan-1.log"))
	require.NoError(r.t, err)
	return string(content)
}

// prints is a command that prints text and ends with result and err.
func prints(text string, result string, err error) func(terraformRequest, io.Writer) (json.RawMessage, error) {
	return func(_ terraformRequest, output io.Writer) (json.RawMessage, error) {
		if _, writeErr := io.WriteString(output, text); writeErr != nil {
			return nil, writeErr
		}
		return json.RawMessage(result), err
	}
}

// fails is a plan that prints text and exits 1, its error worded as the
// runner words it and carried across the sandbox as text.
func fails(text string) func(terraformRequest, io.Writer) (json.RawMessage, error) {
	return prints(text, ``, errors.New("plan: exit status 1"))
}

// commandMessage is the message a failed command's error carries for the
// run to lead with (issue 522).
func commandMessage(t *testing.T, err error) string {
	t.Helper()
	var applicationErr *temporal.ApplicationError
	require.ErrorAs(t, err, &applicationErr)
	require.Equal(t, domain.TerraformCommandFailedErrorType, applicationErr.Type())
	var failure domain.TerraformCommandFailure
	require.NoError(t, applicationErr.Details(&failure))
	return failure.Message
}

var awsCredentials = domain.RunCredentials{
	Environment: map[string]string{"AWS_REGION": "eu-west-1", "AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"},
	Plain:       []string{"AWS_REGION"},
}

// @openspec backend/environment/handling#from-the-stack
// @openspec backend/environment/handling#from-the-template
func TestRunTerraformGivesTheCommandTheRunsCredentials(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	var environment map[string]string

	err := r.plan(func(request terraformRequest, _ io.Writer) (json.RawMessage, error) {
		environment = request.Environment
		return json.RawMessage(`{}`), nil
	})

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"AWS_REGION": "eu-west-1", "AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"}, environment)
}

func TestRunTerraformGivesTheCommandItsIdentityToken(t *testing.T) {
	token := &domain.IdentityToken{Value: "eyJ.token", FileVariable: "AWS_WEB_IDENTITY_TOKEN_FILE"}
	r := newTerraformRun(t, domain.RunCredentials{Environment: map[string]string{}, IdentityToken: token})
	var given *domain.IdentityToken

	err := r.plan(func(request terraformRequest, _ io.Writer) (json.RawMessage, error) {
		given = request.IdentityToken
		return json.RawMessage(`{}`), nil
	})

	require.NoError(t, err)
	assert.Equal(t, token, given)
}

// Run-log redaction (credentials, top tier): the spool is the log that is
// uploaded and published live, so what it holds is what anyone sees.

// A sandbox's own error text can quote what the command printed, and it
// becomes the run's error summary, which every viewer of the stack reads.
// @openspec backend/environment/handling#in-the-reason-it-failed
func TestRunTerraformRedactsTheSandboxsErrorText(t *testing.T) {
	r := newTerraformRun(t, domain.RunCredentials{
		Environment:   map[string]string{"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"},
		IdentityToken: &domain.IdentityToken{Value: "eyJ.token", FileVariable: "AWS_WEB_IDENTITY_TOKEN_FILE"},
	})

	err := r.plan(prints("", ``, errors.New("show saved plan: exit status 1: panic: eyJ.token wJalrXUtnFEMI-example")))

	require.Error(t, err)
	assert.Equal(t, "run terraform: show saved plan: exit status 1: panic: ****** ******", err.Error())
}

// A template can print its own token, cat-ing the file it was handed. Until
// it expires it assumes the role, so it is redacted like any secret.
func TestRunTerraformRedactsTheIdentityTokenFromTheLog(t *testing.T) {
	r := newTerraformRun(t, domain.RunCredentials{
		Environment:   map[string]string{},
		IdentityToken: &domain.IdentityToken{Value: "eyJ.token", FileVariable: "AWS_WEB_IDENTITY_TOKEN_FILE"},
	})

	err := r.plan(prints("token eyJ.token\n", `{}`, nil))

	require.NoError(t, err)
	assert.Equal(t, "token ******\n", r.log())
}

// @openspec backend/environment/handling#in-its-log
func TestRunTerraformRedactsEverySensitiveValueFromTheLog(t *testing.T) {
	r := newTerraformRun(t, domain.RunCredentials{Environment: map[string]string{
		"AWS_ACCESS_KEY_ID":     "AKIAEXAMPLE",
		"AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example",
	}})

	err := r.plan(prints("id AKIAEXAMPLE secret wJalrXUtnFEMI-example again AKIAEXAMPLE\n", `{}`, nil))

	require.NoError(t, err)
	assert.Equal(t, "id ****** secret ****** again ******\n", r.log())
}

// liveOutput is a Valkey that keeps what a command's output is published as.
type liveOutput struct{ published strings.Builder }

func (v *liveOutput) XAdd(ctx context.Context, entry *redis.XAddArgs) *redis.StringCmd {
	fmt.Fprint(&v.published, entry.Values)
	return redis.NewStringCmd(ctx)
}

func (*liveOutput) Expire(ctx context.Context, _ string, _ time.Duration) *redis.BoolCmd {
	return redis.NewBoolCmd(ctx)
}

func (*liveOutput) ExpireNX(ctx context.Context, _ string, _ time.Duration) *redis.BoolCmd {
	return redis.NewBoolCmd(ctx)
}

// Those who follow a run while it goes read this copy of its log.
// @openspec backend/environment/handling#in-its-log
func TestRunTerraformRedactsEverySensitiveValueFromTheLiveLog(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	live := &liveOutput{}
	r.executor.WithLiveLogs(live)

	err := r.plan(prints("key wJalrXUtnFEMI-example in eu-west-1\n", `{}`, nil))

	require.NoError(t, err)
	assert.Contains(t, live.published.String(), "key ****** in eu-west-1")
	assert.NotContains(t, live.published.String(), "wJalrXUtnFEMI-example")
}

// @openspec backend/environment/handling#a-variable-in-its-log
func TestRunTerraformKeepsValuesWhoseNameIsMarkedPlainInTheLog(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(prints("region eu-west-1, key wJalrXUtnFEMI-example\n", `{}`, nil))

	require.NoError(t, err)
	assert.Equal(t, "region eu-west-1, key ******\n", r.log())
}

// Replacing a shorter value before one that contains it leaves the rest of
// the longer secret in the log. Four nested values: a shortest-first order
// fails every time, and an unsorted one passes only in the 1 of 24 map
// orders that happen to be longest first.
func TestRunTerraformRedactsAValueContainingAnotherWhole(t *testing.T) {
	r := newTerraformRun(t, domain.RunCredentials{Environment: map[string]string{
		"TOKEN": "s3cr3t", "TOKEN_A": "s3cr3t-a", "TOKEN_AB": "s3cr3t-ab", "TOKEN_ABC": "s3cr3t-abc",
	}})

	err := r.plan(prints("s3cr3t-abc s3cr3t-ab s3cr3t-a s3cr3t\n", `{}`, nil))

	require.NoError(t, err)
	assert.Equal(t, "****** ****** ****** ******\n", r.log())
}

// An empty value matches between every byte: replacing it would bury the
// whole log in asterisks.
func TestRunTerraformSkipsEmptyValuesWhenRedacting(t *testing.T) {
	r := newTerraformRun(t, domain.RunCredentials{Environment: map[string]string{"AWS_SESSION_TOKEN": ""}})

	err := r.plan(prints("plan ok\n", `{}`, nil))

	require.NoError(t, err)
	assert.Equal(t, "plan ok\n", r.log())
}

// A failed command's own error: the first block it printed, read back from
// the spool, so it is redacted like the log is.

// @openspec backend/environment/handling#in-the-reason-it-failed
func TestRunTerraformFailsWithTheCommandsFirstErrorRedacted(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(fails("Planning...\n" +
		"Error: invalid credentials\n\n  key wJalrXUtnFEMI-example was rejected\n\n" +
		"Warning: deprecated argument\n"))

	assert.Equal(t, "Error: invalid credentials\n\n  key ****** was rejected", commandMessage(t, err))
}

// The AWS provider says it found no credentials first and why second, the
// cloud's own reason, as the run proving workload identity printed it (#821).
func TestRunTerraformFailureMessageKeepsTheErrorsAfterTheFirst(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(fails("Planning failed.\n\n" +
		"Error: No valid credential sources found\n\n  with provider[\"registry.opentofu.org/hashicorp/aws\"],\n\n" +
		"Error: failed to refresh cached credentials, operation error STS: AssumeRoleWithWebIdentity, " +
		"StatusCode: 403, api error AccessDenied: Not authorized to perform sts:AssumeRoleWithWebIdentity\n\n"))

	assert.Equal(t, "Error: No valid credential sources found\n\n  with provider[\"registry.opentofu.org/hashicorp/aws\"],\n\n"+
		"Error: failed to refresh cached credentials, operation error STS: AssumeRoleWithWebIdentity, "+
		"StatusCode: 403, api error AccessDenied: Not authorized to perform sts:AssumeRoleWithWebIdentity", commandMessage(t, err))
}

// Every error the message keeps comes from the redacted spool, so a
// credential in a later one is masked as in the first.
// @openspec backend/environment/handling#in-the-reason-it-failed
func TestRunTerraformFailureMessageMasksACredentialInALaterError(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(fails("Error: No valid credential sources found\n\n" +
		"Error: key wJalrXUtnFEMI-example was rejected\n"))

	assert.Equal(t, "Error: No valid credential sources found\n\nError: key ****** was rejected", commandMessage(t, err))
}

// The sandbox hands output over in frames cut anywhere, through a credential
// as easily as anywhere else. The message is read from the spool, after
// redaction, so it never holds the value.
func TestRunTerraformFailureMessageMasksACredentialSplitAcrossWrites(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(func(_ terraformRequest, output io.Writer) (json.RawMessage, error) {
		_, _ = io.WriteString(output, "Error: key wJalrXUt")
		_, _ = io.WriteString(output, "nFEMI-example was rejected\n")
		return nil, errors.New("plan: exit status 1")
	})

	assert.Equal(t, "Error: key ****** was rejected", commandMessage(t, err))
}

// The message is template-controlled text stored on every failed execution,
// so it is capped at 4096 bytes.
func TestRunTerraformFailureMessageIsCappedAt4096Bytes(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(fails("Error: " + strings.Repeat("x", 8192)))

	assert.Len(t, commandMessage(t, err), 4096)
}

// "é" is two bytes. "Error: " (7 bytes) and 4088 "é" make 8183 bytes; the
// cut at 4096 falls inside the 2045th "é" (7 + 2*2044 = 4095), which is
// dropped whole rather than left as half a rune.
func TestRunTerraformFailureMessageCapNeverSplitsARune(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(fails("Error: " + strings.Repeat("é", 4088)))

	message := commandMessage(t, err)
	assert.True(t, utf8.ValidString(message))
	assert.Len(t, message, 4095)
}

// The message is read from the spool's last MiB. A window that starts inside
// a line holds that line's end, which is no line's start even when it reads
// "Error: ", so it is not taken for an error (#538).
func TestRunTerraformFailureMessageSkipsTheLineItsWindowStartsIn(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	// The last MiB starts at "Error: inside a line\n" (21 bytes): the filler
	// line is a MiB less that, less "Error: the real one\n" (20) and its own
	// newline (1).
	err := r.plan(fails(strings.Repeat("x", 100) + "Error: inside a line\n" +
		strings.Repeat("f", 1<<20-42) + "\n" +
		"Error: the real one\n"))

	assert.Equal(t, "Error: the real one", commandMessage(t, err))
}

// A window that starts exactly on a line keeps that line: only a part of a
// line is skipped.
func TestRunTerraformFailureMessageKeepsTheLineItsWindowStartsOn(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	// The last MiB starts at "Error: the only error\n" (22 bytes): its detail
	// line is a MiB less that and the detail's own newline (1).
	err := r.plan(fails(strings.Repeat("x", 100) + "\n" + "Error: the only error\n" +
		"  " + strings.Repeat("f", 1<<20-25) + "\n"))

	assert.True(t, strings.HasPrefix(commandMessage(t, err), "Error: the only error\n  fff"), "the message starts at the window's first line")
}

// The failure's text is what the workflow wraps into the run's error
// summary, beside the message: it names the command's exit once (#540).
func TestRunTerraformFailureNamesTheCommandsExitOnce(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(fails("Error: Unsupported argument\n"))

	assert.Equal(t, 1, strings.Count(err.Error(), "run terraform: plan: exit status 1"))
}

// A retried command appends to the spool its earlier attempt wrote, so its
// message must be read from its own output, not lead with the earlier
// attempt's error (#537).
func TestRunTerraformFailsWithTheRetriedAttemptsOwnError(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	require.Error(t, r.plan(fails("Error: attempt one\n")))

	err := r.plan(fails("Error: attempt two\n"))

	assert.Equal(t, "Error: attempt two", commandMessage(t, err))
}

// A sandbox that fails after the command printed an error, such as one that
// lost the command's result, failed for its own reason, so the run leads
// with that, not with what the command said (#538).
func TestRunTerraformLeadsWithASandboxFaultOverTheErrorTheCommandPrinted(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(prints("Error: Unsupported argument\n", ``, errors.New("the activity's sandbox exited without a result (exit status 137)")))

	assert.EqualError(t, err, "run terraform: the activity's sandbox exited without a result (exit status 137)")
}

// A command that exits before it prints an error, as on a crash, still
// fails; it only has no message of its own to lead with. An indented
// "Error: " is part of some other text, not a diagnostic.
func TestRunTerraformFailsWithTheSandboxErrorWhenTheCommandPrintedNone(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(fails("Planning...\nWarning: Deprecated attribute\n  Error: indented\n"))

	assert.EqualError(t, err, "run terraform: plan: exit status 1")
}

// A log closes with its last write: the start of a credential the command
// printed last is held back until then, in case the rest follows. On a full
// disk that write fails, and so does the close. The command succeeded all
// the same, and an apply has changed infrastructure by then, so its result
// stands; only its log is short (#337).
func TestRunTerraformReportsASucceededCommandWhoseLogFailedToClose(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	r.fullDisk()

	output, err := r.planned(prints("wJalr", `{"HasChanges":true,"Summary":{"add":1}}`, nil))

	require.NoError(t, err)
	assert.Equal(t, domain.RunTerraformActivityOutput{HasChanges: true, Summary: domain.PlanSummary{Add: 1}}, output)
}

// A failed command whose log failed to close as well fails with its own
// error first, and the close's after it rather than instead of it (#337).
func TestRunTerraformFailsWithTheCommandsErrorBeforeItsLogsClose(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	r.fullDisk()

	err := r.plan(prints("wJalr", ``, errors.New("plan: exit status 1")))

	assert.ErrorContains(t, err, "run terraform: plan: exit status 1; close terraform log: ")
}

// uploadAndFinish takes plan-1 through UploadLog and FinishPlan, as the
// workflow does after the plan command, and returns the changes FinishPlan
// recorded.
func (r *terraformRun) uploadAndFinish() *domain.PlanChanges {
	r.t.Helper()
	ctx := context.Background()
	_, err := r.executor.UploadLog(ctx, domain.UploadLogActivityInput{TenantID: tenant, RunID: run, LogName: "plan-1"})
	require.NoError(r.t, err)
	db := newControlStore()
	_, err = activities.NewControlActivities(db, nil, nil).WithPlanChanges(r.store).FinishPlan(ctx, finishedWithChanges)
	require.NoError(r.t, err)
	require.Len(r.t, db.finishedPlans, 1)
	return db.finishedPlans[0].changes
}

// The changes travel beside the log, through the artifact store, rather than
// in the activity's output, which Temporal's history keeps.
func TestPlanChangesReachFinishPlanThroughTheUploadedLog(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	require.NoError(t, r.plan(prints("Plan: 1 to add.\n",
		`{"HasChanges":true,"Changes":{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}}`, nil)))

	changes := r.uploadAndFinish()

	assert.Equal(t, &domain.PlanChanges{Total: 1, Changes: []domain.PlanResourceChange{
		{Address: "aws_s3_bucket.logs", Action: domain.PlanChangeCreate},
	}}, changes)
}

// A retried plan whose sandbox returned no changes must not have an earlier
// attempt's list recorded as its own.
func TestRunTerraformDropsAnEarlierAttemptsChangesBeforeRunning(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	require.NoError(t, r.plan(prints("attempt 1\n",
		`{"HasChanges":true,"Changes":{"changes":[{"address":"aws_s3_bucket.logs","action":"create"}],"total":1}}`, nil)))
	require.NoError(t, r.plan(prints("attempt 2\n", `{"HasChanges":true}`, nil)))

	changes := r.uploadAndFinish()

	assert.Nil(t, changes)
}

// Change-list redaction (credentials, top tier): every viewer of the stack
// reads the list, and tofu masks only what the template declares sensitive,
// so the run's secrets are masked in it as they are in the log (#920).

// The issue's case: a Secret TF_VAR_ for a variable the template doesn't
// declare sensitive.
// @openspec backend/environment/handling#in-its-planned-changes
func TestPlanChangesUploadMasksAnEnvironmentSecretTofuDoesNotMarkSensitive(t *testing.T) {
	r := newTerraformRun(t, domain.RunCredentials{Environment: map[string]string{"TF_VAR_db_password": "correct-horse-battery"}})
	require.NoError(t, r.planShowing(creating(`{"password":"correct-horse-battery"}`)))

	uploaded := r.uploadedChanges()

	assert.JSONEq(t, uploadedAfter(`{"password":"******"}`), uploaded)
}

func TestPlanChangesUploadKeepsValuesWhoseNameIsMarkedPlain(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	require.NoError(t, r.planShowing(creating(`{"region":"eu-west-1"}`)))

	uploaded := r.uploadedChanges()

	assert.JSONEq(t, uploadedAfter(`{"region":"eu-west-1"}`), uploaded)
}

func TestPlanChangesUploadMasksTheIdentityToken(t *testing.T) {
	r := newTerraformRun(t, domain.RunCredentials{
		Environment:   map[string]string{},
		IdentityToken: &domain.IdentityToken{Value: "eyJ.token", FileVariable: "AWS_WEB_IDENTITY_TOKEN_FILE"},
	})
	require.NoError(t, r.planShowing(creating(`{"user_data":"token=eyJ.token"}`)))

	uploaded := r.uploadedChanges()

	assert.JSONEq(t, uploadedAfter(`{"user_data":"token=******"}`), uploaded)
}

// UploadLog: a log that cannot be uploaded on any attempt fails for good,
// rather than hold the run back through every retry before its log is
// recorded lost.

func (r *terraformRun) uploadLog(name string) error {
	_, err := r.executor.UploadLog(context.Background(), domain.UploadLogActivityInput{TenantID: tenant, RunID: run, LogName: name})
	return err
}

// retried reports whether Temporal would retry err under the activity's
// retry policy: anything but a non-retryable application error.
func retried(err error) bool {
	var applicationErr *temporal.ApplicationError
	return !errors.As(err, &applicationErr) || !applicationErr.NonRetryable()
}

func TestUploadLogOfACommandThatSpooledNothingIsNotRetried(t *testing.T) {
	// The command failed before it opened its spool, so no attempt will
	// find one.
	r := newTerraformRun(t, awsCredentials)

	err := r.uploadLog("plan-1")

	require.Error(t, err)
	assert.False(t, retried(err))
}

func TestUploadLogOfANameTheWorkflowCouldNotHaveGivenIsNotRetried(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.uploadLog("../plan-1")

	require.Error(t, err)
	assert.False(t, retried(err))
}

func TestUploadLogTheStoreRefusesIsRetried(t *testing.T) {
	// The store may be back on the next attempt. A file where its root
	// should be refuses every write, whoever the test runs as.
	r := newTerraformRun(t, awsCredentials)
	require.NoError(t, r.plan(prints("Plan: 1 to add.\n", `{}`, nil)))
	require.NoError(t, os.RemoveAll(r.artifactRoot))
	require.NoError(t, os.WriteFile(r.artifactRoot, nil, 0o600))

	err := r.uploadLog("plan-1")

	require.Error(t, err)
	assert.True(t, retried(err))
}
