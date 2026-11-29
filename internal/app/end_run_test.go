package app_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// EndRun marks a run failed by hand when its workflow is gone. Only a
// workflow known to be gone may be ended for: one still running will end the
// run itself, and an unanswered question can't tell gone from unreachable.

// runningRunWorld is the fixture's run #7 mid-apply, with an operator to end
// it and whatever Temporal says about it.
func runningRunWorld(t *testing.T, held ...domain.TemplateRunWorkflow) *world {
	t.Helper()
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.givenRunStatus(domain.TemplateRunRunning)
	w.grantStack(operator, authorization.RelationOperator)
	w.workflows.held = held
	return w
}

func TestEndRun_RunWhoseWorkflowStillRunsIsNotEnded(t *testing.T) {
	w := runningRunWorld(t, domain.TemplateRunWorkflow{Phase: domain.RunPhasePlan, WorkflowID: "wf-plan", State: domain.TemplateRunWorkflowRunning})

	err := w.service.EndRun(as(operator), app.EndRunCommand{TenantID: tenant, RunID: runID})

	var running *app.RunWorkflowRunningError
	require.ErrorAs(t, err, &running)
	assert.Equal(t, runNumber, running.RunNumber)
	assert.Equal(t, domain.TemplateRunRunning, w.store.Runs[runID].Status)
}

func TestEndRun_TemporalNotAnsweringEndsNothing(t *testing.T) {
	w := runningRunWorld(t)
	w.workflows.unreachable = errors.New("connection refused")

	err := w.service.EndRun(as(operator), app.EndRunCommand{TenantID: tenant, RunID: runID})

	require.ErrorIs(t, err, app.ErrWorkflowsUnavailable)
	assert.Equal(t, domain.TemplateRunRunning, w.store.Runs[runID].Status)
}

func TestEndRun_RunWhoseWorkflowIsGoneEndsFailedByTheOperator(t *testing.T) {
	w := runningRunWorld(t)

	err := w.service.EndRun(as(operator), app.EndRunCommand{TenantID: tenant, RunID: runID, Reason: "temporal restored from backup"})

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunFailed, w.store.Runs[runID].Status)
	require.Len(t, w.store.Ends, 1)
	assert.Equal(t, domain.UserID(operator), w.store.Ends[0].EndedBy)
	assert.Equal(t, "temporal restored from backup", w.store.Ends[0].Reason)
}

func TestEndRun_EndedApplyTellsPeopleToPlanAgain(t *testing.T) {
	// An apply that may have started can have changed infrastructure, so
	// nothing about the stack should be trusted until a new plan.
	w := runningRunWorld(t)

	err := w.service.EndRun(as(operator), app.EndRunCommand{TenantID: tenant, RunID: runID})

	require.NoError(t, err)
	require.Len(t, w.store.Ends, 1)
	assert.Contains(t, w.store.Ends[0].Summary, "plan again")
}

func TestEndRun_RunWaitingForApprovalIsNotEndable(t *testing.T) {
	// A waiting plan has no workflow carrying it; it is discarded, not ended.
	w := runningRunWorld(t)
	w.givenRunStatus(domain.TemplateRunWaitingApproval)

	err := w.service.EndRun(as(operator), app.EndRunCommand{TenantID: tenant, RunID: runID})

	require.ErrorIs(t, err, app.ErrRunNotEndable)
	assert.Equal(t, domain.TemplateRunWaitingApproval, w.store.Runs[runID].Status)
}
