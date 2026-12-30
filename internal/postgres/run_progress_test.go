package postgres_test

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
)

// What a run shows while it runs: the step each workflow execution is on, the
// executions in the order they carried the run, and the logs of its commands.

func startStep(f fixture, step domain.TemplateRunStep) error {
	return f.store.RecordTemplateRunStep(f.t.Context(), domain.TemplateRunStepActivityInput{
		RunID: webRun, TenantID: tenantA, Step: step,
	})
}

// steps reads st-web's run's step rows in the order they started, each as its
// step and status.
func (f fixture) steps() []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `
		select step || ' ' || status from template_run_step_executions where run_id = $1 order by id
	`, webRun)
	require.NoError(f.t, err)
	steps, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(f.t, err)
	return steps
}

func TestStartingARunStepEndsTheOneBeforeIt(t *testing.T) {
	t.Parallel()
	// A step runs until the next one starts.
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	require.NoError(t, startStep(f, domain.TemplateRunStepInitializing))

	err := startStep(f, domain.TemplateRunStepPlanning)

	require.NoError(t, err)
	assert.Equal(t, []string{"initializing succeeded", "planning running"}, f.steps())
}

func TestStartingTheStepARunIsAlreadyOnChangesNothing(t *testing.T) {
	t.Parallel()
	// It is the same write retried after its acknowledgement was lost. Ending
	// the running step first would end the retried step's own row, and the
	// insert after it would then find the step already ran.
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	require.NoError(t, startStep(f, domain.TemplateRunStepPlanning))

	err := startStep(f, domain.TemplateRunStepPlanning)

	require.NoError(t, err)
	assert.Equal(t, []string{"planning running"}, f.steps())
}

func TestStartingAStepTheRunAlreadyFinishedFailsAndKeepsItsTimeline(t *testing.T) {
	t.Parallel()
	// Each step runs once per execution; a second row would corrupt the
	// timeline, and so would ending the step that is running.
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	require.NoError(t, startStep(f, domain.TemplateRunStepInitializing))
	require.NoError(t, startStep(f, domain.TemplateRunStepPlanning))

	err := startStep(f, domain.TemplateRunStepInitializing)

	require.Error(t, err)
	assert.Equal(t, []string{"initializing succeeded", "planning running"}, f.steps())
}

func TestARunThatIsNotRunningHasNoStepToStart(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunWaitingApproval)

	err := startStep(f, domain.TemplateRunStepPlanning)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Empty(t, f.steps())
}

func TestARunsExecutionsListInTheOrderTheyStartedEachWithItsOwnSteps(t *testing.T) {
	t.Parallel()
	// st-web's run planned in one execution and is applying in another.
	f := applying(t, desiredRevision, desiredConfig)
	f.exec(`
		insert into template_run_step_executions (workflow_execution_id, run_id, tenant_id, step, status, started_at, finished_at)
		values ((select id from template_run_workflow_executions where phase = 'plan'), $1, $2, 'initializing', 'succeeded', now(), now()),
			((select id from template_run_workflow_executions where phase = 'plan'), $1, $2, 'planning', 'succeeded', now(), now()),
			((select id from template_run_workflow_executions where phase = 'apply'), $1, $2, 'applying', 'running', now(), null)
	`, webRun, tenantA)

	executions, err := f.store.ListTemplateRunExecutions(t.Context(), tenantA, webRun)

	require.NoError(t, err)
	stepOf := func(step domain.TemplateRunStepExecution) domain.TemplateRunStep { return step.Step }
	require.Equal(t, []domain.RunPhase{domain.RunPhasePlan, domain.RunPhaseApply},
		keys(executions, func(execution domain.TemplateRunWorkflowExecution) domain.RunPhase { return execution.Phase }))
	assert.Equal(t, []domain.TemplateRunStep{domain.TemplateRunStepInitializing, domain.TemplateRunStepPlanning}, keys(executions[0].Steps, stepOf))
	assert.Equal(t, []domain.TemplateRunStep{domain.TemplateRunStepApplying}, keys(executions[1].Steps, stepOf))
}

func TestRecordingALiveLogAgainOnceUploadedCompletesThatLog(t *testing.T) {
	t.Parallel()
	// A command's log is recorded live as it starts and again, under the same
	// phase and number, once its output is in the object store.
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	live := domain.TemplateRunLog{TenantID: tenantA, RunID: webRun, RunPhase: domain.RunPhasePlan, Seq: 1, Command: "plan", State: domain.TemplateRunLogLive}
	require.NoError(t, f.store.RecordTemplateRunLog(t.Context(), live))
	uploaded := live
	uploaded.State = domain.TemplateRunLogComplete
	uploaded.ObjectKey, uploaded.ContentType, uploaded.SizeBytes, uploaded.UploadedAt = "logs/run-web/plan-1", "text/plain", 42, createdEarlier

	err := f.store.RecordTemplateRunLog(t.Context(), uploaded)

	require.NoError(t, err)
	assert.Equal(t, 1, f.count(`select count(*) from template_run_logs
		where name = 'plan-1' and state = 'complete' and object_key = 'logs/run-web/plan-1' and size_bytes = 42`))
	assert.Equal(t, 1, f.count(`select count(*) from template_run_logs`))
}

func TestARunsLogsListThePlansBeforeTheApplysEachInCommandOrder(t *testing.T) {
	t.Parallel()
	// Phase first, then number: by number alone apply-1 would come before
	// plan-2, and by the phase's name, apply before plan.
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	f.exec(`insert into template_run_logs (tenant_id, run_id, run_phase, seq, command, state)
		values ($1, $2, 'apply', 1, 'apply', 'live'), ($1, $2, 'plan', 2, 'plan', 'live'), ($1, $2, 'plan', 1, 'init', 'live')`,
		tenantA, webRun)

	logs, err := f.store.ListTemplateRunLogs(t.Context(), tenantA, webRun)

	require.NoError(t, err)
	assert.Equal(t, []string{"plan-1", "plan-2", "apply-1"}, keys(logs, func(log domain.TemplateRunLog) string { return log.Name }))
}

// @openspec backend/auth/visibility#through-a-run-or-a-stack-they-can-see
func TestALogIsFoundOnlyUnderTheRunItBelongsTo(t *testing.T) {
	t.Parallel()
	// run-other, of the same install, has an apply-1 that run-web doesn't.
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)
	f.run(run{tenant: tenantA, id: "run-other", stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 2})
	f.exec(`insert into template_run_logs (tenant_id, run_id, run_phase, seq, command, state)
		values ($1, 'run-other', 'apply', 1, 'apply', 'live')`, tenantA)

	_, underItsRun := f.store.GetTemplateRunLog(t.Context(), tenantA, "run-other", "apply-1")
	_, underAnother := f.store.GetTemplateRunLog(t.Context(), tenantA, webRun, "apply-1")

	require.NoError(t, underItsRun)
	assert.ErrorIs(t, underAnother, app.ErrNotFound)
}
