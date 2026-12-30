package workflows_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"

	"github.com/vishu42/openplan/internal/domain"
)

// planOutcome arranges what FinishPlan decides the plan comes to.
func (h *harness) planOutcome(outcome domain.PlanOutcome) {
	h.env.OnActivity(domain.FinishPlanActivityName, mock.Anything, mock.Anything).Return(outcome, nil)
}

// terraformAnswers arranges what every Terraform command reports.
func (h *harness) terraformAnswers(output domain.RunTerraformActivityOutput) {
	h.env.OnActivity(domain.RunTerraformActivityName, mock.Anything, mock.Anything).Return(output, nil)
}

// failCommand arranges for command to fail with err, and every other command
// to succeed with changes.
func (h *harness) failCommand(command domain.TerraformCommandType, err error) {
	h.env.OnActivity(domain.RunTerraformActivityName, mock.Anything, mock.Anything).Return(
		func(_ context.Context, input domain.RunTerraformActivityInput) (domain.RunTerraformActivityOutput, error) {
			if input.Command == command {
				return domain.RunTerraformActivityOutput{}, err
			}
			return domain.RunTerraformActivityOutput{HasChanges: true}, nil
		})
}

// commandAnswers arranges what each Terraform command reports; a command not
// named reports no changes.
func (h *harness) commandAnswers(outputs map[domain.TerraformCommandType]domain.RunTerraformActivityOutput) {
	h.env.OnActivity(domain.RunTerraformActivityName, mock.Anything, mock.Anything).Return(
		func(_ context.Context, input domain.RunTerraformActivityInput) (domain.RunTerraformActivityOutput, error) {
			return outputs[input.Command], nil
		})
}

// commandFailed is the failure RunTerraform reports when Terraform itself
// exits non-zero: non-retryable, carrying what the command said.
func commandFailed(said string) error {
	return temporal.NewNonRetryableApplicationError("terraform exited 1", domain.TerraformCommandFailedErrorType, nil,
		domain.TerraformCommandFailure{Message: said})
}

// The stub builders below fail one activity for one input and answer every
// other the way healthyActivities does.

// failStepRecord fails recording step.
func failStepRecord(step domain.TemplateRunStep, err error) func(context.Context, domain.TemplateRunStepActivityInput) error {
	return func(_ context.Context, input domain.TemplateRunStepActivityInput) error {
		if input.Step == step {
			return err
		}
		return nil
	}
}

// failStatusWrite fails recording status.
func failStatusWrite(status domain.TemplateRunStatus, err error) func(context.Context, domain.TemplateRunStatusActivityInput) error {
	return func(_ context.Context, input domain.TemplateRunStatusActivityInput) error {
		if input.Status == status {
			return err
		}
		return nil
	}
}

// failEvent fails recording event.
func failEvent(event domain.TemplateRunEvent, err error) func(context.Context, domain.TemplateRunEventActivityInput) error {
	return func(_ context.Context, input domain.TemplateRunEventActivityInput) error {
		if input.Event == event {
			return err
		}
		return nil
	}
}

// failUploadOf fails uploading the log named name.
func failUploadOf(name string, err error) func(context.Context, domain.UploadLogActivityInput) (domain.TemplateRunLog, error) {
	return func(_ context.Context, input domain.UploadLogActivityInput) (domain.TemplateRunLog, error) {
		if input.LogName == name {
			return domain.TemplateRunLog{}, err
		}
		return domain.TemplateRunLog{ContentType: "text/plain", SizeBytes: 42, UploadedAt: uploadedAt}, nil
	}
}

// failFirstEventAttempt fails every event's first attempt.
func failFirstEventAttempt(err error) func(context.Context, domain.TemplateRunEventActivityInput) error {
	return func(ctx context.Context, _ domain.TemplateRunEventActivityInput) error {
		if activity.GetInfo(ctx).Attempt == 1 {
			return err
		}
		return nil
	}
}

// failFirstUploadAttempt fails every log's first upload attempt.
func failFirstUploadAttempt(err error) func(context.Context, domain.UploadLogActivityInput) (domain.TemplateRunLog, error) {
	return func(ctx context.Context, _ domain.UploadLogActivityInput) (domain.TemplateRunLog, error) {
		if activity.GetInfo(ctx).Attempt == 1 {
			return domain.TemplateRunLog{}, err
		}
		return domain.TemplateRunLog{ContentType: "text/plain", SizeBytes: 42, UploadedAt: uploadedAt}, nil
	}
}

var executorWork = []string{
	domain.PrepareWorkspaceActivityName,
	domain.FetchSourceActivityName,
	domain.DownloadPlanActivityName,
	domain.RunTerraformActivityName,
	domain.UploadPlanActivityName,
}

// --- The plan workflow ---

func TestPlanWorkflowReadiesTheWorkspaceThenPlans(t *testing.T) {
	// The order is the contract: init needs the source, workspace selection
	// needs init, and the plan needs the workspace it plans in.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, []string{
		domain.PrepareWorkspaceActivityName,
		domain.FetchSourceActivityName,
		"terraform init",
		"terraform select_workspace",
		"terraform plan",
	}, h.sequence(executorWork...))
}

// @openspec ui/runs#plan
func TestPlanWorkflowForAPlanRunCompletesWithoutSavingAPlan(t *testing.T) {
	// A plan run is never applied, so a plan with changes is not kept.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunCompleted}, h.statuses())
	assert.Zero(t, h.attempts(domain.UploadPlanActivityName))
}

// @openspec backend/runs/approving#a-plan-with-changes
// @openspec ui/runs#apply
func TestPlanWorkflowForAnApplyRunWithChangesSavesThePlanAndLeavesTheRunWaitingForApproval(t *testing.T) {
	// The approval gate: the workflow ends with the run running, as
	// FinishPlan moved it to waiting, and nothing but an approval starts the
	// apply. Completing the run here would skip the gate.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning}, h.statuses())
	assert.Equal(t, 1, h.attempts(domain.UploadPlanActivityName))
	assert.Zero(t, h.attempts(domain.BeginApplyActivityName))
}

// @openspec backend/runs/approving#a-plan-with-changes
// @openspec ui/template-settings#a-destroy-with-something-to-remove
func TestPlanWorkflowForADestroyRunPlansADestroyAndSavesItForApproval(t *testing.T) {
	// A destroy goes through the same gate as an apply.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationDestroy))

	require.NoError(t, err)
	assert.Equal(t, []domain.TerraformCommandType{
		domain.TerraformCommandInit, domain.TerraformCommandSelectWorkspace, domain.TerraformCommandPlanDestroy,
	}, h.commands())
	assert.Equal(t, 1, h.attempts(domain.UploadPlanActivityName))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning}, h.statuses())
}

func TestPlanWorkflowSavesThePlanUnderANewlyCreatedPlanKey(t *testing.T) {
	// The plan phase creates the run's plan key; the apply phase reads it.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []domain.SealPlanKeyActivityInput{
		{TenantID: "tenant-1", RunID: "run-1", PublicKey: []byte("executor-key"), Create: true},
	}, inputsOf[domain.SealPlanKeyActivityInput](h, domain.SealPlanKeyActivityName))
	assert.Equal(t, []domain.PlanArtifactActivityInput{
		{TenantID: "tenant-1", RunID: "run-1", TerraformPath: workspacePath + "/source/network", SealedPlanKey: []byte("sealed-plan-key")},
	}, inputsOf[domain.PlanArtifactActivityInput](h, domain.UploadPlanActivityName))
}

// @openspec backend/runs/approving#a-plan-with-no-changes
// @openspec ui/runs#an-apply-with-nothing-to-change
func TestPlanWorkflowForAnApplyRunWithNoChangesSavesNoPlanAndCompletes(t *testing.T) {
	h := newHarness(t)
	h.terraformAnswers(domain.RunTerraformActivityOutput{HasChanges: false})
	h.planOutcome(domain.PlanOutcomeNoChanges)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Zero(t, h.attempts(domain.UploadPlanActivityName))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunCompleted}, h.statuses())
	assert.Empty(t, h.events())
}

// @openspec backend/runs/approving#a-plan-with-no-changes
// @openspec ui/template-settings#a-destroy-with-nothing-to-remove
func TestPlanWorkflowForADestroyWithNothingLeftRecordsTheTemplateDestroyedThenCompletes(t *testing.T) {
	// Nothing left to destroy means the stack template is gone: the event is
	// what moves it, and it must land before the run reads as completed.
	h := newHarness(t)
	h.terraformAnswers(domain.RunTerraformActivityOutput{HasChanges: false})
	h.planOutcome(domain.PlanOutcomeNoChanges)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationDestroy))

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunEventActivityInput{{
		RunID: "run-1", TenantID: "tenant-1", StackTemplateID: "stack-template-1",
		Operation: domain.OperationDestroy, Event: domain.TemplateRunDestroyed,
	}}, h.events())
	// running, then the event, then completed.
	assert.Equal(t, []string{
		domain.RecordTemplateRunStatusActivityName,
		domain.RecordTemplateRunEventActivityName,
		domain.RecordTemplateRunStatusActivityName,
	}, h.sequence(domain.RecordTemplateRunEventActivityName, domain.RecordTemplateRunStatusActivityName))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunCompleted}, h.statuses())
}

func TestPlanWorkflowHandsThePlansFindingsToFinishPlan(t *testing.T) {
	h := newHarness(t)
	h.terraformAnswers(domain.RunTerraformActivityOutput{HasChanges: true, Summary: domain.PlanSummary{Add: 3, Change: 1, Destroy: 2}})
	h.planOutcome(domain.PlanOutcomeWaiting)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []domain.FinishPlanActivityInput{{
		TenantID: "tenant-1", RunID: "run-1", StackTemplateID: "stack-template-1",
		Operation: domain.OperationApply, HasChanges: true, Summary: domain.PlanSummary{Add: 3, Change: 1, Destroy: 2},
	}}, inputsOf[domain.FinishPlanActivityInput](h, domain.FinishPlanActivityName))
}

func TestPlanWorkflowFailsTheRunOnAnOutcomeItDoesNotKnow(t *testing.T) {
	h := newHarness(t)
	h.planOutcome("archived")

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.ErrorContains(t, err, `unknown plan outcome "archived"`)
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunFailed}, h.statuses())
}

func TestPlanWorkflowRejectsAnAutoApprovedRunBeforeOpeningASession(t *testing.T) {
	// An auto-approved run has no plan to wait on; planning it would park an
	// apply nobody is going to approve.
	h := newHarness(t)

	err := h.run(domain.TemplatePlanWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.ErrorContains(t, err, "does not plan an auto-approved apply run")
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
	assert.Zero(t, h.attempts(domain.PrepareWorkspaceActivityName))
}

func TestPlanWorkflowRejectsAnUnknownOperation(t *testing.T) {
	h := newHarness(t)

	err := h.run(domain.TemplatePlanWorkflowName, runInput("import"))

	require.ErrorContains(t, err, `unsupported template run operation "import"`)
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
	assert.Zero(t, h.attempts(domain.PrepareWorkspaceActivityName))
}

func TestPlanWorkflowStatusWritesCarryThePlanPhaseAndItsWorkflowID(t *testing.T) {
	// The status write records on the execution that wrote it, so a stuck
	// run can be traced to its workflow.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.runAs("template-run/tenant-1/run-1", domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	running := h.statusWrite(domain.TemplateRunRunning)
	assert.Equal(t, domain.RunPhasePlan, running.Phase)
	assert.Equal(t, "template-run/tenant-1/run-1", running.WorkflowID)
}

// --- The apply workflow ---

// @openspec backend/runs/approving#a-plan-that-waits
// @openspec ui/run#approving-a-plan
func TestApplyWorkflowRestoresTheSavedPlanBeforeInitThenAppliesIt(t *testing.T) {
	// An approval applies exactly the reviewed plan: it is put back before
	// init, so init installs the providers its lock file names, and the
	// command applies that plan rather than planning afresh.
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []string{
		domain.PrepareWorkspaceActivityName,
		domain.FetchSourceActivityName,
		domain.DownloadPlanActivityName,
		"terraform init",
		"terraform select_workspace",
		"terraform apply",
	}, h.sequence(executorWork...))
}

// @openspec ui/run#approving-a-plan
func TestApplyWorkflowRestoresThePlanThisRunSavedUnderItsExistingKey(t *testing.T) {
	// Create false: the apply reads the key the plan phase made. A fresh key
	// could not open the saved plan.
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []domain.SealPlanKeyActivityInput{
		{TenantID: "tenant-1", RunID: "run-1", PublicKey: []byte("executor-key"), Create: false},
	}, inputsOf[domain.SealPlanKeyActivityInput](h, domain.SealPlanKeyActivityName))
	assert.Equal(t, []domain.PlanArtifactActivityInput{
		{TenantID: "tenant-1", RunID: "run-1", TerraformPath: workspacePath + "/source/network", SealedPlanKey: []byte("sealed-plan-key")},
	}, inputsOf[domain.PlanArtifactActivityInput](h, domain.DownloadPlanActivityName))
}

// @openspec backend/runs/approving#an-apply-that-skips-the-approval
// @openspec ui/runs#auto-apply
func TestApplyWorkflowForAnAutoApprovedRunPlansThenAppliesThatPlan(t *testing.T) {
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Equal(t, []domain.TerraformCommandType{
		domain.TerraformCommandInit, domain.TerraformCommandSelectWorkspace, domain.TerraformCommandPlan, domain.TerraformCommandApply,
	}, h.commands())
}

func TestApplyWorkflowForAnAutoApprovedRunKeepsItsPlanInTheWorkspace(t *testing.T) {
	// The plan is applied where it was made: nothing is saved to the
	// artifact store, and nothing is put back.
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Zero(t, h.attempts(domain.SealPlanKeyActivityName))
	assert.Zero(t, h.attempts(domain.UploadPlanActivityName))
	assert.Zero(t, h.attempts(domain.DownloadPlanActivityName))
}

func TestApplyWorkflowRecordsAnAutoApprovedPlanBetweenThePlanAndItsApply(t *testing.T) {
	// Recorded before the apply starts, the list shows while it runs, and
	// stays if it fails.
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Equal(t, []string{
		"terraform init",
		"terraform select_workspace",
		"terraform plan",
		domain.RecordAutoApprovedPlanActivityName,
		"terraform apply",
	}, h.sequence(domain.RunTerraformActivityName, domain.RecordAutoApprovedPlanActivityName))
}

func TestApplyWorkflowRecordsTheAutoApprovedPlansOwnCounts(t *testing.T) {
	// The plan's counts, not the apply's, which the applied event records.
	h := newHarness(t)
	h.commandAnswers(map[domain.TerraformCommandType]domain.RunTerraformActivityOutput{
		domain.TerraformCommandPlan:  {HasChanges: true, Summary: domain.PlanSummary{Add: 2, Destroy: 1}},
		domain.TerraformCommandApply: {HasChanges: true, Summary: domain.PlanSummary{Add: 1}},
	})

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Equal(t, []domain.RecordAutoApprovedPlanActivityInput{
		{TenantID: "tenant-1", RunID: "run-1", Summary: domain.PlanSummary{Add: 2, Destroy: 1}},
	}, inputsOf[domain.RecordAutoApprovedPlanActivityInput](h, domain.RecordAutoApprovedPlanActivityName))
}

func TestApplyWorkflowRecordsWhatAnAutoApprovedApplyDidAsApplied(t *testing.T) {
	// The applied event carries the apply's counts, which can differ from
	// the plan's: an apply can stop short of its plan.
	h := newHarness(t)
	h.commandAnswers(map[domain.TerraformCommandType]domain.RunTerraformActivityOutput{
		domain.TerraformCommandPlan:  {HasChanges: true, Summary: domain.PlanSummary{Add: 2, Destroy: 1}},
		domain.TerraformCommandApply: {HasChanges: true, Summary: domain.PlanSummary{Add: 1}},
	})

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunEventActivityInput{{
		RunID: "run-1", TenantID: "tenant-1", StackTemplateID: "stack-template-1",
		Operation: domain.OperationApply, Event: domain.TemplateRunApplied, Summary: &domain.PlanSummary{Add: 1},
	}}, h.events())
}

func TestApplyWorkflowStillAppliesAnAutoApprovedPlanWithNothingToChange(t *testing.T) {
	// As `tofu apply -auto-approve` applies one.
	h := newHarness(t)
	h.commandAnswers(map[domain.TerraformCommandType]domain.RunTerraformActivityOutput{})

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Equal(t, []domain.TerraformCommandType{
		domain.TerraformCommandInit, domain.TerraformCommandSelectWorkspace, domain.TerraformCommandPlan, domain.TerraformCommandApply,
	}, h.commands())
}

func TestApplyWorkflowRecordsNoAutoApprovedPlanWithNothingToChange(t *testing.T) {
	// No changes, no list: the run's Changes view says the apply changed
	// nothing.
	h := newHarness(t)
	h.commandAnswers(map[domain.TerraformCommandType]domain.RunTerraformActivityOutput{})

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Zero(t, h.attempts(domain.RecordAutoApprovedPlanActivityName))
}

func TestApplyWorkflowForAnAutoApprovedRunWhosePlanFailsAppliesNothing(t *testing.T) {
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandPlan, commandFailed("Error: Unsupported argument"))

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.Error(t, err)
	assert.Equal(t, []domain.TerraformCommandType{
		domain.TerraformCommandInit, domain.TerraformCommandSelectWorkspace, domain.TerraformCommandPlan,
	}, h.commands())
}

func TestApplyWorkflowForAnAutoApprovedRunAppliesNothingWhenItsPlanCannotBeRecorded(t *testing.T) {
	// The list is recorded before the apply, or the apply does not run: a
	// run that changed infrastructure would otherwise have no list of it.
	h := newHarness(t)
	h.env.OnActivity(domain.RecordAutoApprovedPlanActivityName, mock.Anything, mock.Anything).Return(errors.New("connection reset by peer"))

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.ErrorContains(t, err, "connection reset by peer")
	assert.Equal(t, []domain.TerraformCommandType{
		domain.TerraformCommandInit, domain.TerraformCommandSelectWorkspace, domain.TerraformCommandPlan,
	}, h.commands())
}

func TestApplyWorkflowRecordsWhatTheApplyDidThenCompletes(t *testing.T) {
	// The applied event carries the apply's own counts, which is what the
	// stack template records as live.
	h := newHarness(t)
	h.terraformAnswers(domain.RunTerraformActivityOutput{HasChanges: true, Summary: domain.PlanSummary{Add: 4}})

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunEventActivityInput{{
		RunID: "run-1", TenantID: "tenant-1", StackTemplateID: "stack-template-1",
		Operation: domain.OperationApply, Event: domain.TemplateRunApplied, Summary: &domain.PlanSummary{Add: 4},
	}}, h.events())
	// BeginApply moved the run to running; the workflow writes only its end.
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunCompleted}, h.statuses())
}

func TestApplyWorkflowForADestroyMarksTheTemplateDestroyingBeforeTheCommandAndDestroyedAfter(t *testing.T) {
	h := newHarness(t)
	h.terraformAnswers(domain.RunTerraformActivityOutput{HasChanges: true, Summary: domain.PlanSummary{Destroy: 5}})

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationDestroy))

	require.NoError(t, err)
	assert.Equal(t, []string{
		"terraform init",
		"terraform select_workspace",
		domain.RecordTemplateRunEventActivityName,
		"terraform destroy",
		domain.RecordTemplateRunEventActivityName,
	}, h.sequence(domain.RunTerraformActivityName, domain.RecordTemplateRunEventActivityName))
	assert.Equal(t, []domain.TemplateRunEventActivityInput{
		{RunID: "run-1", TenantID: "tenant-1", StackTemplateID: "stack-template-1", Operation: domain.OperationDestroy, Event: domain.TemplateRunDestroying},
		{RunID: "run-1", TenantID: "tenant-1", StackTemplateID: "stack-template-1", Operation: domain.OperationDestroy, Event: domain.TemplateRunDestroyed, Summary: &domain.PlanSummary{Destroy: 5}},
	}, h.events())
}

func TestApplyWorkflowForADestroyAppliesTheSavedDestroyPlan(t *testing.T) {
	// A destroy is gated like an apply: what runs is the reviewed plan.
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationDestroy))

	require.NoError(t, err)
	assert.Equal(t, 1, h.attempts(domain.DownloadPlanActivityName))
}

func TestApplyWorkflowClaimsTheRunUnderItsOwnWorkflowID(t *testing.T) {
	h := newHarness(t)

	err := h.runAs("template-run/tenant-1/run-1/apply", domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationApply)))

	require.NoError(t, err)
	assert.Equal(t, []domain.BeginApplyActivityInput{
		{TenantID: "tenant-1", RunID: "run-1", AutoApprove: true, WorkflowID: "template-run/tenant-1/run-1/apply"},
	}, inputsOf[domain.BeginApplyActivityInput](h, domain.BeginApplyActivityName))
}

// @openspec backend/runs/approving#a-plan-that-was-approved
func TestApplyWorkflowThatLosesItsClaimEndsQuietlyWithoutRunningAnything(t *testing.T) {
	// A discard won the run first and already recorded its end: the apply
	// must neither touch an executor nor overwrite that status.
	h := newHarness(t)
	h.env.OnActivity(domain.BeginApplyActivityName, mock.Anything, mock.Anything).Return(domain.BeginApplyActivityOutput{Claimed: false}, nil)

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Empty(t, h.statuses())
	assert.Zero(t, h.attempts(domain.PrepareWorkspaceActivityName))
	assert.Zero(t, h.attempts(domain.RunTerraformActivityName))
}

func TestApplyWorkflowRejectsAPlanRun(t *testing.T) {
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationPlan))

	require.ErrorContains(t, err, "does not apply a plan run")
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
	assert.Zero(t, h.attempts(domain.BeginApplyActivityName))
}

func TestApplyWorkflowRejectsAnAutoApprovedDestroy(t *testing.T) {
	// A destroy always goes through the approval gate.
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, autoApproved(runInput(domain.OperationDestroy)))

	require.ErrorContains(t, err, "a destroy run cannot be auto-approved")
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
	assert.Zero(t, h.attempts(domain.BeginApplyActivityName))
}

// --- Failure and cleanup ---

// @openspec ui/run#a-command-that-failed
func TestFailedCommandFailsTheRunWithWhatTheCommandSaid(t *testing.T) {
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandPlan, commandFailed("Error: Unsupported argument"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	failed := h.statusWrite(domain.TemplateRunFailed)
	assert.Equal(t, "Error: Unsupported argument", failed.CommandError)
	assert.Contains(t, failed.ErrorSummary, "template run activity failed:")
	assert.Contains(t, failed.ErrorSummary, "terraform exited 1")
	assert.Zero(t, h.attempts(domain.FinishPlanActivityName))
}

// @openspec ui/run#a-command-that-failed
func TestFailedCommandFailsTheRunNamingTheCommand(t *testing.T) {
	// The run's page titles what the command said with the command's name,
	// so the run carries it rather than leave the page to guess it from
	// whichever command logged last (#536). Init and workspace selection ran
	// before it and succeeded.
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandPlan, commandFailed("Error: Unsupported argument"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	assert.Equal(t, domain.TerraformCommandPlan, h.statusWrite(domain.TemplateRunFailed).FailedCommand)
}

func TestFailedCommandThatSaidNothingLeavesTheFailedCommandEmpty(t *testing.T) {
	// The command names what it said: with nothing said, the run has no
	// command error for it to name.
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandPlan, errors.New("plan: signal: killed"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	assert.Empty(t, h.statusWrite(domain.TemplateRunFailed).FailedCommand)
}

func TestFailedCommandsSummaryNamesItsExitOnce(t *testing.T) {
	// Shaped as RunTerraform fails: the wrapper, the command's exit as its
	// cause, and what the command said as its detail (#540).
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandPlan, temporal.NewApplicationErrorWithCause("run terraform: plan: exit status 1",
		domain.TerraformCommandFailedErrorType, errors.New("plan: exit status 1"),
		domain.TerraformCommandFailure{Message: "Error: Unsupported argument"}))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	assert.Equal(t, 1, strings.Count(h.statusWrite(domain.TemplateRunFailed).ErrorSummary, "run terraform: plan: exit status 1"))
}

func TestFailureThatIsNotACommandsLeavesTheCommandErrorEmpty(t *testing.T) {
	// Only a Terraform command's failure has command output to show. This
	// failure carries a detail shaped like a command's, so only its error
	// type says it is not one.
	h := newHarness(t)
	h.env.OnActivity(domain.FetchSourceActivityName, mock.Anything, mock.Anything).Return(
		domain.FetchSourceActivityOutput{}, temporal.NewNonRetryableApplicationError("repository gone", "RepositoryNotFound", nil,
			struct{ Message string }{Message: "fatal: repository not found"}))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	failed := h.statusWrite(domain.TemplateRunFailed)
	assert.Empty(t, failed.CommandError)
	assert.Contains(t, failed.ErrorSummary, "repository gone")
}

func TestWorkspaceIsCleanedUpAndTheKeyReleasedWhenACommandFails(t *testing.T) {
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandApply, commandFailed("Error: quota exceeded"))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	assert.Equal(t, []domain.ReleaseRunKeyActivityInput{{TenantID: "tenant-1", RunID: "run-1"}},
		inputsOf[domain.ReleaseRunKeyActivityInput](h, domain.ReleaseRunKeyActivityName))
	assert.Equal(t, []domain.CleanupWorkspaceActivityInput{{TenantID: "tenant-1", RunID: "run-1", WorkspacePath: workspacePath, DeletePlan: true}},
		inputsOf[domain.CleanupWorkspaceActivityInput](h, domain.CleanupWorkspaceActivityName))
}

func TestPlanPhaseCleanupKeepsTheSavedPlanForTheApply(t *testing.T) {
	// The apply is the saved plan's last reader; the plan phase deleting it
	// would leave nothing to approve.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []domain.CleanupWorkspaceActivityInput{{TenantID: "tenant-1", RunID: "run-1", WorkspacePath: workspacePath, DeletePlan: false}},
		inputsOf[domain.CleanupWorkspaceActivityInput](h, domain.CleanupWorkspaceActivityName))
}

func TestFailedCleanupDoesNotFailACompletedRun(t *testing.T) {
	// Cleanup is best effort: what it leaves behind is a directory and an
	// unreadable plan file, never a reason to fail a run that succeeded.
	h := newHarness(t)
	h.env.OnActivity(domain.CleanupWorkspaceActivityName, mock.Anything, mock.Anything).Return(errors.New("executor gone"))
	h.env.OnActivity(domain.ReleaseRunKeyActivityName, mock.Anything, mock.Anything).Return(errors.New("executor gone"))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunCompleted}, h.statuses())
}

func TestWorkspaceThatWasNeverPreparedHasNothingToCleanUp(t *testing.T) {
	h := newHarness(t)
	h.env.OnActivity(domain.PrepareWorkspaceActivityName, mock.Anything, mock.Anything).Return(
		domain.PrepareWorkspaceActivityOutput{}, errors.New("disk full"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.ErrorContains(t, err, "disk full")
	assert.Zero(t, h.attempts(domain.ReleaseRunKeyActivityName))
	assert.Zero(t, h.attempts(domain.CleanupWorkspaceActivityName))
}

func TestFailedStepRecordFailsTheStepWithoutRunningItsActivity(t *testing.T) {
	// A step whose record failed would run while the run page showed the
	// step before it; the step fails instead.
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunStepActivityName, mock.Anything, mock.Anything).Return(
		failStepRecord(domain.TemplateRunStepFetchingSource, errors.New("database unavailable")))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.ErrorContains(t, err, "database unavailable")
	assert.Zero(t, h.attempts(domain.FetchSourceActivityName))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunFailed}, h.statuses())
}

// @openspec backend/stacks/deleting#a-template-that-was-applied
func TestApplyWhoseApplyingStepCannotBeRecordedAppliesNothing(t *testing.T) {
	// Deleting a stack asks whether a run on it ever got this far, so nothing
	// is applied before that is recorded.
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunStepActivityName, mock.Anything, mock.Anything).Return(
		failStepRecord(domain.TemplateRunStepApplying, errors.New("database unavailable")))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.ErrorContains(t, err, "database unavailable")
	assert.Equal(t, []domain.TerraformCommandType{domain.TerraformCommandInit, domain.TerraformCommandSelectWorkspace}, h.commands())
}

func TestRunWhoseFailureCannotBeRecordedSurfacesBothErrors(t *testing.T) {
	// The persisted status no longer matches the run, so the workflow's
	// error says so rather than hide it behind the original failure.
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandPlan, commandFailed("Error: bad config"))
	h.env.OnActivity(domain.RecordTemplateRunStatusActivityName, mock.Anything, mock.Anything).Return(
		failStatusWrite(domain.TemplateRunFailed, errors.New("database unavailable")))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.Error(t, err)
	assert.ErrorContains(t, err, "terraform exited 1")
	assert.ErrorContains(t, err, "also failed to persist failure status")
	assert.ErrorContains(t, err, "database unavailable")
}

// --- Failures at the approval gate and on the stack template ---

func TestApplyWhoseSavedPlanCannotBeRestoredRunsNoCommandAndFails(t *testing.T) {
	// Without the reviewed plan, any apply would apply something nobody
	// approved.
	h := newHarness(t)
	h.env.OnActivity(domain.DownloadPlanActivityName, mock.Anything, mock.Anything).Return(errors.New("plan object missing"))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.ErrorContains(t, err, "plan object missing")
	assert.Empty(t, h.commands())
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
}

func TestPlanWhosePlanCannotBeSavedFailsInsteadOfWaitingForApproval(t *testing.T) {
	// A run left waiting on a plan that was never saved could be approved
	// and then have nothing to apply.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)
	h.env.OnActivity(domain.UploadPlanActivityName, mock.Anything, mock.Anything).Return(errors.New("object store unavailable"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.ErrorContains(t, err, "object store unavailable")
	assert.Zero(t, h.attempts(domain.FinishPlanActivityName))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunFailed}, h.statuses())
}

func TestPlanWhosePlanKeyCannotBeSealedSavesNothingAndFails(t *testing.T) {
	// An upload without a sealed key would store a plan nobody can open.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)
	h.env.OnActivity(domain.SealPlanKeyActivityName, mock.Anything, mock.Anything).Return(
		domain.SealPlanKeyActivityOutput{}, errors.New("key store unavailable"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.ErrorContains(t, err, "key store unavailable")
	assert.Zero(t, h.attempts(domain.UploadPlanActivityName))
	assert.Zero(t, h.attempts(domain.FinishPlanActivityName))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunFailed}, h.statuses())
}

// @openspec backend/environment/handling#a-switch-that-is-neither-true-nor-false
func TestRunWhoseCredentialsCannotBeSealedRunsNoCommandAndFailsWithTheReason(t *testing.T) {
	h := newHarness(t)
	h.env.OnActivity(domain.SealRunCredentialsActivityName, mock.Anything, mock.Anything).Return(
		domain.SealRunCredentialsActivityOutput{}, errors.New("the switch is neither true nor false"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	assert.Zero(t, h.attempts(domain.RunTerraformActivityName))
	assert.Contains(t, h.statusWrite(domain.TemplateRunFailed).ErrorSummary, "the switch is neither true nor false")
}

func TestApplyWhoseClaimCannotBeMadeFailsTheRunWithoutRunningAnything(t *testing.T) {
	// A swallowed claim error would leave the run approved with nothing
	// carrying it.
	h := newHarness(t)
	h.env.OnActivity(domain.BeginApplyActivityName, mock.Anything, mock.Anything).Return(
		domain.BeginApplyActivityOutput{}, errors.New("database unavailable"))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.ErrorContains(t, err, "database unavailable")
	assert.Zero(t, h.attempts(domain.PrepareWorkspaceActivityName))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
}

func TestApplyWhoseAppliedEventCannotBeRecordedFailsTheRun(t *testing.T) {
	// The event is what moves the stack template's status; a run that
	// completed without it would leave the template showing the old state.
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunEventActivityName, mock.Anything, mock.Anything).Return(
		failEvent(domain.TemplateRunApplied, errors.New("database unavailable")))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.ErrorContains(t, err, "database unavailable")
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
}

func TestApplyWhoseAppliedEventFailsOnceStillCompletesWithItRecorded(t *testing.T) {
	// The worst moment for a dropped connection: the infrastructure has
	// changed. The event is idempotent, so it is tried again with the same
	// snapshot, which the second attempt records, and the run completes
	// rather than reading failed.
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunEventActivityName, mock.Anything, mock.Anything).Return(
		failFirstEventAttempt(errors.New("connection reset")))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	// What healthyActivities' apply did: 2 to add, 1 to change.
	applied := domain.TemplateRunEventActivityInput{
		RunID: "run-1", TenantID: "tenant-1", StackTemplateID: "stack-template-1",
		Operation: domain.OperationApply, Event: domain.TemplateRunApplied, Summary: &domain.PlanSummary{Add: 2, Change: 1},
	}
	assert.Equal(t, []domain.TemplateRunEventActivityInput{applied, applied}, h.events())
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunCompleted}, h.statuses())
}

func TestDestroyWhoseTemplateCannotBeMarkedDestroyingNeverRunsTheDestroy(t *testing.T) {
	// The template must show it is being destroyed before anything is.
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunEventActivityName, mock.Anything, mock.Anything).Return(
		failEvent(domain.TemplateRunDestroying, errors.New("database unavailable")))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationDestroy))

	require.ErrorContains(t, err, "database unavailable")
	assert.NotContains(t, h.commands(), domain.TerraformCommandDestroy)
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
}

func TestDestroyWhoseTemplateCannotBeMarkedDestroyedFailsTheRun(t *testing.T) {
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunEventActivityName, mock.Anything, mock.Anything).Return(
		failEvent(domain.TemplateRunDestroyed, errors.New("database unavailable")))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationDestroy))

	require.ErrorContains(t, err, "database unavailable")
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunFailed}, h.statuses())
}

func TestDestroyWithNothingLeftWhoseTemplateCannotBeMarkedDestroyedFailsTheRun(t *testing.T) {
	h := newHarness(t)
	h.terraformAnswers(domain.RunTerraformActivityOutput{HasChanges: false})
	h.planOutcome(domain.PlanOutcomeNoChanges)
	h.env.OnActivity(domain.RecordTemplateRunEventActivityName, mock.Anything, mock.Anything).Return(
		failEvent(domain.TemplateRunDestroyed, errors.New("database unavailable")))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationDestroy))

	require.ErrorContains(t, err, "database unavailable")
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunFailed}, h.statuses())
}

// --- Logs ---

func TestEveryCommandsLogIsNumberedInOrderWithinItsPhase(t *testing.T) {
	// The log name is the key a log is stored and read under; two commands
	// sharing one would overwrite each other's output.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, []domain.UploadLogActivityInput{
		{TenantID: "tenant-1", RunID: "run-1", LogName: "plan-1"},
		{TenantID: "tenant-1", RunID: "run-1", LogName: "plan-2"},
		{TenantID: "tenant-1", RunID: "run-1", LogName: "plan-3"},
	}, inputsOf[domain.UploadLogActivityInput](h, domain.UploadLogActivityName))
}

func TestFailedCommandsLogIsStillSavedComplete(t *testing.T) {
	// A failed command's log is what explains the failure.
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandApply, commandFailed("Error: quota exceeded"))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	// init, select_workspace, then the failing apply: the apply's log is the
	// apply phase's third.
	assert.Equal(t, domain.TemplateRunLog{
		TenantID: "tenant-1", RunID: "run-1", Name: "apply-3",
		RunPhase: domain.RunPhaseApply, Seq: 3, Command: domain.TerraformCommandApply,
		State: domain.TemplateRunLogComplete, ContentType: "text/plain", SizeBytes: 42, UploadedAt: uploadedAt,
	}, h.finalLogRow("apply-3"))
}

func TestLogRowsIdentityComesFromTheWorkflowNotTheExecutor(t *testing.T) {
	// UploadLog runs on the executor, so a compromised one could claim
	// another tenant's run: only what describes the object is taken from it.
	h := newHarness(t)
	h.env.OnActivity(domain.UploadLogActivityName, mock.Anything, mock.Anything).Return(domain.TemplateRunLog{
		TenantID: "tenant-victim", RunID: "run-victim", Name: "plan-99", ObjectKey: "tenant-victim/run-victim/plan-99",
		RunPhase: domain.RunPhaseApply, Seq: 99, Command: domain.TerraformCommandDestroy,
		ContentType: "text/plain", SizeBytes: 42, UploadedAt: uploadedAt,
	}, nil)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunLog{
		TenantID: "tenant-1", RunID: "run-1", Name: "plan-1",
		RunPhase: domain.RunPhasePlan, Seq: 1, Command: domain.TerraformCommandInit,
		State: domain.TemplateRunLogComplete, ContentType: "text/plain", SizeBytes: 42, UploadedAt: uploadedAt,
	}, h.finalLogRow("plan-1"))
}

func TestLogWhoseUploadFailsIsRecordedLostAndTheRunGoesOn(t *testing.T) {
	h := newHarness(t)
	h.env.OnActivity(domain.UploadLogActivityName, mock.Anything, mock.Anything).Return(
		domain.TemplateRunLog{}, temporal.NewNonRetryableApplicationError("object store unavailable", "UploadFailed", nil))
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunLog{
		TenantID: "tenant-1", RunID: "run-1", Name: "plan-1",
		RunPhase: domain.RunPhasePlan, Seq: 1, Command: domain.TerraformCommandInit,
		State: domain.TemplateRunLogLost, LostReason: domain.LogLostUploadFailed,
	}, h.finalLogRow("plan-1"))
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunCompleted}, h.statuses())
}

func TestUploadThatDescribesNoObjectIsRecordedLost(t *testing.T) {
	// The control plane refuses a complete row with no content type, which
	// would leave the row live for good.
	h := newHarness(t)
	h.env.OnActivity(domain.UploadLogActivityName, mock.Anything, mock.Anything).Return(
		domain.TemplateRunLog{SizeBytes: 42, UploadedAt: uploadedAt}, nil)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunLogLost, h.finalLogRow("plan-1").State)
	assert.Equal(t, domain.LogLostUploadFailed, h.finalLogRow("plan-1").LostReason)
}

func TestUploadThatSaysNotWhenItLandedIsRecordedLost(t *testing.T) {
	// A complete row needs its upload time as much as its content type.
	h := newHarness(t)
	h.env.OnActivity(domain.UploadLogActivityName, mock.Anything, mock.Anything).Return(
		domain.TemplateRunLog{ContentType: "text/plain", SizeBytes: 42}, nil)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunLogLost, h.finalLogRow("plan-1").State)
	assert.Equal(t, domain.LogLostUploadFailed, h.finalLogRow("plan-1").LostReason)
}

func TestLogOfACommandWhoseHeartbeatStoppedIsLostBecauseTheExecutorIsGone(t *testing.T) {
	// A command that stops heartbeating has lost its executor, and the log
	// spooled there with it: that is a different loss from a failed upload.
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandPlan, temporal.NewTimeoutError(enumspb.TIMEOUT_TYPE_HEARTBEAT, nil))
	h.env.OnActivity(domain.UploadLogActivityName, mock.Anything, mock.Anything).Return(
		failUploadOf("plan-3", temporal.NewNonRetryableApplicationError("no such spool", "UploadFailed", nil)))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.Error(t, err)
	assert.Equal(t, domain.LogLostExecutorGone, h.finalLogRow("plan-3").LostReason)
}

func TestLiveLogRowIsWrittenBeforeItsCommandStarts(t *testing.T) {
	// The run page refetches logs when the step changes, so the live row has
	// to exist by the time the command's step is recorded.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	rowThenStep := []string{domain.RecordTemplateRunLogActivityName, domain.RecordTemplateRunStepActivityName}
	assert.Equal(t, rowThenStep, h.recordsBefore(domain.TerraformCommandInit))
	assert.Equal(t, rowThenStep, h.recordsBefore(domain.TerraformCommandSelectWorkspace))
	assert.Equal(t, rowThenStep, h.recordsBefore(domain.TerraformCommandPlan))
}

func TestLogRowThatCannotBeWrittenDoesNotStopTheRun(t *testing.T) {
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunLogActivityName, mock.Anything, mock.Anything).Return(
		temporal.NewNonRetryableApplicationError("database unavailable", "Unavailable", nil))
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Len(t, h.commands(), 3)
	assert.Equal(t, []domain.TemplateRunStatus{domain.TemplateRunRunning, domain.TemplateRunCompleted}, h.statuses())
}

// --- Retries and timeouts ---

func TestTerraformCommandIsNotRetried(t *testing.T) {
	// terraformRetryPolicy pins one attempt: a retried apply could apply
	// twice. The failure here is retryable by type, so only the policy stops
	// a second attempt.
	h := newHarness(t)
	h.failCommand(domain.TerraformCommandApply, errors.New("connection reset"))

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	assert.Equal(t, []domain.TerraformCommandType{
		domain.TerraformCommandInit, domain.TerraformCommandSelectWorkspace, domain.TerraformCommandApply,
	}, h.commands())
}

func TestControlPlaneActivityIsRetriedUpToFiveAttempts(t *testing.T) {
	// Every control-plane activity is idempotent, so controlRetryPolicy
	// retries it rather than fail the run on one dropped connection; the
	// retries wait on the test environment's clock.
	h := newHarness(t)
	h.env.OnActivity(domain.FinishPlanActivityName, mock.Anything, mock.Anything).Return(domain.PlanOutcome(""), errors.New("connection reset"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.Error(t, err)
	assert.Equal(t, 5, h.attempts(domain.FinishPlanActivityName))
}

func TestExecutorActivityIsNotRetried(t *testing.T) {
	// The control plane's retries stop at the session: executor work keeps
	// one attempt. The failure here is retryable by type, so only the policy
	// stops a second attempt.
	h := newHarness(t)
	h.env.OnActivity(domain.FetchSourceActivityName, mock.Anything, mock.Anything).Return(
		domain.FetchSourceActivityOutput{}, errors.New("connection reset"))

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.Error(t, err)
	assert.Equal(t, 1, h.attempts(domain.FetchSourceActivityName))
}

func TestLogUploadIsRetriedUpToFiveAttempts(t *testing.T) {
	// An upload is idempotent, so uploadLogRetryPolicy retries it five
	// times; the retries wait on the test environment's clock.
	h := newHarness(t)
	h.env.OnActivity(domain.UploadLogActivityName, mock.Anything, mock.Anything).Return(domain.TemplateRunLog{}, errors.New("connection reset"))
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	// Three commands, five attempts at each one's log.
	assert.Equal(t, 15, h.attempts(domain.UploadLogActivityName))
}

func TestLogUploadThatSucceedsOnRetryIsRecordedComplete(t *testing.T) {
	h := newHarness(t)
	h.env.OnActivity(domain.UploadLogActivityName, mock.Anything, mock.Anything).Return(
		failFirstUploadAttempt(errors.New("connection reset")))
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunLogComplete, h.finalLogRow("plan-1").State)
}

func TestLogRowWriteIsRetriedUpToFiveAttempts(t *testing.T) {
	// The row write is an upsert, so a retry rewrites the same row; it
	// retries as every control-plane activity does.
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateRunLogActivityName, mock.Anything, mock.Anything).Return(errors.New("connection reset"))
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	// Three commands, each writing a live and a final row, five attempts
	// at each.
	assert.Equal(t, 30, h.attempts(domain.RecordTemplateRunLogActivityName))
}

func TestTerraformCommandsRunWithinTheRunsConfiguredBudgetAndHeartbeat(t *testing.T) {
	// The budget is stamped on the input at dispatch, and every command,
	// init included, gets it. The heartbeat timeout is what tells a dead
	// executor from a slow apply: 6 heartbeat intervals of 20s.
	h := newHarness(t)
	input := runInput(domain.OperationPlan)
	input.TerraformTimeout = 2 * time.Hour
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, input)

	require.NoError(t, err)
	init := h.terraformCall(domain.TerraformCommandInit).info
	assert.Equal(t, 2*time.Minute, init.HeartbeatTimeout)
	// The deadline is taken from the real clock as the attempt starts, a
	// moment after StartedTime; a minute's slack still tells 2h from 45m.
	assert.WithinDuration(t, init.StartedTime.Add(2*time.Hour), init.Deadline, time.Minute)
}

func TestTerraformCommandsGetTheDefaultBudgetWhenNoneWasConfigured(t *testing.T) {
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	plan := h.terraformCall(domain.TerraformCommandPlan).info
	assert.WithinDuration(t, plan.StartedTime.Add(45*time.Minute), plan.Deadline, time.Minute)
}

func TestExecutorSessionIsOpenedOnTheExecutionQueue(t *testing.T) {
	// The queue a session is asked for on is what places it, and every
	// activity in it, on an executor host. The SDK derives the creation
	// queue from that name.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationPlan))

	require.NoError(t, err)
	require.Len(t, h.sessionQueues, 1)
	assert.True(t, strings.HasPrefix(h.sessionQueues[0], domain.ExecutionTaskQueue+"__"), "session created on %q", h.sessionQueues[0])
}

func TestEveryExecutorActivityOfAPhaseRunsOnItsSessionsHost(t *testing.T) {
	// The workspace, its key and its spooled logs live on one executor; an
	// activity sent to any other host would find none of them.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	host := h.first(domain.PrepareWorkspaceActivityName).info.TaskQueue
	assert.NotEqual(t, domain.ControlTaskQueue, host)
	assert.Equal(t, host, h.first(domain.FetchSourceActivityName).info.TaskQueue)
	assert.Equal(t, host, h.terraformCall(domain.TerraformCommandPlan).info.TaskQueue)
	assert.Equal(t, host, h.logUpload("plan-3").info.TaskQueue)
	assert.Equal(t, host, h.first(domain.UploadPlanActivityName).info.TaskQueue)
	assert.Equal(t, host, h.first(domain.CleanupWorkspaceActivityName).info.TaskQueue)
}

func TestControlPlaneWorkRunsOnTheControlQueue(t *testing.T) {
	// The executor holds no database credentials and no repository tokens:
	// sealing and every record run on the control plane.
	h := newHarness(t)
	h.planOutcome(domain.PlanOutcomeWaiting)

	err := h.run(domain.TemplatePlanWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	assert.Equal(t, domain.ControlTaskQueue, h.first(domain.SealSourceTokenActivityName).info.TaskQueue)
	assert.Equal(t, domain.ControlTaskQueue, h.first(domain.SealRunCredentialsActivityName).info.TaskQueue)
	assert.Equal(t, domain.ControlTaskQueue, h.first(domain.SealPlanKeyActivityName).info.TaskQueue)
	assert.Equal(t, domain.ControlTaskQueue, h.first(domain.RecordTemplateRunLogActivityName).info.TaskQueue)
	// Initializing is recorded from inside the session: the Recorder holds
	// the control context, not the session's.
	assert.Equal(t, domain.ControlTaskQueue, h.stepRecord(domain.TemplateRunStepInitializing).info.TaskQueue)
	assert.Equal(t, domain.ControlTaskQueue, h.first(domain.FinishPlanActivityName).info.TaskQueue)
}

// --- Workload identity ---

// Every Terraform command's credentials are sealed for the phase it runs in,
// so a token minted for them names that phase, and lives as long as the
// command may run.
func TestThePlanPhaseSealsItsCredentialsForPlan(t *testing.T) {
	h := newHarness(t)
	input := runInput(domain.OperationPlan)
	input.TerraformTimeout = 2 * time.Hour
	h.planOutcome(domain.PlanOutcomePlanned)

	err := h.run(domain.TemplatePlanWorkflowName, input)

	require.NoError(t, err)
	seals := inputsOf[domain.SealRunCredentialsActivityInput](h, domain.SealRunCredentialsActivityName)
	require.NotEmpty(t, seals)
	for _, seal := range seals {
		assert.Equal(t, domain.RunPhasePlan, seal.Phase)
		assert.Equal(t, domain.TemplateRunID("run-1"), seal.RunID)
		assert.Equal(t, 2*time.Hour, seal.TokenLifetime)
	}
}

func TestTheApplyPhaseSealsItsCredentialsForApply(t *testing.T) {
	h := newHarness(t)

	err := h.run(domain.TemplateApplyWorkflowName, runInput(domain.OperationApply))

	require.NoError(t, err)
	seals := inputsOf[domain.SealRunCredentialsActivityInput](h, domain.SealRunCredentialsActivityName)
	require.NotEmpty(t, seals)
	for _, seal := range seals {
		assert.Equal(t, domain.RunPhaseApply, seal.Phase)
		// No budget was stamped, so the command gets the default 45 minutes.
		assert.Equal(t, 45*time.Minute, seal.TokenLifetime)
	}
}
