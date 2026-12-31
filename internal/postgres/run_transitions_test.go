package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/queue"
)

// A run moves only from the statuses its next step allows. These writes are
// conditional updates, and the conditional is what makes the races between
// approve, discard, claim and end safe, so each is checked from a status it
// must refuse as well as from the one it accepts.

// runIn arranges st-web with one apply run in status, its plan execution
// ended, as a run past its plan stands.
func runIn(t *testing.T, status domain.TemplateRunStatus) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: status, revision: desiredRevision, config: desiredConfig, number: 1})
	f.execution(tenantA, webRun, domain.RunPhasePlan, domain.TemplateRunExecutionSucceeded)
	return f
}

func approve(f fixture) error {
	return f.store.ApproveTemplateRun(f.t.Context(), domain.TemplateRunApproval{
		RunID: webRun, TenantID: tenantA, ApprovedBy: "approver-1", ApprovedAt: time.Now(),
	})
}

// @openspec backend/runs/approving#a-plan-that-waits
func TestApprovingAWaitingRunApprovesItAndRecordsTheApprover(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)

	require.NoError(t, approve(f))

	assert.Equal(t, "approved", f.runStatus(webRun))
	assert.Equal(t, 1, f.count(`select count(*) from template_run_approvals where run_id = $1 and approved_by = 'approver-1'`, webRun))
}

// @openspec backend/runs/approving#a-plan-someone-got-to-first
func TestApprovingARunTwiceIsRefusedTheSecondTime(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)
	require.NoError(t, approve(f))

	err := approve(f)

	require.ErrorIs(t, err, app.ErrRunNotApprovable)
	assert.Equal(t, 1, f.count(`select count(*) from template_run_approvals`))
}

// @openspec backend/runs/approving#a-plan-someone-got-to-first
// @openspec backend/runs/approving#a-plan-someone-else-started
func TestApprovingARunThatIsNotWaitingIsRefusedAndRecordsNoApproval(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunCanceled)

	err := approve(f)

	require.ErrorIs(t, err, app.ErrRunNotApprovable)
	assert.Equal(t, "canceled", f.runStatus(webRun))
	assert.Equal(t, 0, f.count(`select count(*) from template_run_approvals`))
}

func claim(f fixture) (bool, error) {
	return f.store.BeginTemplateApply(f.t.Context(), tenantA, webRun, false, "workflow-apply")
}

// @openspec ui/run#who-approved-it
func TestClaimingAnApprovedRunStartsItsApplyAsTheApprover(t *testing.T) {
	t.Parallel()
	// The apply runs on the approver's say-so, so it is theirs.
	f := runIn(t, domain.TemplateRunWaitingApproval)
	require.NoError(t, approve(f))

	claimed, err := claim(f)
	require.NoError(t, err)

	assert.True(t, claimed)
	assert.Equal(t, "running", f.runStatus(webRun))
	assert.Equal(t, 1, f.count(`select count(*) from template_run_workflow_executions
		where run_id = $1 and phase = 'apply' and status = 'running' and actor = 'approver-1'`, webRun))
}

// @openspec backend/runs/approving#a-plan-that-was-approved
// @openspec ui/run#discarding-a-plan
func TestClaimingADiscardedRunLosesAndStartsNothing(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunCanceled)

	claimed, err := claim(f)
	require.NoError(t, err)

	assert.False(t, claimed)
	assert.Equal(t, "canceled", f.runStatus(webRun))
	assert.Equal(t, 0, f.count(`select count(*) from template_run_workflow_executions where phase = 'apply'`))
}

// @openspec backend/runs/approving#a-plan-with-changes
// @openspec ui/template-settings#a-destroy-with-something-to-remove
func TestClaimingARunWaitingForApprovalLoses(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)

	claimed, err := claim(f)
	require.NoError(t, err)

	assert.False(t, claimed)
	assert.Equal(t, "waiting_approval", f.runStatus(webRun))
}

func TestClaimingARunAgainAfterALostAcknowledgementReportsTheClaimOnce(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunApproved)
	_, err := claim(f)
	require.NoError(t, err)

	claimed, err := claim(f)
	require.NoError(t, err)

	assert.True(t, claimed)
	assert.Equal(t, 1, f.count(`select count(*) from template_run_workflow_executions where phase = 'apply'`))
}

// @openspec backend/runs/approving#a-plan-someone-else-started
// @openspec ui/run#who-discarded-it
func TestADiscardedRunReadsWhoDiscardedIt(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)
	discarded, err := discard(f, webRun) // as user-2
	require.NoError(t, err)
	require.True(t, discarded)

	got, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)

	require.NoError(t, err)
	assert.Equal(t, domain.UserID("user-2"), got.DiscardedBy)
}

func TestARunEndedByHandReadsAsDiscardedByNobody(t *testing.T) {
	t.Parallel()
	// Ending a run records its operator where a discard records its own, but
	// the run had no plan to discard: it failed.
	f := runIn(t, domain.TemplateRunRunning)
	ended, err := end(f)
	require.NoError(t, err)
	require.True(t, ended)

	got, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)

	require.NoError(t, err)
	assert.Empty(t, got.DiscardedBy)
}

func end(f fixture) (bool, error) {
	var ended bool
	err := f.store.InTx(f.t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		var err error
		ended, err = repo.EndTemplateRun(ctx, domain.TemplateRunEnd{
			RunID: webRun, TenantID: tenantA, EndedBy: "operator", Summary: "workflow lost", WorkflowID: "workflow-plan",
		})
		return err
	})
	return ended, err
}

// @openspec backend/runs/approving#ending-a-plan-that-waits
func TestEndingARunWaitingForApprovalLeavesItToBeDiscarded(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)

	ended, err := end(f)
	require.NoError(t, err)

	assert.False(t, ended)
	assert.Equal(t, "waiting_approval", f.runStatus(webRun))
}

// @openspec backend/runs/approving#a-run-nothing-will-finish
// @openspec backend/runs/approving#an-apply-that-was-ended
func TestEndingAQueuedRunNoWorkflowClaimedRecordsItsFailedPlan(t *testing.T) {
	t.Parallel()
	// No workflow ever claimed the run, so its error needs an execution to
	// live on: the plan's, the phase that should have carried it.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunQueued, revision: desiredRevision, config: desiredConfig, number: 1})

	ended, err := end(f)
	require.NoError(t, err)

	assert.True(t, ended)
	assert.Equal(t, "failed", f.runStatus(webRun))
	assert.Equal(t, 1, f.count(`select count(*) from template_run_workflow_executions
		where run_id = $1 and phase = 'plan' and status = 'failed' and error_summary = 'workflow lost'`, webRun))
}

// applyingWithLog arranges st-web's run applying, with its apply's first log
// in state; a complete one has its object.
func applyingWithLog(t *testing.T, state domain.TemplateRunLogState) fixture {
	t.Helper()
	f := runIn(t, domain.TemplateRunRunning)
	f.execution(tenantA, webRun, domain.RunPhaseApply, domain.TemplateRunExecutionRunning)
	log := domain.TemplateRunLog{TenantID: tenantA, RunID: webRun, RunPhase: domain.RunPhaseApply, Seq: 1, Command: "apply", State: state}
	if state == domain.TemplateRunLogComplete {
		log.ObjectKey, log.ContentType, log.SizeBytes, log.UploadedAt = "logs/run-web/apply-1", "text/plain", 42, createdEarlier
	}
	require.NoError(t, f.store.RecordTemplateRunLog(t.Context(), log))
	return f
}

func TestEndingARunMarksItsLiveLogsLostBecauseTheRunWasTerminated(t *testing.T) {
	t.Parallel()
	// The run's workflow is gone mid-command, so nothing will record the
	// log. Read as live on a failed run, it would claim the workflow ran
	// to the end and failed to record it (#407).
	f := applyingWithLog(t, domain.TemplateRunLogLive)

	_, err := end(f)
	require.NoError(t, err)

	assert.Equal(t, 1, f.count(`select count(*) from template_run_logs
		where name = 'apply-1' and state = 'lost' and lost_reason = 'run_terminated'`))
}

func TestEndingARunKeepsItsCompleteLogs(t *testing.T) {
	t.Parallel()
	f := applyingWithLog(t, domain.TemplateRunLogComplete)

	_, err := end(f)
	require.NoError(t, err)

	assert.Equal(t, 1, f.count(`select count(*) from template_run_logs
		where name = 'apply-1' and state = 'complete' and object_key = 'logs/run-web/apply-1'`))
}

func recordStatus(f fixture, status domain.TemplateRunStatus, phase domain.RunPhase) error {
	return f.store.RecordTemplateRunStatus(f.t.Context(), domain.TemplateRunStatusActivityInput{
		RunID: webRun, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationApply,
		Status: status, Phase: phase, WorkflowID: "workflow-" + string(phase),
	})
}

func TestCompletingAQueuedRunIsNotATransition(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunQueued)

	err := recordStatus(f, domain.TemplateRunCompleted, domain.RunPhasePlan)

	require.ErrorIs(t, err, postgres.ErrTemplateRunTransition)
	assert.Equal(t, "queued", f.runStatus(webRun))
}

func TestRecordingTheStatusARunIsAlreadyInChangesNothing(t *testing.T) {
	t.Parallel()
	// The write retried after its acknowledgement was lost.
	f := runIn(t, domain.TemplateRunCompleted)

	err := recordStatus(f, domain.TemplateRunCompleted, domain.RunPhaseApply)

	require.NoError(t, err)
	assert.Equal(t, "completed", f.runStatus(webRun))
}

func TestAPlanFailingLateAfterTheApplyClaimedTheRunChangesNothing(t *testing.T) {
	t.Parallel()
	// The plan workflow lost its FinishPlan acknowledgement and fails after
	// the apply took the run over: the run is the apply's to end.
	f := runIn(t, domain.TemplateRunRunning)
	f.execution(tenantA, webRun, domain.RunPhaseApply, domain.TemplateRunExecutionRunning)

	err := recordStatus(f, domain.TemplateRunFailed, domain.RunPhasePlan)

	require.NoError(t, err)
	assert.Equal(t, "running", f.runStatus(webRun))
}

// failApply records the claimed apply failing in command, which said
// commandError.
func failApply(f fixture, command domain.TerraformCommandType, commandError string) error {
	return f.store.RecordTemplateRunStatus(f.t.Context(), domain.TemplateRunStatusActivityInput{
		RunID: webRun, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationApply,
		Status: domain.TemplateRunFailed, Phase: domain.RunPhaseApply, WorkflowID: "workflow-apply",
		ErrorSummary: "template run activity failed", CommandError: commandError, FailedCommand: command,
	})
}

// claimedApply arranges st-web's approved apply run, claimed by its apply
// workflow.
func claimedApply(t *testing.T) fixture {
	t.Helper()
	f := runIn(t, domain.TemplateRunWaitingApproval)
	require.NoError(t, approve(f))
	_, err := claim(f)
	require.NoError(t, err)
	return f
}

func TestAFailedRunNamesTheCommandItFailedIn(t *testing.T) {
	t.Parallel()
	// The run's page titles the command's error with it, rather than with
	// whichever command logged last (#536).
	f := claimedApply(t)
	require.NoError(t, failApply(f, domain.TerraformCommandApply, "Error: quota exceeded"))

	run, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)

	require.NoError(t, err)
	assert.Equal(t, domain.TerraformCommandApply, run.FailedCommand)
}

// @openspec ui/runs#a-run-that-failed
// @openspec ui/run#how-much-it-changes
func TestARunWhoseApplyFailedKeepsItsPlansCounts(t *testing.T) {
	t.Parallel()
	// A failed run reads as apply failed if it has its plan's counts, and as
	// plan failed without them. finishPlan's plan adds 1.
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	_, err := finishPlan(f, domain.OperationApply, true)
	require.NoError(t, err)
	require.NoError(t, approve(f))
	_, err = claim(f)
	require.NoError(t, err)
	require.NoError(t, failApply(f, domain.TerraformCommandApply, "Error: quota exceeded"))

	run, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)

	require.NoError(t, err)
	assert.Equal(t, &domain.PlanSummary{Add: 1}, run.PlanSummary)
}

func TestAFailureRetriedAfterItsAcknowledgementWasLostChangesNothing(t *testing.T) {
	t.Parallel()
	// Control-plane writes retry, so the same failure can arrive twice.
	f := claimedApply(t)
	require.NoError(t, failApply(f, domain.TerraformCommandApply, "Error: quota exceeded"))
	first, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)
	require.NoError(t, err)

	require.NoError(t, failApply(f, domain.TerraformCommandApply, "Error: quota exceeded"))

	again, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)
	require.NoError(t, err)
	assert.Equal(t, first, again)
}

func TestAFailureWrittenAgainKeepsTheCommandAndErrorStoredFirst(t *testing.T) {
	t.Parallel()
	// A failed write arriving after the run failed, from a workflow failing
	// late, changes nothing, whatever command and error it carries (#540).
	f := claimedApply(t)
	require.NoError(t, failApply(f, domain.TerraformCommandApply, "Error: quota exceeded"))

	err := failApply(f, domain.TerraformCommandInit, "Error: something else")
	require.NoError(t, err)

	run, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)
	require.NoError(t, err)
	assert.Equal(t, [2]string{"apply", "Error: quota exceeded"}, [2]string{string(run.FailedCommand), run.CommandError})
}

func TestRecordingTheStatusOfAnUnknownRunIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	err := recordStatus(f, domain.TemplateRunRunning, domain.RunPhasePlan)

	assert.ErrorIs(t, err, postgres.ErrNotFound)
}

// queuedRun is a new run of st-web as the service starts one.
func queuedRun(id domain.TemplateRunID) domain.TemplateRun {
	return domain.TemplateRun{
		ID: id, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationApply,
		SourceRef: "main", WorkspaceName: "default", Status: domain.TemplateRunQueued, TriggerActor: "user-1",
	}
}

// @openspec ui/runs#someone-else-was-first
func TestStartingARunWhileAnotherIsInFlightIsRefused(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)

	_, err := f.store.CreateTemplateRun(t.Context(), queuedRun("run-second"))

	require.ErrorIs(t, err, app.ErrTemplateRunInFlight)
	assert.Equal(t, 1, f.count(`select count(*) from template_runs`))
}

func TestStartingARunAfterTheLastOneEndedTakesTheNextNumber(t *testing.T) {
	t.Parallel()
	// The arranged run is number 1 and over, so the next is number 2.
	f := runIn(t, domain.TemplateRunCompleted)

	number, err := f.store.CreateTemplateRun(t.Context(), queuedRun("run-second"))
	require.NoError(t, err)

	assert.Equal(t, 2, number)
}

// @openspec backend/runs/approving#another-template-on-the-stack
func TestARunInFlightOnOneStackTemplateDoesNotHoldUpAnother(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunRunning)
	f.stackTemplate(tenantA, dbTemplate)
	other := queuedRun("run-db")
	other.StackTemplateID = dbTemplate

	number, err := f.store.CreateTemplateRun(t.Context(), other)
	require.NoError(t, err)

	assert.Equal(t, 1, number)
}

func TestARunStoredWithoutACreationTimeIsGivenOne(t *testing.T) {
	t.Parallel()
	// queuedRun has no CreatedAt: the store stamps it rather than store none.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	_, err := f.store.CreateTemplateRun(t.Context(), queuedRun("run-new"))
	require.NoError(t, err)

	got, err := f.store.GetTemplateRun(t.Context(), tenantA, "run-new")

	require.NoError(t, err)
	assert.False(t, got.CreatedAt.IsZero())
}

// A run is stored only while its stack template's lifecycle lets it start,
// as domain.StackTemplateLifecycle.CanRun has it. The app checks that first,
// on a read made before the run is stored, so the store checks it again as
// it stores the run (#904).

// inLifecycle arranges st-web in lifecycle, with no run yet.
func inLifecycle(t *testing.T, lifecycle domain.StackTemplateLifecycle) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`update stack_templates set lifecycle = $2 where id = $1`, webTemplate, lifecycle)
	return f
}

func startOf(f fixture, operation domain.OperationType) (int, error) {
	run := queuedRun("run-new")
	run.Operation = operation
	return f.store.CreateTemplateRun(f.t.Context(), run)
}

func TestStartingAnyRunOnAnActiveStackTemplateStartsIt(t *testing.T) {
	t.Parallel()
	for _, operation := range []domain.OperationType{domain.OperationPlan, domain.OperationApply, domain.OperationDestroy} {
		t.Run(string(operation), func(t *testing.T) {
			t.Parallel()
			f := inLifecycle(t, domain.StackTemplateActive)

			number, err := startOf(f, operation)

			require.NoError(t, err)
			assert.Equal(t, 1, number)
		})
	}
}

func TestStartingADestroyOnAStackTemplateWhoseDestroyFailedStartsIt(t *testing.T) {
	t.Parallel()
	f := inLifecycle(t, domain.StackTemplateFailed)

	number, err := startOf(f, domain.OperationDestroy)

	require.NoError(t, err)
	assert.Equal(t, 1, number)
}

func TestStartingAnythingButADestroyOnAStackTemplateWhoseDestroyFailedIsRefused(t *testing.T) {
	t.Parallel()
	for _, operation := range []domain.OperationType{domain.OperationPlan, domain.OperationApply} {
		t.Run(string(operation), func(t *testing.T) {
			t.Parallel()
			f := inLifecycle(t, domain.StackTemplateFailed)

			_, err := startOf(f, operation)

			require.ErrorIs(t, err, app.ErrStackTemplateNotRunnable)
			assert.Equal(t, 0, f.count(`select count(*) from template_runs`))
		})
	}
}

func TestStartingARunOnAStackTemplateBeingTornDownOrGoneIsRefused(t *testing.T) {
	t.Parallel()
	// Started as a destroy, the one run a failed stack template still takes,
	// so only the lifecycle can refuse it.
	for _, lifecycle := range []domain.StackTemplateLifecycle{domain.StackTemplateDestroying, domain.StackTemplateDestroyed, domain.StackTemplateOrphaned} {
		t.Run(string(lifecycle), func(t *testing.T) {
			t.Parallel()
			f := inLifecycle(t, lifecycle)

			_, err := startOf(f, domain.OperationDestroy)

			require.ErrorIs(t, err, app.ErrStackTemplateNotRunnable)
			assert.Equal(t, 0, f.count(`select count(*) from template_runs`))
		})
	}
}

func TestStartingARunOnAnotherTenantsStackTemplateFindsNoStackTemplate(t *testing.T) {
	t.Parallel()
	f := inLifecycle(t, domain.StackTemplateActive)
	run := queuedRun("run-new")
	run.TenantID = tenantB

	_, err := f.store.CreateTemplateRun(t.Context(), run)

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 0, f.count(`select count(*) from template_runs`))
}

// A lifecycle write held open on st-web's row, moving it to destroyed, as a
// run starts. The start waits on the row, reads destroyed once the write
// commits, and is refused, its run rolled back; reading without waiting, it
// would read active and start a run on a stack template that is gone. No
// writer does this today: a destroy moves the lifecycle while its own run is
// in flight, which keeps any start out already. This keeps the gate from
// leaning on that.
func TestARunStartedAsItsStackTemplateIsDestroyedIsRefusedOnceTheDestroyCommits(t *testing.T) {
	t.Parallel()
	f := inLifecycle(t, domain.StackTemplateActive)
	destroy := f.begin()
	f.execIn(destroy, `update stack_templates set lifecycle = $2, template_id = null where id = $1`, webTemplate, domain.StackTemplateDestroyed)
	started := f.racingStart(queuedRun("run-new"))

	require.NoError(t, destroy.Commit(t.Context()))
	_, err := started()

	require.ErrorIs(t, err, app.ErrStackTemplateNotRunnable)
	assert.Equal(t, 0, f.count(`select count(*) from template_runs`))
}

// A credential being added to st-web holds its row as a foreign key does,
// key share. The start locks the row as an update does, which doesn't wait
// on that; the lock a delete takes would, holding up a start behind every
// write that references its stack template. The deadline only bounds a
// failure: a start that doesn't wait returns at once.
func TestARunStartsWithoutWaitingOnACredentialBeingAddedToItsStackTemplate(t *testing.T) {
	t.Parallel()
	f := inLifecycle(t, domain.StackTemplateActive)
	credential := f.begin()
	f.execIn(credential, `insert into scoped_credentials (id, tenant_id, stack_template_id, name, ciphertext, created_at)
		values ('cred-1', $1, $2, 'TOKEN', 'sealed', now())`, tenantA, webTemplate)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	number, err := f.store.CreateTemplateRun(ctx, queuedRun("run-new"))

	require.NoError(t, err)
	assert.Equal(t, 1, number)
}

// The run before ends as a run starts. Its end writes its own row, which the
// start's insert waits on to learn whether that run is still in flight, and
// then st-web's, as its plan stops being pending. Were the start to hold
// st-web's row while its insert waited, each would wait on the other, and
// Postgres would fail one of them as deadlocked.
func TestARunStartedAsTheRunBeforeItEndsStartsOnceThatEndCommits(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunRunning)
	f.pendingPlan(webTemplate, webRun)
	end := f.begin()
	f.execIn(end, `update template_runs set status = $2, completed_at = now() where id = $1`, webRun, domain.TemplateRunCompleted)
	started := f.racingStart(queuedRun("run-second"))

	f.execIn(end, `update stack_templates set pending_plan_run_id = null, pending_plan_at = null where id = $1`, webTemplate)
	require.NoError(t, end.Commit(t.Context()))
	number, err := started()

	// The run that ended is number 1.
	require.NoError(t, err)
	assert.Equal(t, 2, number)
}

// history arranges st-web with three finished runs created an hour apart in
// the order run-b, run-a, run-c, and numbered that way, so newest first by
// creation is neither their id order nor its reverse.
func history(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	for i, id := range []domain.TemplateRunID{"run-b", "run-a", "run-c"} {
		f.run(run{tenant: tenantA, id: id, stackTemplate: webTemplate, operation: domain.OperationApply,
			status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: i + 1})
		created := start.Add(time.Duration(i) * time.Hour)
		f.exec(`update template_runs set created_at = $2, completed_at = $2 where id = $1`, id, created)
	}
	return f
}

func runIDs(runs []domain.TemplateRun) []domain.TemplateRunID {
	ids := make([]domain.TemplateRunID, 0, len(runs))
	for _, run := range runs {
		ids = append(ids, run.ID)
	}
	return ids
}

func TestAStackTemplatesRunsListNewestFirst(t *testing.T) {
	t.Parallel()
	f := history(t)

	runs, err := f.store.ListTemplateRuns(t.Context(), tenantA, webTemplate)

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunID{"run-c", "run-a", "run-b"}, runIDs(runs))
}

func TestTheRunsInAStatusListNewestFirst(t *testing.T) {
	t.Parallel()
	f := history(t)

	runs, err := f.store.ListTemplateRunsByStatus(t.Context(), tenantA, domain.TemplateRunCompleted)

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunID{"run-c", "run-a", "run-b"}, runIDs(runs))
}

func TestAStackTemplatesLatestRunIsItsNewest(t *testing.T) {
	t.Parallel()
	f := history(t)

	runs, err := f.store.ListLatestTemplateRuns(t.Context(), tenantA)

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunID{"run-c"}, runIDs(runs))
}

func TestEveryStackTemplateThatHasRunHasItsNewestRunListed(t *testing.T) {
	t.Parallel()
	// st-web has three runs and st-db one; st-new, installed but never run,
	// has none to list.
	f := history(t)
	f.stackTemplate(tenantA, dbTemplate)
	f.run(run{tenant: tenantA, id: dbRun, stackTemplate: dbTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 1})
	f.stackTemplate(tenantA, "st-new")

	runs, err := f.store.ListLatestTemplateRuns(t.Context(), tenantA)

	require.NoError(t, err)
	assert.ElementsMatch(t, []domain.TemplateRunID{"run-c", dbRun}, runIDs(runs))
}

// st-web has three runs, and its stack a template that was destroyed too. st-api
// is in another stack, with a run of its own.
func TestAPageOfStacksReadsOnlyWhatIsOnItsStacks(t *testing.T) {
	t.Parallel()
	f := history(t)
	f.stackTemplate(tenantA, "st-gone")
	f.exec(`update stack_templates set lifecycle = 'destroyed' where id = 'st-gone'`)
	f.installInAnotherStack("st-api")
	f.run(run{tenant: tenantA, id: "run-api", stackTemplate: "st-api", operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 1})

	installs, err := f.store.ListStackTemplatesOn(t.Context(), tenantA, []domain.StackID{"stack-1"})
	require.NoError(t, err)
	runs, err := f.store.ListLatestTemplateRunsOn(t.Context(), tenantA, []domain.StackID{"stack-1"})
	require.NoError(t, err)

	assert.Equal(t, []domain.StackTemplateID{webTemplate}, keys(installs, func(install domain.StackTemplate) domain.StackTemplateID { return install.ID }))
	assert.Equal(t, []domain.TemplateRunID{"run-c"}, runIDs(runs))
}

// @openspec ui/run#an-old-run
// @openspec ui/run#a-number-no-run-has
func TestARunsNumberIsLookedUpAmongItsOwnTemplatesRuns(t *testing.T) {
	t.Parallel()
	// st-db ran once and st-web three times: number 1 is a run of each, and
	// number 3 is st-web's alone.
	f := history(t)
	f.stackTemplate(tenantA, dbTemplate)
	f.run(run{tenant: tenantA, id: dbRun, stackTemplate: dbTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 1})

	first, err := f.store.GetTemplateRunByNumber(t.Context(), tenantA, dbTemplate, 1)
	require.NoError(t, err)
	_, err = f.store.GetTemplateRunByNumber(t.Context(), tenantA, dbTemplate, 3)

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, dbRun, first.ID)
}
