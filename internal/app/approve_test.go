package app_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// ApproveRun is the gate on apply: a run is applied only when it is the
// template's pending plan and that plan still describes desired state. How
// PlanState is derived is tested in internal/domain; these tests cover the
// gate's use of it, and that a refusal leaves a record and starts nothing.

// approver can approve on the fixture's stack and nothing more.
const approver = "ann"

func TestApproveRun_PlanMatchingDesiredStateIsApproved(t *testing.T) {
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.grantStack(approver, authorization.RelationApprover)

	run, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunApproved, run.Status)
	assert.Equal(t, []domain.TemplateRunApproval{{RunID: runID, TenantID: tenant, ApprovedBy: approver, ApprovedAt: now}}, w.store.Approvals)
}

func TestApproveRun_QueuesTheApplyOfTheApprovedRunsSnapshot(t *testing.T) {
	// The apply must run the snapshot that was planned, so the intent carries
	// the run's own commit and config.
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.grantStack(approver, authorization.RelationApprover)

	_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

	require.NoError(t, err)
	require.Len(t, w.store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplateApply, w.store.Enqueued[0].Kind)
	var payload app.StartTemplateApplyPayload
	require.NoError(t, json.Unmarshal(w.store.Enqueued[0].Payload, &payload))
	assert.Equal(t, runID, payload.RunID)
	assert.Equal(t, "abc123", payload.ResolvedCommitSHA)
	assert.JSONEq(t, `{"size":"m"}`, string(payload.ConfigJSON))
}

func TestApproveRun_ApprovalIsAudited(t *testing.T) {
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.grantStack(approver, authorization.RelationApprover)

	_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: approver,
		Action:       domain.AuditActionApprovalGranted,
		TenantID:     tenant,
		Outcome:      domain.AuditOutcomeSuccess,
	}}, w.store.Audit)
}

// Every way the plan can stop vouching for what would run. Each row changes
// one fact of givenPlanWaitingApproval, where the plan of run #7 ran against
// rev-2 with {"size":"m"}, exactly what is desired.
var stalePlans = []struct {
	name      string
	change    func(*domain.StackTemplate)
	planState domain.PlanState
}{
	{
		name:      "desired config changed after the plan",
		change:    func(st *domain.StackTemplate) { st.DesiredConfigJSON = json.RawMessage(`{"size":"l"}`) },
		planState: domain.PlanStale,
	},
	{
		name:      "desired revision changed after the plan",
		change:    func(st *domain.StackTemplate) { st.DesiredTemplateRevisionID = "rev-3" },
		planState: domain.PlanStale,
	},
	{
		// A newer plan, run-8, completed for the same desired state. Its plan
		// matches, but it is not the plan the approver of run #7 reviewed.
		name:      "a different run is the pending plan",
		change:    func(st *domain.StackTemplate) { st.PendingPlanRunID = "run-8" },
		planState: domain.PlanMatches,
	},
	{
		// The pending plan was cleared, by an apply or a discard of another run.
		name: "no plan is pending",
		change: func(st *domain.StackTemplate) {
			st.PendingPlanRunID = ""
			st.PendingPlanTemplateRevisionID = ""
			st.PendingPlanConfigJSON = nil
		},
		planState: domain.PlanNone,
	},
}

func TestApproveRun_RefusesAPlanThatNoLongerDescribesDesiredState(t *testing.T) {
	for _, tc := range stalePlans {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.givenPlanWaitingApproval()
			w.grantStack(approver, authorization.RelationApprover)
			stackTemplate := w.store.StackTemplates[stackTemplateID]
			tc.change(&stackTemplate)
			w.store.StackTemplates[stackTemplateID] = stackTemplate

			_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

			require.ErrorIs(t, err, app.ErrStackTemplatePlanStale)
			var stale *app.PlanStaleError
			require.ErrorAs(t, err, &stale)
			assert.Equal(t, app.PlanStaleError{RunNumber: runNumber, PlanState: tc.planState}, *stale)
		})
	}
}

func TestApproveRun_RefusedStalePlanStartsNothing(t *testing.T) {
	for _, tc := range stalePlans {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.givenPlanWaitingApproval()
			w.grantStack(approver, authorization.RelationApprover)
			stackTemplate := w.store.StackTemplates[stackTemplateID]
			tc.change(&stackTemplate)
			w.store.StackTemplates[stackTemplateID] = stackTemplate
			before := w.store.withoutAudit()

			_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

			require.Error(t, err)
			assert.Equal(t, before, w.store.withoutAudit(), "the run stays waiting, with no approval and no apply queued")
		})
	}
}

func TestApproveRun_RefusedStalePlanIsAuditedAsPlanStale(t *testing.T) {
	for _, tc := range stalePlans {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.givenPlanWaitingApproval()
			w.grantStack(approver, authorization.RelationApprover)
			stackTemplate := w.store.StackTemplates[stackTemplateID]
			tc.change(&stackTemplate)
			w.store.StackTemplates[stackTemplateID] = stackTemplate

			_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

			require.Error(t, err)
			assert.Equal(t, []domain.SecurityAuditEvent{{
				ActorSubject: approver,
				Action:       domain.AuditActionApprovalRejected,
				TenantID:     tenant,
				StackID:      stackID,
				Outcome:      domain.AuditOutcomeFailure,
				Operation:    domain.AuditOperationApproveRun,
				Reason:       domain.AuditReasonPlanStale,
				TargetID:     string(runID),
			}}, w.store.Audit)
		})
	}
}

// approvedRunWorld is a double-clicked approve: the first click approved
// run #7, and the second finds it no longer waiting.
func approvedRunWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.givenRunStatus(domain.TemplateRunApproved)
	w.grantStack(approver, authorization.RelationApprover)
	return w
}

func TestApproveRun_RunNotWaitingForApprovalIsRefused(t *testing.T) {
	w := approvedRunWorld(t)

	_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

	require.ErrorIs(t, err, app.ErrRunNotApprovable)
}

func TestApproveRun_RunNotWaitingForApprovalStartsNothing(t *testing.T) {
	w := approvedRunWorld(t)
	before := w.store.withoutAudit()

	_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

	require.Error(t, err)
	assert.Equal(t, before, w.store.withoutAudit())
}

func TestApproveRun_RunNotWaitingForApprovalIsAuditedAsNotApprovable(t *testing.T) {
	w := approvedRunWorld(t)

	_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

	require.Error(t, err)
	require.Len(t, w.store.Audit, 1)
	assert.Equal(t, domain.AuditActionApprovalRejected, w.store.Audit[0].Action)
	assert.Equal(t, domain.AuditReasonRunNotApprovable, w.store.Audit[0].Reason)
}

func TestApproveRun_ApprovalIsUndoneWhenItsApplyCannotBeQueued(t *testing.T) {
	// The approval, its audit record and the apply intent commit together:
	// an approved run with no apply queued would never be applied, and a
	// retry would be refused as not approvable.
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.grantStack(approver, authorization.RelationApprover)
	w.store.refuseEnqueue = errors.New("outbox insert failed")
	before := w.store.clone()

	_, err := w.service.ApproveRun(as(approver), app.ApproveRunCommand{TenantID: tenant, RunID: runID})

	require.Error(t, err)
	assert.Equal(t, before, w.store.clone())
}
