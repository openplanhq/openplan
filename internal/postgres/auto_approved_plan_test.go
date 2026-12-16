package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
)

// An auto-approved apply run plans in its apply execution, and records what
// its plan changes before it applies: the counts on that execution, and the
// resource changes as a plan with changes records them.

// autoApprovedRunIn arranges st-web with one auto-approved apply run in
// status, its apply execution running, as BeginTemplateApply leaves it.
func autoApprovedRunIn(t *testing.T, status domain.TemplateRunStatus) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: status, revision: desiredRevision, config: desiredConfig, number: 1})
	f.exec(`update template_runs set auto_approve = true where id = $1`, webRun)
	f.execution(tenantA, webRun, domain.RunPhaseApply, domain.TemplateRunExecutionRunning)
	return f
}

// twoChanges is a plan that destroys one resource and creates another, in
// reading order.
var twoChanges = &domain.PlanChanges{Total: 2, Changes: []domain.PlanResourceChange{
	{Address: "aws_iam_role.old", Mode: "managed", Type: "aws_iam_role", Name: "old", ProviderName: "aws", Action: domain.PlanChangeDestroy},
	{Address: "aws_s3_bucket.logs", Mode: "managed", Type: "aws_s3_bucket", Name: "logs", ProviderName: "aws", Action: domain.PlanChangeCreate},
}}

// listedAddresses are the addresses of the run's resource changes as stored,
// in their positions' order.
func (f fixture) listedAddresses(runID domain.TemplateRunID) []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `select address from template_run_resource_changes where run_id = $1 order by position`, runID)
	require.NoError(f.t, err)
	defer rows.Close()
	var addresses []string
	for rows.Next() {
		var address string
		require.NoError(f.t, rows.Scan(&address))
		addresses = append(addresses, address)
	}
	require.NoError(f.t, rows.Err())
	return addresses
}

func recordAutoApprovedPlan(f fixture, changes *domain.PlanChanges) error {
	return f.store.RecordAutoApprovedPlan(f.t.Context(), domain.RecordAutoApprovedPlanActivityInput{
		TenantID: tenantA, RunID: webRun, Summary: domain.PlanSummary{Add: 1, Destroy: 1},
	}, changes)
}

func TestRecordingAnAutoApprovedPlanListsItsChangesInReadingOrder(t *testing.T) {
	t.Parallel()
	f := autoApprovedRunIn(t, domain.TemplateRunRunning)

	require.NoError(t, recordAutoApprovedPlan(f, twoChanges))

	assert.Equal(t, []string{"aws_iam_role.old", "aws_s3_bucket.logs"}, f.listedAddresses(webRun))
}

func TestRecordingAnAutoApprovedPlanMarksItsListComplete(t *testing.T) {
	t.Parallel()
	f := autoApprovedRunIn(t, domain.TemplateRunRunning)

	require.NoError(t, recordAutoApprovedPlan(f, twoChanges))

	assert.Equal(t, 1, f.count(`select count(*) from template_runs
		where id = $1 and plan_changes_state = 'complete' and plan_changes_total = 2`, webRun))
}

func TestRecordingAnAutoApprovedPlanPutsItsCountsOnTheRunningApplyExecution(t *testing.T) {
	t.Parallel()
	// Until the apply records what it did, the run reads the plan's counts.
	f := autoApprovedRunIn(t, domain.TemplateRunRunning)

	require.NoError(t, recordAutoApprovedPlan(f, twoChanges))

	assert.Equal(t, 1, f.count(`select count(*) from template_run_workflow_executions
		where run_id = $1 and phase = 'apply' and resource_add = 1 and resource_change = 0 and resource_destroy = 1`, webRun))
}

func TestRecordingAnAutoApprovedPlanWithoutAListMarksItUnavailable(t *testing.T) {
	t.Parallel()
	f := autoApprovedRunIn(t, domain.TemplateRunRunning)

	require.NoError(t, recordAutoApprovedPlan(f, nil))

	assert.Equal(t, 1, f.count(`select count(*) from template_runs
		where id = $1 and plan_changes_state = 'unavailable' and plan_changes_total is null`, webRun))
}

func TestRecordingAnAutoApprovedPlanAgainKeepsOneList(t *testing.T) {
	t.Parallel()
	// A retry whose first attempt committed.
	f := autoApprovedRunIn(t, domain.TemplateRunRunning)
	require.NoError(t, recordAutoApprovedPlan(f, twoChanges))

	require.NoError(t, recordAutoApprovedPlan(f, twoChanges))

	assert.Equal(t, 2, f.count(`select count(*) from template_run_resource_changes where run_id = $1`, webRun))
}

func TestRecordingAnAutoApprovedPlanForAnApprovedRunIsNotFoundAndListsNothing(t *testing.T) {
	t.Parallel()
	// An approved run's list is its plan's, recorded when the plan finished.
	f := runIn(t, domain.TemplateRunRunning)
	f.execution(tenantA, webRun, domain.RunPhaseApply, domain.TemplateRunExecutionRunning)

	err := recordAutoApprovedPlan(f, twoChanges)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, 0, f.count(`select count(*) from template_run_resource_changes`))
}

func TestRecordingAnAutoApprovedPlanForARunNoLongerRunningIsNotFoundAndListsNothing(t *testing.T) {
	t.Parallel()
	f := autoApprovedRunIn(t, domain.TemplateRunFailed)

	err := recordAutoApprovedPlan(f, twoChanges)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, 0, f.count(`select count(*) from template_run_resource_changes`))
}
