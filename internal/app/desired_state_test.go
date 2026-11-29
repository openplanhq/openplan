package app_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// Desired state (a template's revision and config) is what a run snapshots
// and a plan vouches for. These cover the rule that keeps a waiting plan
// honest (desired can't move while a run is in flight), what a desired config
// may hold, and what a started run snapshots.

// operator can run and edit the fixture's stack template.
const operator = "olly"

func TestUpdateStackTemplateConfig_RefusedWhileAPlanWaitsForApproval(t *testing.T) {
	// The apply gate is only the backstop; this is the rule that keeps a
	// waiting plan describing desired state.
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.UpdateStackTemplateConfig(as(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, ConfigJSON: json.RawMessage(`{"size":"l"}`),
	})

	var inFlight *app.RunInFlightError
	require.ErrorAs(t, err, &inFlight)
	assert.Equal(t, app.RunInFlightError{RunNumber: runNumber, Status: domain.TemplateRunWaitingApproval}, *inFlight)
	assert.JSONEq(t, `{"size":"m"}`, string(w.store.StackTemplates[stackTemplateID].DesiredConfigJSON))
}

func TestChangeStackTemplateRevision_RefusedWhileAPlanWaitsForApproval(t *testing.T) {
	w := newWorld(t)
	w.givenPlanWaitingApproval()
	w.givenRevision("rev-3", sizeVariable)
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.ChangeStackTemplateRevision(as(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, TargetTemplateRevisionID: "rev-3",
	})

	require.ErrorIs(t, err, app.ErrTemplateRunInFlight)
	assert.Equal(t, revisionID, w.store.StackTemplates[stackTemplateID].DesiredTemplateRevisionID)
}

func TestUpdateStackTemplateConfig_StoresAValidConfigAsDesired(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.UpdateStackTemplateConfig(as(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, ConfigJSON: json.RawMessage(`{"size":"l"}`),
	})

	require.NoError(t, err)
	assert.JSONEq(t, `{"size":"l"}`, string(w.store.StackTemplates[stackTemplateID].DesiredConfigJSON))
}

// fieldProblem is a FieldError reduced to where it is and what it is.
type fieldProblem struct {
	Path  []string
	Issue app.Issue
}

func fieldProblems(err error) []fieldProblem {
	problems := []fieldProblem{}
	for _, fieldErr := range app.FieldErrors(err) {
		problems = append(problems, fieldProblem{Path: fieldErr.Path, Issue: fieldErr.Issue})
	}
	return problems
}

func TestUpdateStackTemplateConfig_ReportsEveryBadVariableUnderItsOwnField(t *testing.T) {
	// One answer marks every field: each sent value's problem in name order,
	// then missing required variables in declared order.
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.givenRevision(revisionID,
		domain.TemplateVariable{Name: "region", TypeExpression: "string", Required: true},
		domain.TemplateVariable{Name: "size", TypeExpression: "string"},
		domain.TemplateVariable{Name: "password", TypeExpression: "string", Sensitive: true},
		domain.TemplateVariable{Name: "count", TypeExpression: "number"},
	)
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.UpdateStackTemplateConfig(as(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID,
		ConfigJSON: json.RawMessage(`{"zzz":1,"password":"hunter2","count":"many","size":null}`),
	})

	require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
	assert.Equal(t, []fieldProblem{
		{Path: []string{"config", "count"}, Issue: app.IssueInvalid},
		{Path: []string{"config", "password"}, Issue: app.IssueSensitive},
		{Path: []string{"config", "size"}, Issue: app.IssueNull},
		{Path: []string{"config", "zzz"}, Issue: app.IssueUnknown},
		{Path: []string{"config", "region"}, Issue: app.IssueRequired},
	}, fieldProblems(err))
	assert.JSONEq(t, `{"size":"m"}`, string(w.store.StackTemplates[stackTemplateID].DesiredConfigJSON))
}

func TestUpdateStackTemplateConfig_SensitiveValueIsNeverStored(t *testing.T) {
	// Config is stored in the clear and shown to every viewer of the stack.
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.givenRevision(revisionID, domain.TemplateVariable{Name: "password", TypeExpression: "string", Sensitive: true})
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.UpdateStackTemplateConfig(as(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, ConfigJSON: json.RawMessage(`{"password":"hunter2"}`),
	})

	require.ErrorIs(t, err, app.ErrStackTemplateConfigInvalid)
	assert.NotContains(t, string(w.store.StackTemplates[stackTemplateID].DesiredConfigJSON), "hunter2")
}

func TestUpdateStackTemplateConfig_WrongValueDeepInsideIsNamedByItsPath(t *testing.T) {
	// The second subnet is the bad one, so the message points at index 1.
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.givenRevision(revisionID, domain.TemplateVariable{Name: "subnets", TypeExpression: "list(number)"})
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.UpdateStackTemplateConfig(as(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, ConfigJSON: json.RawMessage(`{"subnets":[1,"a"]}`),
	})

	problems := app.FieldErrors(err)
	require.Len(t, problems, 1)
	assert.Contains(t, problems[0].Message, "subnets[1]: ")
}

func TestUpdateStackTemplateConfig_ValueTerraformWouldConvertIsAccepted(t *testing.T) {
	// Terraform reads "3" as a number in a .tfvars.json, so refusing it
	// would refuse a value tofu runs with.
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.givenRevision(revisionID, domain.TemplateVariable{Name: "count", TypeExpression: "number"})
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.UpdateStackTemplateConfig(as(operator), app.UpdateStackTemplateConfigCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, ConfigJSON: json.RawMessage(`{"count":"3"}`),
	})

	require.NoError(t, err)
}

func TestChangeStackTemplateRevision_CarriesOnlyValuesTheTargetStillTakesInTheClear(t *testing.T) {
	// rev-3 keeps size, drops gone, and makes token sensitive: token's old
	// plaintext must not survive into a config everyone can read.
	w := newWorld(t)
	w.givenIdleStackTemplate()
	stackTemplate := w.store.StackTemplates[stackTemplateID]
	stackTemplate.DesiredConfigJSON = json.RawMessage(`{"size":"m","token":"abc","gone":"x"}`)
	w.store.StackTemplates[stackTemplateID] = stackTemplate
	w.givenRevision("rev-3", sizeVariable, domain.TemplateVariable{Name: "token", TypeExpression: "string", Sensitive: true})
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.ChangeStackTemplateRevision(as(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, TargetTemplateRevisionID: "rev-3",
	})

	require.NoError(t, err)
	changed := w.store.StackTemplates[stackTemplateID]
	assert.Equal(t, domain.TemplateRevisionID("rev-3"), changed.DesiredTemplateRevisionID)
	assert.JSONEq(t, `{"size":"m"}`, string(changed.DesiredConfigJSON))
}

func TestChangeStackTemplateRevision_RevisionOfAnotherTemplateIsRefused(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.givenRevision("rev-other", sizeVariable)
	other := w.store.revisions["rev-other"]
	other.TemplateID = "tpl-other"
	w.store.revisions["rev-other"] = other
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.ChangeStackTemplateRevision(as(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, TargetTemplateRevisionID: "rev-other",
	})

	require.ErrorIs(t, err, app.ErrStackTemplateRevisionNotChangeable)
	assert.Equal(t, revisionID, w.store.StackTemplates[stackTemplateID].DesiredTemplateRevisionID)
}

func TestStartTemplateRun_RunSnapshotsDesiredState(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.grantStack(operator, authorization.RelationOperator)

	started, err := w.service.StartTemplateRun(as(operator), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationPlan})

	require.NoError(t, err)
	stored := w.store.Runs[started.ID]
	assert.Equal(t, revisionID, stored.TemplateRevisionID)
	assert.JSONEq(t, `{"size":"m"}`, string(stored.ConfigJSON))
	assert.Equal(t, "abc123", stored.ResolvedCommitSHA)
	assert.Equal(t, domain.TemplateRunQueued, stored.Status)
	assert.Equal(t, domain.UserID(operator), stored.TriggerActor)
}

func TestStartTemplateRun_QueuesThePlanOfTheNewRun(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.grantStack(operator, authorization.RelationOperator)

	started, err := w.service.StartTemplateRun(as(operator), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationPlan})

	require.NoError(t, err)
	require.Len(t, w.store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplatePlan, w.store.Enqueued[0].Kind)
	assert.Equal(t, started.ID, decodeRunID(t, w.store.Enqueued[0]))
}

func TestStartTemplateRun_AutoApprovedApplyQueuesTheApplyWithNoPlan(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.grantStack(approver, authorization.RelationApprover)

	started, err := w.service.StartTemplateRun(as(approver), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationApply, AutoApprove: true})

	require.NoError(t, err)
	require.Len(t, w.store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplateApply, w.store.Enqueued[0].Kind)
	assert.Equal(t, started.ID, decodeRunID(t, w.store.Enqueued[0]))
}

func TestStartTemplateRun_AutoApprovedApplyIsAuditedAsAnApproval(t *testing.T) {
	// The approval is given at start, so its record is written at start.
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.grantStack(approver, authorization.RelationApprover)

	_, err := w.service.StartTemplateRun(as(approver), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationApply, AutoApprove: true})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: approver, Action: domain.AuditActionApprovalGranted, TenantID: tenant, Outcome: domain.AuditOutcomeSuccess,
	}}, w.store.Audit)
}

// Only an apply can be auto-approved. Without that rule an auto-approved
// destroy would start the apply workflow: a destroy with no plan anyone
// reviewed.
var notAutoApprovable = []domain.OperationType{domain.OperationDestroy, domain.OperationPlan}

func TestStartTemplateRun_AutoApprovedRunThatIsNotAnApplyIsRefused(t *testing.T) {
	for _, operation := range notAutoApprovable {
		t.Run(string(operation), func(t *testing.T) {
			w := newWorld(t)
			w.givenIdleStackTemplate()
			w.grantStack(approver, authorization.RelationApprover)

			_, err := w.service.StartTemplateRun(as(approver), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: operation, AutoApprove: true})

			require.ErrorIs(t, err, app.ErrInvalidCommand)
			assert.Equal(t, []fieldProblem{{Path: []string{"auto_approve"}, Issue: app.IssueApplyOnly}}, fieldProblems(err))
		})
	}
}

func TestStartTemplateRun_AutoApprovedRunThatIsNotAnApplyQueuesNothing(t *testing.T) {
	for _, operation := range notAutoApprovable {
		t.Run(string(operation), func(t *testing.T) {
			w := newWorld(t)
			w.givenIdleStackTemplate()
			w.grantStack(approver, authorization.RelationApprover)

			_, err := w.service.StartTemplateRun(as(approver), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: operation, AutoApprove: true})

			require.Error(t, err)
			assert.Empty(t, w.store.Runs)
			assert.Empty(t, w.store.Enqueued)
		})
	}
}

func TestChangeStackTemplateRevision_RevisionThatIsNotActiveIsRefused(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	w.givenRevision("rev-3", sizeVariable)
	w.givenRevisionStatus("rev-3", domain.TemplateRevisionInvalid)
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.ChangeStackTemplateRevision(as(operator), app.ChangeStackTemplateRevisionCommand{
		TenantID: tenant, StackTemplateID: stackTemplateID, TargetTemplateRevisionID: "rev-3",
	})

	require.ErrorIs(t, err, app.ErrRevisionNotInstallable)
	assert.Equal(t, revisionID, w.store.StackTemplates[stackTemplateID].DesiredTemplateRevisionID)
}

func TestAddTemplateToStack_RevisionThatIsNotActiveIsRefused(t *testing.T) {
	w := newWorld(t)
	w.givenStack()
	w.givenRevision(revisionID, sizeVariable)
	w.givenRevisionStatus(revisionID, domain.TemplateRevisionValidating)
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.AddTemplateToStack(as(operator), app.AddTemplateToStackCommand{
		TenantID: tenant, StackID: stackID, TemplateRevisionID: revisionID, ConfigJSON: json.RawMessage(`{"size":"m"}`),
	})

	require.ErrorIs(t, err, app.ErrRevisionNotInstallable)
	assert.Empty(t, w.store.StackTemplates)
}

func TestStartTemplateRun_TemplateThatIsNotActiveIsNotRunnable(t *testing.T) {
	w := newWorld(t)
	w.givenIdleStackTemplate()
	stackTemplate := w.store.StackTemplates[stackTemplateID]
	stackTemplate.Lifecycle = domain.StackTemplateDestroyed
	w.store.StackTemplates[stackTemplateID] = stackTemplate
	w.grantStack(operator, authorization.RelationOperator)

	_, err := w.service.StartTemplateRun(as(operator), app.StartTemplateRunCommand{TenantID: tenant, StackTemplateID: stackTemplateID, Operation: domain.OperationPlan})

	require.ErrorIs(t, err, app.ErrStackTemplateNotRunnable)
	assert.Empty(t, w.store.Runs)
	assert.Empty(t, w.store.Enqueued)
}

func decodeRunID(t *testing.T, request queue.Request) domain.TemplateRunID {
	t.Helper()
	var payload domain.TemplateRunWorkflowInput
	require.NoError(t, json.Unmarshal(request.Payload, &payload))
	return payload.RunID
}
