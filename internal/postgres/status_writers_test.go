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

// The stack template's pending-plan and last-applied snapshots are what
// PlanState and LiveState derive the status from, and PlanMatches is the gate
// on apply. A wrong write here poisons every later read, so each writer is
// checked twice: the columns it stored, and the status a reader then sees.
//
// Every scenario runs on stack template "st-web", next to a bystander
// "st-db" in the same tenant that no write should touch.

const (
	webTemplate domain.StackTemplateID = "st-web"
	dbTemplate  domain.StackTemplateID = "st-db"
	webRun      domain.TemplateRunID   = "run-web"
	dbRun       domain.TemplateRunID   = "run-db"
)

// planning arranges st-web and st-db, and a run of operation on st-web whose
// plan is running, made with the given revision and config.
func planning(t *testing.T, operation domain.OperationType, revision domain.TemplateRevisionID, config string) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.stackTemplate(tenantA, dbTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: operation,
		status: domain.TemplateRunRunning, revision: revision, config: config, number: 1})
	f.execution(tenantA, webRun, domain.RunPhasePlan, domain.TemplateRunExecutionRunning)
	return f
}

func finishPlan(f fixture, operation domain.OperationType, hasChanges bool) (domain.PlanOutcome, error) {
	return f.store.FinishTemplatePlan(f.t.Context(), domain.FinishPlanActivityInput{
		TenantID:        tenantA,
		RunID:           webRun,
		StackTemplateID: webTemplate,
		Operation:       operation,
		HasChanges:      hasChanges,
		Summary:         domain.PlanSummary{Add: 1},
	}, nil)
}

func TestFinishPlanWithChangesRecordsTheRunsOwnSnapshotAsThePendingPlan(t *testing.T) {
	t.Parallel()
	// The run snapshotted rev-1/{"size":"s"} while st-web now wants
	// rev-2/{"size":"m"}: the pending plan must be what the plan ran with.
	f := planning(t, domain.OperationApply, olderRevision, olderConfig)

	_, err := finishPlan(f, domain.OperationApply, true)
	require.NoError(t, err)

	got := f.snapshots(webTemplate)
	assert.Equal(t, string(webRun), got.pendingRunID)
	assert.Equal(t, string(olderRevision), got.pendingRevision)
	assert.JSONEq(t, olderConfig, got.pendingConfig)
	assert.True(t, got.pendingAtSet)
}

func TestFinishPlanWithChangesMadeForDesiredReadsAsAMatchingPlan(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)

	_, err := finishPlan(f, domain.OperationApply, true)
	require.NoError(t, err)

	assert.Equal(t, domain.PlanMatches, f.seen(tenantA, webTemplate).PlanState())
}

// @openspec backend/runs/approving#a-plan-that-no-longer-matches
func TestFinishPlanWithChangesReadsAsStaleWhenDesiredMovedSinceTheRunStarted(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, olderRevision, olderConfig)

	_, err := finishPlan(f, domain.OperationApply, true)
	require.NoError(t, err)

	assert.Equal(t, domain.PlanStale, f.seen(tenantA, webTemplate).PlanState())
}

// @openspec backend/runs/approving#a-plan-with-changes
// @openspec ui/runs#apply
func TestFinishPlanWithChangesMakesTheRunWaitForApproval(t *testing.T) {
	t.Parallel()
	for _, operation := range []domain.OperationType{domain.OperationApply, domain.OperationDestroy} {
		t.Run(string(operation), func(t *testing.T) {
			t.Parallel()
			f := planning(t, operation, desiredRevision, desiredConfig)

			outcome, err := finishPlan(f, operation, true)
			require.NoError(t, err)

			assert.Equal(t, domain.PlanOutcomeWaiting, outcome)
			assert.Equal(t, "waiting_approval", f.runStatus(webRun))
		})
	}
}

func TestFinishPlanWithChangesLeavesAnotherStackTemplateAlone(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)

	_, err := finishPlan(f, domain.OperationApply, true)
	require.NoError(t, err)

	assert.Equal(t, snapshots{}, f.snapshots(dbTemplate))
}

// @openspec backend/runs/approving#a-plan-with-no-changes
// @openspec backend/stacks/deleting#a-template-that-was-applied
// @openspec ui/runs#an-apply-with-nothing-to-change
// @openspec ui/stack-page#a-run-that-found-nothing-to-change
func TestFinishPlanWithoutChangesRecordsTheRunsOwnSnapshotAsLastApplied(t *testing.T) {
	t.Parallel()
	// Nothing to change means the run's snapshot is what is live already.
	f := planning(t, domain.OperationApply, olderRevision, olderConfig)

	outcome, err := finishPlan(f, domain.OperationApply, false)
	require.NoError(t, err)

	got := f.snapshots(webTemplate)
	assert.Equal(t, domain.PlanOutcomeNoChanges, outcome)
	assert.Equal(t, snapshots{
		appliedRunID:    string(webRun),
		appliedRevision: string(olderRevision),
		appliedConfig:   `{"size": "s"}`, // jsonb's own text form of olderConfig
		appliedAtSet:    true,
	}, got)
}

// @openspec ui/stack-page#a-run-that-found-nothing-to-change
// @openspec ui/installed-template#a-run-that-found-nothing-to-change
func TestFinishPlanWithoutChangesOnAPlanRunReadsAsAppliedThen(t *testing.T) {
	t.Parallel()
	// st-web was applied at rev-1 in 2020 and is set to rev-2 now. A plan run
	// that finds nothing to change says rev-2 is live already.
	earlier := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	f := planning(t, domain.OperationPlan, desiredRevision, desiredConfig)
	f.run(run{tenant: tenantA, id: "run-web-earlier", stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: olderRevision, config: olderConfig, number: 0})
	f.exec(`update stack_templates set last_applied_run_id = 'run-web-earlier', last_applied_at = $2 where id = $1`, webTemplate, earlier)

	_, err := finishPlan(f, domain.OperationPlan, false)
	require.NoError(t, err)

	assert.Equal(t, domain.LiveMatches, f.seen(tenantA, webTemplate).LiveState())
	assert.True(t, f.stamp("last_applied_at", webTemplate).After(earlier), "the earlier apply's stamp was kept")
}

// @openspec ui/installed-template#a-run-that-found-nothing-to-change
func TestFinishPlanWithoutChangesMadeForDesiredReadsAsLive(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)

	_, err := finishPlan(f, domain.OperationApply, false)
	require.NoError(t, err)

	assert.Equal(t, domain.LiveMatches, f.seen(tenantA, webTemplate).LiveState())
}

// @openspec backend/runs/approving#a-plan-with-no-changes
func TestFinishPlanWithoutChangesOnADestroyLeavesLastAppliedAlone(t *testing.T) {
	t.Parallel()
	// A destroy with nothing left to destroy puts nothing live.
	f := planning(t, domain.OperationDestroy, desiredRevision, desiredConfig)

	outcome, err := finishPlan(f, domain.OperationDestroy, false)
	require.NoError(t, err)

	assert.Equal(t, domain.PlanOutcomeNoChanges, outcome)
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}

// @openspec ui/runs#plan
func TestFinishPlanWithChangesOnAPlanRunRecordsNoPendingPlan(t *testing.T) {
	t.Parallel()
	// A plan run saved no plan, so there is nothing anyone could approve.
	f := planning(t, domain.OperationPlan, desiredRevision, desiredConfig)

	outcome, err := finishPlan(f, domain.OperationPlan, true)
	require.NoError(t, err)

	assert.Equal(t, domain.PlanOutcomePlanned, outcome)
	assert.Equal(t, domain.PlanNone, f.seen(tenantA, webTemplate).PlanState())
}

func TestFinishPlanNamingAnotherStackTemplateIsNotFoundAndWritesNothing(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)

	_, err := f.store.FinishTemplatePlan(t.Context(), domain.FinishPlanActivityInput{
		TenantID: tenantA, RunID: webRun, StackTemplateID: dbTemplate,
		Operation: domain.OperationApply, HasChanges: true,
	}, nil)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, snapshots{}, f.snapshots(dbTemplate))
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}

func TestFinishPlanForAnOperationTheRunIsNotIsNotFoundAndWritesNothing(t *testing.T) {
	t.Parallel()
	// A plan run saved no plan; recorded as an apply's, it would become a
	// pending plan the apply gate reads as PlanMatches with nothing behind it.
	f := planning(t, domain.OperationPlan, desiredRevision, desiredConfig)

	_, err := finishPlan(f, domain.OperationApply, true)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, "running", f.runStatus(webRun))
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}

func TestFinishPlanRetriedWhileTheRunWaitsSucceeds(t *testing.T) {
	t.Parallel()
	// The first attempt committed and its acknowledgement was lost: the run
	// already waits and its plan execution already ended.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunWaitingApproval, revision: desiredRevision, config: desiredConfig, number: 1})
	f.execution(tenantA, webRun, domain.RunPhasePlan, domain.TemplateRunExecutionSucceeded)

	outcome, err := finishPlan(f, domain.OperationApply, true)
	require.NoError(t, err)

	assert.Equal(t, domain.PlanOutcomeWaiting, outcome)
	assert.Equal(t, domain.PlanMatches, f.seen(tenantA, webTemplate).PlanState())
}

func TestFinishPlanRetriedAfterApprovalFailsAndRollsBackItsWrites(t *testing.T) {
	t.Parallel()
	// The run is past waiting: re-recording its plan would move it back to
	// waiting_approval and re-point the pending plan, so all of it must roll
	// back. The pending plan is arranged empty to show the rewrite didn't land.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunApproved, revision: desiredRevision, config: desiredConfig, number: 1})
	f.execution(tenantA, webRun, domain.RunPhasePlan, domain.TemplateRunExecutionSucceeded)

	_, err := finishPlan(f, domain.OperationApply, true)

	require.Error(t, err)
	assert.Equal(t, "approved", f.runStatus(webRun))
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}

// A write retried after its first attempt committed and the acknowledgement
// was lost must leave the stack template as the first attempt did, down to
// when it says the run got there. Each retry test moves that stamp to
// firstRecorded between the attempts, so a retry that rewrote it would show.
var firstRecorded = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

func TestFinishPlanWithChangesRetriedKeepsWhenThePlanWasRecorded(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	_, err := finishPlan(f, domain.OperationApply, true)
	require.NoError(t, err)
	f.exec(`update stack_templates set pending_plan_at = $2 where id = $1`, webTemplate, firstRecorded)

	_, err = finishPlan(f, domain.OperationApply, true)

	require.NoError(t, err)
	assert.Equal(t, firstRecorded, f.stamp("pending_plan_at", webTemplate))
	assert.Equal(t, string(webRun), f.snapshots(webTemplate).pendingRunID)
}

func TestFinishPlanWithoutChangesRetriedKeepsWhenTheRunWentLive(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	_, err := finishPlan(f, domain.OperationApply, false)
	require.NoError(t, err)
	f.exec(`update stack_templates set last_applied_at = $2 where id = $1`, webTemplate, firstRecorded)

	_, err = finishPlan(f, domain.OperationApply, false)

	require.NoError(t, err)
	assert.Equal(t, firstRecorded, f.stamp("last_applied_at", webTemplate))
	assert.Equal(t, string(webRun), f.snapshots(webTemplate).appliedRunID)
}

// applying arranges st-web and st-db, and an apply run on st-web whose apply
// is running, made with the given revision and config.
func applying(t *testing.T, revision domain.TemplateRevisionID, config string) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.stackTemplate(tenantA, dbTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunRunning, revision: revision, config: config, number: 1})
	f.execution(tenantA, webRun, domain.RunPhasePlan, domain.TemplateRunExecutionSucceeded)
	f.execution(tenantA, webRun, domain.RunPhaseApply, domain.TemplateRunExecutionRunning)
	return f
}

func appliedEvent(f fixture, tenant domain.TenantID, operation domain.OperationType) error {
	return f.store.RecordTemplateRunEvent(f.t.Context(), domain.TemplateRunEventActivityInput{
		RunID: webRun, TenantID: tenant, StackTemplateID: webTemplate,
		Operation: operation, Event: domain.TemplateRunApplied,
	})
}

func TestAppliedEventRecordsTheRunsOwnSnapshotAsLastApplied(t *testing.T) {
	t.Parallel()
	f := applying(t, olderRevision, olderConfig)

	require.NoError(t, appliedEvent(f, tenantA, domain.OperationApply))

	got := f.snapshots(webTemplate)
	assert.Equal(t, string(webRun), got.appliedRunID)
	assert.Equal(t, string(olderRevision), got.appliedRevision)
	assert.JSONEq(t, olderConfig, got.appliedConfig)
	assert.True(t, got.appliedAtSet)
}

func TestAppliedEventOfTheDesiredSnapshotReadsAsLive(t *testing.T) {
	t.Parallel()
	f := applying(t, desiredRevision, desiredConfig)

	require.NoError(t, appliedEvent(f, tenantA, domain.OperationApply))

	assert.Equal(t, domain.LiveMatches, f.seen(tenantA, webTemplate).LiveState())
}

func TestAppliedEventOfAnOlderSnapshotReadsAsDiffering(t *testing.T) {
	t.Parallel()
	f := applying(t, olderRevision, olderConfig)

	require.NoError(t, appliedEvent(f, tenantA, domain.OperationApply))

	assert.Equal(t, domain.LiveDiffers, f.seen(tenantA, webTemplate).LiveState())
}

func TestAppliedEventLeavesAnotherStackTemplateAlone(t *testing.T) {
	t.Parallel()
	f := applying(t, desiredRevision, desiredConfig)

	require.NoError(t, appliedEvent(f, tenantA, domain.OperationApply))

	assert.Equal(t, snapshots{}, f.snapshots(dbTemplate))
}

func TestAppliedEventForARunThatIsNoLongerRunningIsNotFoundAndWritesNothing(t *testing.T) {
	t.Parallel()
	// A run that already moved on must not become live.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 1})

	err := appliedEvent(f, tenantA, domain.OperationApply)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}

func TestAppliedEventOfADestroyRunIsRefusedAndWritesNothing(t *testing.T) {
	t.Parallel()
	// Applied belongs to apply runs only; a destroy's snapshot is never live.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationDestroy,
		status: domain.TemplateRunRunning, revision: desiredRevision, config: desiredConfig, number: 1})
	f.execution(tenantA, webRun, domain.RunPhaseApply, domain.TemplateRunExecutionRunning)

	err := appliedEvent(f, tenantA, domain.OperationDestroy)

	require.Error(t, err)
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}

func TestAppliedEventRetriedKeepsWhenTheRunWentLive(t *testing.T) {
	t.Parallel()
	f := applying(t, desiredRevision, desiredConfig)
	require.NoError(t, appliedEvent(f, tenantA, domain.OperationApply))
	f.exec(`update stack_templates set last_applied_at = $2 where id = $1`, webTemplate, firstRecorded)

	err := appliedEvent(f, tenantA, domain.OperationApply)

	require.NoError(t, err)
	assert.Equal(t, firstRecorded, f.stamp("last_applied_at", webTemplate))
	assert.Equal(t, string(webRun), f.snapshots(webTemplate).appliedRunID)
}

// @openspec ui/stack-page#a-template-that-was-applied
// @openspec ui/stack-page#a-run-that-found-nothing-to-change
func TestAppliedEventOverAnEarlierApplyStampsWhenThisRunWentLive(t *testing.T) {
	t.Parallel()
	// Keeping the stamp is for the same run recorded again only: a run
	// applied over an earlier one went live now, not when the earlier did.
	earlier := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	f := applying(t, desiredRevision, desiredConfig)
	f.run(run{tenant: tenantA, id: "run-web-earlier", stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: olderRevision, config: olderConfig, number: 0})
	f.exec(`update stack_templates set last_applied_run_id = 'run-web-earlier', last_applied_at = $2 where id = $1`, webTemplate, earlier)

	err := appliedEvent(f, tenantA, domain.OperationApply)

	require.NoError(t, err)
	assert.True(t, f.stamp("last_applied_at", webTemplate).After(earlier), "the earlier apply's stamp was kept")
}

// awaitingApply arranges st-web whose pending plan is its apply run, which an
// approval and the apply's claim moved to running; st-db holds a pending plan
// of its own, from run-db waiting for approval.
func awaitingApply(t *testing.T) fixture {
	t.Helper()
	f := applying(t, desiredRevision, desiredConfig)
	f.pendingPlan(webTemplate, webRun)
	f.run(run{tenant: tenantA, id: dbRun, stackTemplate: dbTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunWaitingApproval, revision: desiredRevision, config: desiredConfig, number: 1})
	f.pendingPlan(dbTemplate, dbRun)
	return f
}

func completeApply(f fixture) error {
	return f.store.RecordTemplateRunStatus(f.t.Context(), domain.TemplateRunStatusActivityInput{
		RunID: webRun, TenantID: tenantA, StackTemplateID: webTemplate,
		Operation: domain.OperationApply, Status: domain.TemplateRunCompleted,
		Phase: domain.RunPhaseApply, WorkflowID: "workflow-apply",
	})
}

func TestARunCompletingClearsThePendingPlanItWas(t *testing.T) {
	t.Parallel()
	f := awaitingApply(t)

	require.NoError(t, completeApply(f))

	got := f.snapshots(webTemplate)
	assert.Empty(t, got.pendingRunID)
	assert.Empty(t, got.pendingRevision)
	assert.Empty(t, got.pendingConfig)
	assert.False(t, got.pendingAtSet)
	assert.Equal(t, domain.PlanNone, f.seen(tenantA, webTemplate).PlanState())
}

func TestARunCompletingLeavesAnotherStackTemplatesPendingPlanAlone(t *testing.T) {
	t.Parallel()
	f := awaitingApply(t)

	require.NoError(t, completeApply(f))

	assert.Equal(t, string(dbRun), f.snapshots(dbTemplate).pendingRunID)
	assert.Equal(t, domain.PlanMatches, f.seen(tenantA, dbTemplate).PlanState())
}

func TestARunCompletingDropsItsPlanKey(t *testing.T) {
	t.Parallel()
	// Without its key the saved plan file can never be opened again.
	f := awaitingApply(t)
	f.exec(`update template_runs set plan_artifact_dek = 'sealed-key' where id = $1`, webRun)

	require.NoError(t, completeApply(f))

	assert.Equal(t, 0, f.count(`select count(*) from template_runs where id = $1 and plan_artifact_dek is not null`, webRun))
}

func discard(f fixture, runID domain.TemplateRunID) (bool, error) {
	var discarded bool
	err := f.store.InTx(f.t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		var err error
		discarded, err = repo.DiscardTemplateRun(ctx, domain.TemplateRunDiscard{
			RunID: runID, TenantID: tenantA, RequestedBy: "user-2", Reason: "not now",
		})
		return err
	})
	return discarded, err
}

// @openspec backend/runs/approving#a-plan-someone-else-started
// @openspec ui/run#discarding-a-plan
func TestDiscardingAPlanWaitingForApprovalCancelsTheRunAndClearsThePendingPlan(t *testing.T) {
	t.Parallel()
	f := awaitingApply(t)

	discarded, err := discard(f, dbRun)
	require.NoError(t, err)

	assert.True(t, discarded)
	assert.Equal(t, "canceled", f.runStatus(dbRun))
	assert.Equal(t, domain.PlanNone, f.seen(tenantA, dbTemplate).PlanState())
}

// @openspec backend/runs/approving#a-plan-that-was-approved
func TestDiscardingAnApprovedPlanItsApplyHasNotClaimedCancelsTheRunAndClearsThePendingPlan(t *testing.T) {
	t.Parallel()
	// The discard got there before the apply's claim.
	f := runIn(t, domain.TemplateRunApproved)
	f.pendingPlan(webTemplate, webRun)

	discarded, err := discard(f, webRun)
	require.NoError(t, err)

	assert.True(t, discarded)
	assert.Equal(t, "canceled", f.runStatus(webRun))
	assert.Equal(t, domain.PlanNone, f.seen(tenantA, webTemplate).PlanState())
}

// @openspec backend/runs/approving#an-apply-that-has-started
func TestDiscardingARunWhoseApplyIsRunningChangesNothing(t *testing.T) {
	t.Parallel()
	// The apply claimed the run first; the discard lost the race.
	f := awaitingApply(t)

	discarded, err := discard(f, webRun)
	require.NoError(t, err)

	assert.False(t, discarded)
	assert.Equal(t, "running", f.runStatus(webRun))
	assert.Equal(t, string(webRun), f.snapshots(webTemplate).pendingRunID)
}

// @openspec backend/runs/approving#a-run-nothing-will-finish
// @openspec ui/run#ending-a-run-that-has-died
func TestEndingARunningRunFailsItAndClearsThePendingPlan(t *testing.T) {
	t.Parallel()
	f := awaitingApply(t)

	var ended bool
	err := f.store.InTx(t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		var err error
		ended, err = repo.EndTemplateRun(ctx, domain.TemplateRunEnd{
			RunID: webRun, TenantID: tenantA, EndedBy: "user-2", Summary: "workflow lost", WorkflowID: "workflow-apply",
		})
		return err
	})
	require.NoError(t, err)

	assert.True(t, ended)
	assert.Equal(t, "failed", f.runStatus(webRun))
	assert.Equal(t, domain.PlanNone, f.seen(tenantA, webTemplate).PlanState())
}

// destroying arranges st-web in lifecycle with a destroy run whose apply is
// running: a destroy that has begun destroying when lifecycle is destroying.
func destroying(t *testing.T, lifecycle domain.StackTemplateLifecycle) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`update stack_templates set lifecycle = $2 where id = $1`, webTemplate, lifecycle)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationDestroy,
		status: domain.TemplateRunRunning, revision: desiredRevision, config: desiredConfig, number: 1})
	f.execution(tenantA, webRun, domain.RunPhasePlan, domain.TemplateRunExecutionSucceeded)
	f.execution(tenantA, webRun, domain.RunPhaseApply, domain.TemplateRunExecutionRunning)
	return f
}

func lifecycle(f fixture) string {
	f.t.Helper()
	var got string
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `select lifecycle from stack_templates where id = $1`, webTemplate).Scan(&got))
	return got
}

func failDestroy(f fixture) error {
	return f.store.RecordTemplateRunStatus(f.t.Context(), domain.TemplateRunStatusActivityInput{
		RunID: webRun, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationDestroy,
		Status: domain.TemplateRunFailed, Phase: domain.RunPhaseApply, WorkflowID: "workflow-apply", ErrorSummary: "provider error",
	})
}

// @openspec ui/needs-attention#a-destroy-stopped-partway
func TestADestroyFailingAfterItBeganDestroyingLeavesItsStackTemplateFailed(t *testing.T) {
	t.Parallel()
	// Some resources may be gone and some not: neither active nor destroyed.
	f := destroying(t, domain.StackTemplateDestroying)

	require.NoError(t, failDestroy(f))

	assert.Equal(t, "failed", lifecycle(f))
}

func TestADestroyFailingBeforeItBeganDestroyingLeavesItsStackTemplateActive(t *testing.T) {
	t.Parallel()
	// Nothing was destroyed yet, so the install is as it was.
	f := destroying(t, domain.StackTemplateActive)

	require.NoError(t, failDestroy(f))

	assert.Equal(t, "active", lifecycle(f))
}

func TestEndingADestroyThatBeganDestroyingLeavesItsStackTemplateFailed(t *testing.T) {
	t.Parallel()
	f := destroying(t, domain.StackTemplateDestroying)

	var ended bool
	err := f.store.InTx(t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		var err error
		ended, err = repo.EndTemplateRun(ctx, domain.TemplateRunEnd{
			RunID: webRun, TenantID: tenantA, EndedBy: "operator", Summary: "workflow lost", WorkflowID: "workflow-apply",
		})
		return err
	})
	require.NoError(t, err)

	assert.True(t, ended)
	assert.Equal(t, "failed", lifecycle(f))
}

// An install points at the run of its pending plan and of its last apply;
// what each ran with is the run's own, so the two can never disagree (#825).

func TestAPendingPlanReadsTheRevisionAndConfigItsRunRanWith(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, olderRevision, olderConfig)
	f.exec(`update stack_templates set pending_plan_run_id = $2, pending_plan_at = now() where id = $1`, webTemplate, webRun)

	got := f.seen(tenantA, webTemplate)

	assert.Equal(t, olderRevision, got.PendingPlanTemplateRevisionID)
	assert.JSONEq(t, olderConfig, string(got.PendingPlanConfigJSON))
}

func TestALastApplyReadsTheRevisionAndConfigItsRunRanWith(t *testing.T) {
	t.Parallel()
	f := applying(t, olderRevision, olderConfig)
	f.exec(`update stack_templates set last_applied_run_id = $2, last_applied_at = now() where id = $1`, webTemplate, webRun)

	got := f.seen(tenantA, webTemplate)

	assert.Equal(t, olderRevision, got.LastAppliedTemplateRevisionID)
	assert.JSONEq(t, olderConfig, string(got.LastAppliedConfigJSON))
}
