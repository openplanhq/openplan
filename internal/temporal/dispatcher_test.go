package temporal_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	workflowpb "go.temporal.io/api/workflow/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/temporal"
)

// started is one ExecuteWorkflow call, as Temporal would receive it.
type started struct {
	options  client.StartWorkflowOptions
	workflow any
	args     []any
}

// fakeTemporal stands in for the Temporal server behind WorkflowClient. It
// records every start, answers each start with startErr, and describes a
// workflow by ID from described, or with describeErrs[id].
type fakeTemporal struct {
	starts   []started
	startErr error

	described    map[string]enumspb.WorkflowExecutionStatus
	describeErrs map[string]error
	describedIDs []string
	describedRun []string
}

func (fake *fakeTemporal) ExecuteWorkflow(_ context.Context, options client.StartWorkflowOptions, workflow any, args ...any) (client.WorkflowRun, error) {
	fake.starts = append(fake.starts, started{options: options, workflow: workflow, args: args})
	return nil, fake.startErr
}

func (fake *fakeTemporal) DescribeWorkflowExecution(_ context.Context, workflowID, runID string) (*workflowservice.DescribeWorkflowExecutionResponse, error) {
	fake.describedIDs = append(fake.describedIDs, workflowID)
	fake.describedRun = append(fake.describedRun, runID)
	if err := fake.describeErrs[workflowID]; err != nil {
		return nil, err
	}
	return &workflowservice.DescribeWorkflowExecutionResponse{
		WorkflowExecutionInfo: &workflowpb.WorkflowExecutionInfo{Status: fake.described[workflowID]},
	}, nil
}

func runInput() domain.TemplateRunWorkflowInput {
	return domain.TemplateRunWorkflowInput{
		RunID:           "run-1",
		TenantID:        "tenant-1",
		StackTemplateID: "stack-template-1",
		Operation:       domain.OperationApply,
	}
}

// startOnce is the start every workflow gets: on the control queue, at most
// once per ID. A running workflow is reused and a closed one refused, so a
// redelivered start never runs a workflow twice.
func startOnce(id string) client.StartWorkflowOptions {
	return client.StartWorkflowOptions{
		ID:                       id,
		TaskQueue:                "control",
		WorkflowIDReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}
}

var errUnavailable = errors.New("temporal unavailable")

// --- Starting workflows ---

func TestStartTemplatePlanStartsThePlanWorkflowOnceUnderTheRunsID(t *testing.T) {
	fake := &fakeTemporal{}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{TerraformTimeout: time.Hour})

	err := dispatcher.StartTemplatePlan(context.Background(), runInput())

	require.NoError(t, err)
	want := runInput()
	want.TerraformTimeout = time.Hour
	assert.Equal(t, []started{{
		options:  startOnce("template-run/tenant-1/run-1"),
		workflow: "TemplatePlanWorkflow",
		args:     []any{want},
	}}, fake.starts)
}

func TestStartTemplateApplyStartsTheApplyWorkflowOnceUnderAnIDOfItsOwn(t *testing.T) {
	// Its own ID, extending the run's: under the plan's ID the reuse policy
	// would refuse it, since the plan workflow has closed by then.
	fake := &fakeTemporal{}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{TerraformTimeout: time.Hour})

	err := dispatcher.StartTemplateApply(context.Background(), runInput())

	require.NoError(t, err)
	want := runInput()
	want.TerraformTimeout = time.Hour
	assert.Equal(t, []started{{
		options:  startOnce("template-run/tenant-1/run-1/apply"),
		workflow: "TemplateApplyWorkflow",
		args:     []any{want},
	}}, fake.starts)
}

func TestStartTemplateSyncStartsTheSyncWorkflowOnceUnderTheSyncsID(t *testing.T) {
	fake := &fakeTemporal{}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{TerraformTimeout: time.Hour})
	input := domain.TemplateSyncWorkflowInput{SyncID: "sync-1", TenantID: "tenant-1", TemplateID: "template-1", RepoOwner: "acme", RepoName: "infrastructure", SourceRef: "main"}

	err := dispatcher.StartTemplateSync(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []started{{
		options:  startOnce("template-sync/tenant-1/sync-1"),
		workflow: "TemplateSyncWorkflow",
		args:     []any{input},
	}}, fake.starts)
}

func TestRunWorkflowKeepsATimeoutItWasAlreadyGiven(t *testing.T) {
	// Only an unset timeout is stamped; one already in the input stands.
	fake := &fakeTemporal{}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{TerraformTimeout: time.Hour})
	input := runInput()
	input.TerraformTimeout = 3 * time.Hour

	err := dispatcher.StartTemplatePlan(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, fake.starts, 1)
	assert.Equal(t, 3*time.Hour, fake.starts[0].args[0].(domain.TemplateRunWorkflowInput).TerraformTimeout)
}

func TestRunWorkflowWithNoConfiguredTimeoutLeavesTheWorkflowsDefault(t *testing.T) {
	// Zero tells the workflow to use its own default.
	fake := &fakeTemporal{}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

	err := dispatcher.StartTemplateApply(context.Background(), runInput())

	require.NoError(t, err)
	require.Len(t, fake.starts, 1)
	assert.Zero(t, fake.starts[0].args[0].(domain.TemplateRunWorkflowInput).TerraformTimeout)
}

// eachStart is every start the dispatcher offers, with the context its
// errors carry.
var eachStart = []struct {
	name    string
	context string
	start   func(*temporal.Dispatcher) error
}{
	{"plan", "start template run workflow", func(d *temporal.Dispatcher) error {
		return d.StartTemplatePlan(context.Background(), runInput())
	}},
	{"apply", "start template apply workflow", func(d *temporal.Dispatcher) error {
		return d.StartTemplateApply(context.Background(), runInput())
	}},
	{"sync", "start template sync workflow", func(d *temporal.Dispatcher) error {
		return d.StartTemplateSync(context.Background(), domain.TemplateSyncWorkflowInput{SyncID: "sync-1", TenantID: "tenant-1"})
	}},
}

func TestStartReportedAsAlreadyStartedSucceeds(t *testing.T) {
	// Under the options the dispatcher sends, the SDK absorbs
	// WorkflowExecutionAlreadyStarted itself and returns the existing run
	// (go.temporal.io/sdk v1.45.0, internal_workflow_client.go), so this
	// error never reaches the dispatcher today. This only guards the case
	// where WorkflowExecutionErrorWhenAlreadyStarted is ever set: a
	// redelivered start must still count as started, or the queued intent
	// is rescheduled forever. The real guard on idempotence is the exact
	// options comparison in the start tests, which pins that flag false.
	for _, tt := range eachStart {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeTemporal{startErr: serviceerror.NewWorkflowExecutionAlreadyStarted("workflow execution already started", "", "")}
			dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

			err := tt.start(dispatcher)

			assert.NoError(t, err)
		})
	}
}

func TestStartThatTemporalRefusesForAnyOtherReasonFails(t *testing.T) {
	// A dropped error would mark the queued intent done while the workflow
	// never started; returned, the queue retries it.
	for _, tt := range eachStart {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeTemporal{startErr: errUnavailable}
			dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

			err := tt.start(dispatcher)

			require.ErrorIs(t, err, errUnavailable)
			assert.ErrorContains(t, err, tt.context)
		})
	}
}

// --- Describing a run's workflows ---

func TestDescribeAsksAboutTheRunsPlanAndApplyWorkflows(t *testing.T) {
	fake := &fakeTemporal{}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

	_, err := dispatcher.DescribeTemplateRunWorkflows(context.Background(), "tenant-1", "run-1")

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"template-run/tenant-1/run-1", "template-run/tenant-1/run-1/apply"}, fake.describedIDs)
}

func TestDescribeAsksForEachWorkflowsLatestRun(t *testing.T) {
	// An empty run ID describes the workflow ID's latest run; a pinned one
	// could describe an execution that has since been replaced.
	fake := &fakeTemporal{}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

	_, err := dispatcher.DescribeTemplateRunWorkflows(context.Background(), "tenant-1", "run-1")

	require.NoError(t, err)
	assert.Equal(t, []string{"", ""}, fake.describedRun)
}

func TestDescribeOfAnAbsentPlanStillReportsARunningApply(t *testing.T) {
	// Once the plan's history passes Temporal's retention it reads as
	// absent while its apply may still be running; missing the apply would
	// let an operator end a run that is still changing infrastructure.
	fake := &fakeTemporal{
		described:    map[string]enumspb.WorkflowExecutionStatus{"template-run/tenant-1/run-1/apply": enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING},
		describeErrs: map[string]error{"template-run/tenant-1/run-1": serviceerror.NewNotFound("workflow not found")},
	}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

	workflows, err := dispatcher.DescribeTemplateRunWorkflows(context.Background(), "tenant-1", "run-1")

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunWorkflow{
		{Phase: domain.RunPhasePlan, WorkflowID: "template-run/tenant-1/run-1", State: domain.TemplateRunWorkflowAbsent},
		{Phase: domain.RunPhaseApply, WorkflowID: "template-run/tenant-1/run-1/apply", State: domain.TemplateRunWorkflowRunning},
	}, workflows)
}

func TestDescribeReportsAWorkflowTemporalHasNeverHeardOfAsAbsent(t *testing.T) {
	// Absence is the fact an operator ending a stuck run acts on, so it is
	// an answer, not an error.
	fake := &fakeTemporal{
		described:    map[string]enumspb.WorkflowExecutionStatus{"template-run/tenant-1/run-1": enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED},
		describeErrs: map[string]error{"template-run/tenant-1/run-1/apply": serviceerror.NewNotFound("workflow not found")},
	}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

	workflows, err := dispatcher.DescribeTemplateRunWorkflows(context.Background(), "tenant-1", "run-1")

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunWorkflow{
		{Phase: domain.RunPhasePlan, WorkflowID: "template-run/tenant-1/run-1", State: domain.TemplateRunWorkflowClosed, CloseStatus: "completed"},
		{Phase: domain.RunPhaseApply, WorkflowID: "template-run/tenant-1/run-1/apply", State: domain.TemplateRunWorkflowAbsent},
	}, workflows)
}

func TestDescribeThatCannotReachTemporalFailsRatherThanReportAbsence(t *testing.T) {
	// An unreachable Temporal read as an absent workflow would let an
	// operator end a run that is still running.
	fake := &fakeTemporal{describeErrs: map[string]error{"template-run/tenant-1/run-1": errUnavailable}}
	dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

	workflows, err := dispatcher.DescribeTemplateRunWorkflows(context.Background(), "tenant-1", "run-1")

	require.ErrorIs(t, err, errUnavailable)
	assert.ErrorContains(t, err, "template-run/tenant-1/run-1")
	assert.Nil(t, workflows)
}

func TestDescribeReadsEachExecutionStatusAsOpenOrClosedAndHow(t *testing.T) {
	// The close status is shown to the operator in Temporal UI's own words.
	// A paused workflow, or one in a status this client cannot name, is
	// open: only a workflow known to be over lets a run be ended.
	tests := []struct {
		status      enumspb.WorkflowExecutionStatus
		state       domain.TemplateRunWorkflowState
		closeStatus string
	}{
		{enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING, domain.TemplateRunWorkflowRunning, ""},
		{enumspb.WORKFLOW_EXECUTION_STATUS_PAUSED, domain.TemplateRunWorkflowRunning, ""},
		{enumspb.WORKFLOW_EXECUTION_STATUS_UNSPECIFIED, domain.TemplateRunWorkflowRunning, ""},
		{enumspb.WorkflowExecutionStatus(99), domain.TemplateRunWorkflowRunning, ""},
		{enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED, domain.TemplateRunWorkflowClosed, "completed"},
		{enumspb.WORKFLOW_EXECUTION_STATUS_FAILED, domain.TemplateRunWorkflowClosed, "failed"},
		{enumspb.WORKFLOW_EXECUTION_STATUS_CANCELED, domain.TemplateRunWorkflowClosed, "canceled"},
		{enumspb.WORKFLOW_EXECUTION_STATUS_TERMINATED, domain.TemplateRunWorkflowClosed, "terminated"},
		{enumspb.WORKFLOW_EXECUTION_STATUS_CONTINUED_AS_NEW, domain.TemplateRunWorkflowClosed, "continued_as_new"},
		{enumspb.WORKFLOW_EXECUTION_STATUS_TIMED_OUT, domain.TemplateRunWorkflowClosed, "timed_out"},
	}
	for _, tt := range tests {
		t.Run(tt.status.String(), func(t *testing.T) {
			fake := &fakeTemporal{described: map[string]enumspb.WorkflowExecutionStatus{"template-run/tenant-1/run-1": tt.status}}
			dispatcher := temporal.NewDispatcher(fake, temporal.DispatcherOptions{})

			workflows, err := dispatcher.DescribeTemplateRunWorkflows(context.Background(), "tenant-1", "run-1")

			require.NoError(t, err)
			assert.Equal(t, tt.state, workflows[0].State)
			assert.Equal(t, tt.closeStatus, workflows[0].CloseStatus)
		})
	}
}
