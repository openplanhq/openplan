package activities_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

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
		store: artifacts.NewPlanChangesStore(artifacts.NewFilesystemStore(store.FilesystemRoot)),
	}
}

// plan runs a plan command as plan-1, its sandbox printing what script
// prints and returning what it returns.
func (r *terraformRun) plan(script func(output io.Writer) (json.RawMessage, error)) error {
	r.sandbox.terraform = script
	_, err := r.executor.RunTerraform(context.Background(), domain.RunTerraformActivityInput{
		TenantID: tenant, RunID: run, TerraformPath: r.prepared.WorkspacePath,
		Command: domain.TerraformCommandPlan, LogName: "plan-1", SealedEnvironment: r.sealed,
	})
	return err
}

// log is what plan-1 spooled: the run's logs/ sits beside its workspace.
func (r *terraformRun) log() string {
	r.t.Helper()
	content, err := os.ReadFile(filepath.Join(filepath.Dir(r.prepared.WorkspacePath), "logs", "plan-1.log"))
	require.NoError(r.t, err)
	return string(content)
}

func prints(text string, result string, err error) func(io.Writer) (json.RawMessage, error) {
	return func(output io.Writer) (json.RawMessage, error) {
		if _, writeErr := io.WriteString(output, text); writeErr != nil {
			return nil, writeErr
		}
		return json.RawMessage(result), err
	}
}

var awsCredentials = domain.RunCredentials{
	Environment: map[string]string{"AWS_REGION": "eu-west-1", "AWS_SECRET_ACCESS_KEY": "wJalrXUtnFEMI-example"},
	Plain:       []string{"AWS_REGION"},
}

func TestRunTerraformRedactsSensitiveCredentialsFromTheLogButNotPlainOnes(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(prints("region eu-west-1, key wJalrXUtnFEMI-example\n", `{}`, nil))

	require.NoError(t, err)
	assert.Equal(t, "region eu-west-1, key ******\n", r.log())
}

// A failed command's own error leads the run (issue 522), read back from the
// spool, so it is redacted like the log is.
func TestRunTerraformFailsWithTheCommandsFirstErrorRedacted(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)
	output := "Planning...\n" +
		"Error: invalid credentials\n\n  key wJalrXUtnFEMI-example was rejected\n\n" +
		"Warning: deprecated argument\n"

	err := r.plan(prints(output, ``, errors.New("exit status 1")))

	var applicationErr *temporal.ApplicationError
	require.ErrorAs(t, err, &applicationErr)
	assert.Equal(t, domain.TerraformCommandFailedErrorType, applicationErr.Type())
	var failure domain.TerraformCommandFailure
	require.NoError(t, applicationErr.Details(&failure))
	assert.Equal(t, "Error: invalid credentials\n\n  key ****** was rejected", failure.Message)
}

// A command killed before it printed an error, as on a timeout, still fails;
// it only has no message of its own to lead with.
func TestRunTerraformFailsWithTheSandboxErrorWhenTheCommandPrintedNone(t *testing.T) {
	r := newTerraformRun(t, awsCredentials)

	err := r.plan(prints("Planning...\n", ``, errors.New("signal: killed")))

	require.ErrorContains(t, err, "signal: killed")
	var applicationErr *temporal.ApplicationError
	assert.False(t, errors.As(err, &applicationErr))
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
