package app_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// EndRun marks a run failed by hand when its workflow is gone. Only a
// workflow known to be gone may be ended for: one still running will end the
// run itself, and an unanswered question can't tell gone from unreachable.

// runningRunWorld is the fixture's run #7 mid-apply, with an operator to end
// it and whatever Temporal says about it.
func runningRunWorld(t *testing.T, held ...domain.TemplateRunWorkflow) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GivenRunStatus(domain.TemplateRunRunning)
	w.GrantStack(operator, authorization.RelationOperator)
	w.Workflows.Held = held
	return w
}

// @openspec backend/runs/approving#a-run-still-at-work
// @openspec ui/run#ending-a-run-that-still-works
func TestEndRun_RunWhoseWorkflowStillRunsIsNotEnded(t *testing.T) {
	w := runningRunWorld(t, domain.TemplateRunWorkflow{Phase: domain.RunPhasePlan, WorkflowID: "wf-plan", State: domain.TemplateRunWorkflowRunning})

	err := w.Service.EndRun(apptest.As(operator), app.EndRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	var running *app.RunWorkflowRunningError
	require.ErrorAs(t, err, &running)
	assert.Equal(t, apptest.RunNumber, running.RunNumber)
	assert.Equal(t, domain.TemplateRunRunning, w.Store.Runs[apptest.RunID].Status)
}

// @openspec backend/runs/approving#openplan-cant-find-out
func TestEndRun_TemporalNotAnsweringEndsNothing(t *testing.T) {
	w := runningRunWorld(t)
	w.Workflows.Unreachable = errors.New("connection refused")

	err := w.Service.EndRun(apptest.As(operator), app.EndRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.ErrorIs(t, err, app.ErrWorkflowsUnavailable)
	assert.Equal(t, domain.TemplateRunRunning, w.Store.Runs[apptest.RunID].Status)
}

// @openspec backend/runs/approving#a-run-nothing-will-finish
// @openspec ui/run#ending-a-run-that-has-died
func TestEndRun_RunWhoseWorkflowIsGoneEndsFailedByTheOperator(t *testing.T) {
	w := runningRunWorld(t)

	err := w.Service.EndRun(apptest.As(operator), app.EndRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID, Reason: "temporal restored from backup"})

	require.NoError(t, err)
	require.Len(t, w.Store.Ends, 1)
	assert.Equal(t, domain.UserID(operator), w.Store.Ends[0].EndedBy)
	assert.Equal(t, "temporal restored from backup", w.Store.Ends[0].Reason)
}

// @openspec backend/runs/approving#a-run-nothing-will-finish
func TestEndRun_RunWhoseWorkflowEndedWithoutItEndsFailed(t *testing.T) {
	// Terminated in Temporal, say: the workflow is there, and will never end
	// the run.
	w := runningRunWorld(t, domain.TemplateRunWorkflow{Phase: domain.RunPhasePlan, WorkflowID: "wf-plan", State: domain.TemplateRunWorkflowClosed, CloseStatus: "terminated"})

	err := w.Service.EndRun(apptest.As(operator), app.EndRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunFailed, w.Store.Runs[apptest.RunID].Status)
}

// @openspec backend/runs/approving#an-apply-that-was-ended
// @openspec ui/run#ending-a-run-that-has-died
func TestEndRun_EndedApplyOrDestroyTellsPeopleToPlanAgain(t *testing.T) {
	// An apply that may have started can have changed infrastructure, so
	// nothing about the stack should be trusted until a new plan.
	for _, operation := range []domain.OperationType{domain.OperationApply, domain.OperationDestroy} {
		t.Run(string(operation), func(t *testing.T) {
			w := runningRunWorld(t)
			run := w.Store.Runs[apptest.RunID]
			run.Operation = operation
			w.Store.Runs[apptest.RunID] = run

			err := w.Service.EndRun(apptest.As(operator), app.EndRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

			require.NoError(t, err)
			require.Len(t, w.Store.Ends, 1)
			assert.Contains(t, w.Store.Ends[0].Summary, "If its apply had started, the infrastructure may have changed: plan again")
		})
	}
}

// @openspec backend/runs/approving#ending-a-plan-that-waits
func TestEndRun_RunWaitingForApprovalIsNotEndable(t *testing.T) {
	// A waiting plan has no workflow carrying it; it is discarded, not ended.
	w := runningRunWorld(t)
	w.GivenRunStatus(domain.TemplateRunWaitingApproval)

	err := w.Service.EndRun(apptest.As(operator), app.EndRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.ErrorIs(t, err, app.ErrRunNotEndable)
	assert.Equal(t, domain.TemplateRunWaitingApproval, w.Store.Runs[apptest.RunID].Status)
}
