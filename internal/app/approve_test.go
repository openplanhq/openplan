package app_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// ApproveRun is the gate on apply: a run is applied only when it is the
// template's pending plan and that plan still describes desired state. How
// PlanState is derived is tested in internal/domain; these tests cover the
// gate's use of it, and that a refusal leaves a record and starts nothing.

// approver can approve on the fixture's stack and nothing more.
const approver = "ann"

// @openspec backend/runs/approving#a-plan-that-waits
func TestApproveRun_PlanMatchingDesiredStateIsApproved(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack(approver, authorization.RelationApprover)

	run, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRunApproved, run.Status)
	assert.Equal(t, []domain.TemplateRunApproval{{RunID: apptest.RunID, TenantID: apptest.Tenant, ApprovedBy: approver, ApprovedAt: apptest.Now}}, w.Store.Approvals)
}

// @openspec backend/runs/approving#a-plan-that-waits
// @openspec ui/run#approving-a-plan
func TestApproveRun_QueuesTheApplyOfTheApprovedRunsSnapshot(t *testing.T) {
	// The apply must run the snapshot that was planned, so the intent carries
	// the run's own commit and config.
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack(approver, authorization.RelationApprover)

	_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	require.Len(t, w.Store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplateApply, w.Store.Enqueued[0].Kind)
	var payload app.StartTemplateApplyPayload
	require.NoError(t, json.Unmarshal(w.Store.Enqueued[0].Payload, &payload))
	assert.Equal(t, apptest.RunID, payload.RunID)
	assert.Equal(t, "abc123", payload.ResolvedCommitSHA)
	assert.JSONEq(t, `{"size":"m"}`, string(payload.ConfigJSON))
}

func TestApproveRun_ApprovalIsAudited(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack(approver, authorization.RelationApprover)

	_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: approver,
		Action:       domain.AuditActionApprovalGranted,
		TenantID:     apptest.Tenant,
		StackID:      apptest.StackID,
		Outcome:      domain.AuditOutcomeSuccess,
		TargetID:     string(apptest.RunID),
	}}, w.Store.Audit)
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

// @openspec backend/runs/approving#a-plan-that-no-longer-matches
func TestApproveRun_RefusesAPlanThatNoLongerDescribesDesiredState(t *testing.T) {
	for _, tc := range stalePlans {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenPlanWaitingApproval()
			w.GrantStack(approver, authorization.RelationApprover)
			stackTemplate := w.Store.StackTemplates[apptest.StackTemplateID]
			tc.change(&stackTemplate)
			w.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate

			_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

			require.ErrorIs(t, err, app.ErrStackTemplatePlanStale)
			var stale *app.PlanStaleError
			require.ErrorAs(t, err, &stale)
			assert.Equal(t, app.PlanStaleError{RunNumber: apptest.RunNumber, PlanState: tc.planState}, *stale)
		})
	}
}

// @openspec backend/runs/approving#a-plan-that-no-longer-matches
func TestApproveRun_RefusedStalePlanStartsNothing(t *testing.T) {
	for _, tc := range stalePlans {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenPlanWaitingApproval()
			w.GrantStack(approver, authorization.RelationApprover)
			stackTemplate := w.Store.StackTemplates[apptest.StackTemplateID]
			tc.change(&stackTemplate)
			w.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate
			before := w.Store.WithoutAudit()

			_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

			require.Error(t, err)
			assert.Equal(t, before, w.Store.WithoutAudit(), "the run stays waiting, with no approval and no apply queued")
		})
	}
}

// @openspec backend/audit/trail#an-approval-that-comes-too-late
func TestApproveRun_RefusedStalePlanIsAuditedAsPlanStale(t *testing.T) {
	for _, tc := range stalePlans {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			w.GivenPlanWaitingApproval()
			w.GrantStack(approver, authorization.RelationApprover)
			stackTemplate := w.Store.StackTemplates[apptest.StackTemplateID]
			tc.change(&stackTemplate)
			w.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate

			_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

			require.Error(t, err)
			assert.Equal(t, []domain.SecurityAuditEvent{{
				ActorSubject: approver,
				Action:       domain.AuditActionApprovalRejected,
				TenantID:     apptest.Tenant,
				StackID:      apptest.StackID,
				Outcome:      domain.AuditOutcomeFailure,
				Operation:    domain.AuditOperationApproveRun,
				Reason:       domain.AuditReasonPlanStale,
				TargetID:     string(apptest.RunID),
			}}, w.Store.Audit)
		})
	}
}

// approvedRunWorld is a double-clicked approve: the first click approved
// run #7, and the second finds it no longer waiting.
func approvedRunWorld(t *testing.T) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GivenRunStatus(domain.TemplateRunApproved)
	w.GrantStack(approver, authorization.RelationApprover)
	return w
}

// @openspec backend/runs/approving#a-plan-someone-got-to-first
func TestApproveRun_RunNotWaitingForApprovalIsRefused(t *testing.T) {
	w := approvedRunWorld(t)

	_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.ErrorIs(t, err, app.ErrRunNotApprovable)
}

// @openspec backend/runs/approving#a-plan-someone-got-to-first
func TestApproveRun_RunNotWaitingForApprovalStartsNothing(t *testing.T) {
	w := approvedRunWorld(t)
	before := w.Store.WithoutAudit()

	_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.Error(t, err)
	assert.Equal(t, before, w.Store.WithoutAudit())
}

func TestApproveRun_RunNotWaitingForApprovalIsAuditedAsNotApprovable(t *testing.T) {
	w := approvedRunWorld(t)

	_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.Error(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, domain.AuditActionApprovalRejected, w.Store.Audit[0].Action)
	assert.Equal(t, domain.AuditReasonRunNotApprovable, w.Store.Audit[0].Reason)
}

func TestApproveRun_ApprovalIsUndoneWhenItsApplyCannotBeQueued(t *testing.T) {
	// The approval, its audit record and the apply intent commit together:
	// an approved run with no apply queued would never be applied, and a
	// retry would be refused as not approvable.
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack(approver, authorization.RelationApprover)
	w.Store.RefuseEnqueue = errors.New("outbox insert failed")
	before := w.Store.Clone()

	_, err := w.Service.ApproveRun(apptest.As(approver), app.ApproveRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.Error(t, err)
	assert.Equal(t, before, w.Store.Clone())
}
