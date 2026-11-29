package workflows_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/workflows"
)

// The workflows schedule every activity by name, so the test environment
// needs a typed function registered under each name before OnActivity can
// mock it. These answer the way a healthy control plane and executor would;
// a test that depends on an answer arranges it with OnActivity, which wins
// over the registered function.
//
// FinishPlan is the exception: what a plan's outcome is decides the whole
// rest of the plan workflow, so every test that reaches it says which.
var healthyActivities = map[string]any{
	domain.RecordTemplateRunStatusActivityName:  func(context.Context, domain.TemplateRunStatusActivityInput) error { return nil },
	domain.RecordTemplateRunStepActivityName:    func(context.Context, domain.TemplateRunStepActivityInput) error { return nil },
	domain.RecordTemplateRunEventActivityName:   func(context.Context, domain.TemplateRunEventActivityInput) error { return nil },
	domain.RecordTemplateRunLogActivityName:     func(context.Context, domain.TemplateRunLog) error { return nil },
	domain.RecordTemplateSyncStatusActivityName: func(context.Context, domain.TemplateSyncStatusActivityInput) error { return nil },
	domain.RecordTemplateSyncStepActivityName:   func(context.Context, domain.TemplateSyncStepActivityInput) error { return nil },
	domain.SealSourceTokenActivityName: func(context.Context, domain.SealSourceTokenActivityInput) (domain.SealSourceTokenActivityOutput, error) {
		return domain.SealSourceTokenActivityOutput{SealedToken: []byte("sealed-token")}, nil
	},
	domain.SealRunCredentialsActivityName: func(context.Context, domain.SealRunCredentialsActivityInput) (domain.SealRunCredentialsActivityOutput, error) {
		return domain.SealRunCredentialsActivityOutput{SealedEnvironment: []byte("sealed-environment")}, nil
	},
	domain.SealPlanKeyActivityName: func(context.Context, domain.SealPlanKeyActivityInput) (domain.SealPlanKeyActivityOutput, error) {
		return domain.SealPlanKeyActivityOutput{SealedPlanKey: []byte("sealed-plan-key")}, nil
	},
	domain.FinishPlanActivityName: func(context.Context, domain.FinishPlanActivityInput) (domain.PlanOutcome, error) {
		return "", errors.New("the test arranged no plan outcome")
	},
	domain.BeginApplyActivityName: func(context.Context, domain.BeginApplyActivityInput) (domain.BeginApplyActivityOutput, error) {
		return domain.BeginApplyActivityOutput{Claimed: true}, nil
	},
	domain.SyncTemplateActivityName: func(context.Context, domain.TemplateSyncActivityInput) (domain.TemplateSyncActivityOutput, error) {
		return domain.TemplateSyncActivityOutput{Status: domain.TemplateSyncStateCompleted, Recorded: true}, nil
	},
	domain.PrepareWorkspaceActivityName: func(context.Context, domain.PrepareWorkspaceActivityInput) (domain.PrepareWorkspaceActivityOutput, error) {
		return domain.PrepareWorkspaceActivityOutput{WorkspacePath: workspacePath, PublicKey: []byte("executor-key")}, nil
	},
	domain.FetchSourceActivityName: func(context.Context, domain.FetchSourceActivityInput) (domain.FetchSourceActivityOutput, error) {
		return domain.FetchSourceActivityOutput{TerraformPath: workspacePath + "/source/network"}, nil
	},
	domain.RunTerraformActivityName: func(context.Context, domain.RunTerraformActivityInput) (domain.RunTerraformActivityOutput, error) {
		return domain.RunTerraformActivityOutput{HasChanges: true, Summary: domain.PlanSummary{Add: 2, Change: 1}}, nil
	},
	domain.UploadLogActivityName: func(context.Context, domain.UploadLogActivityInput) (domain.TemplateRunLog, error) {
		return domain.TemplateRunLog{ContentType: "text/plain", SizeBytes: 42, UploadedAt: uploadedAt}, nil
	},
	domain.UploadPlanActivityName:       func(context.Context, domain.PlanArtifactActivityInput) error { return nil },
	domain.DownloadPlanActivityName:     func(context.Context, domain.PlanArtifactActivityInput) error { return nil },
	domain.ReleaseRunKeyActivityName:    func(context.Context, domain.ReleaseRunKeyActivityInput) error { return nil },
	domain.CleanupWorkspaceActivityName: func(context.Context, domain.CleanupWorkspaceActivityInput) error { return nil },
}

const workspacePath = "/runs/run-1"

var uploadedAt = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// activityCall is one attempt at one of healthyActivities' activities, as the
// workflow scheduled it.
type activityCall struct {
	name string
	info activity.Info
	args converter.EncodedValues
}

// harness is one workflow execution in Temporal's test environment, with
// every activity attempt it makes recorded in the order they started.
type harness struct {
	t   *testing.T
	env *testsuite.TestWorkflowEnvironment

	mu            sync.Mutex
	calls         []activityCall
	sessionQueues []string
}

// sessionCreationActivityName is the activity the Temporal SDK schedules to
// open a session, on a queue it derives from the one the workflow names.
const sessionCreationActivityName = "internalSessionCreationActivity"

func newHarness(t *testing.T) *harness {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	// The environment logs every activity it runs; a failure's assertion
	// says all that matters.
	suite.SetLogger(log.NewStructuredLogger(slog.New(slog.DiscardHandler)))
	env := suite.NewTestWorkflowEnvironment()
	// The run workflows open an executor session, which the test
	// environment only serves with the session worker on, as production's
	// executor runs it.
	env.SetWorkerOptions(worker.Options{EnableSessionWorker: true})
	// Registered the way the api registers them, so every test starts a
	// workflow by the name the dispatcher starts it by.
	for _, registration := range workflows.Registered() {
		env.RegisterWorkflowWithOptions(registration.Workflow, workflow.RegisterOptions{Name: registration.Name})
	}
	for name, fn := range healthyActivities {
		env.RegisterActivityWithOptions(fn, activity.RegisterOptions{Name: name})
	}
	h := &harness{t: t, env: env}
	env.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, args converter.EncodedValues) {
		h.mu.Lock()
		defer h.mu.Unlock()
		// Session bookkeeping activities are the SDK's, not the workflow's;
		// only the queue a session was asked for on is the workflow's choice.
		if info.ActivityType.Name == sessionCreationActivityName {
			h.sessionQueues = append(h.sessionQueues, info.TaskQueue)
		}
		if _, ok := healthyActivities[info.ActivityType.Name]; !ok {
			return
		}
		h.calls = append(h.calls, activityCall{name: info.ActivityType.Name, info: *info, args: args})
	})
	return h
}

// run executes the workflow registered as name to its end and returns its
// error.
func (h *harness) run(name string, input any) error {
	h.t.Helper()
	h.env.ExecuteWorkflow(name, input)
	require.True(h.t, h.env.IsWorkflowCompleted(), "workflow did not complete")
	return h.env.GetWorkflowError()
}

// runAs is run with the workflow started under workflowID.
func (h *harness) runAs(workflowID, name string, input any) error {
	h.env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: workflowID})
	return h.run(name, input)
}

func (h *harness) callsOf(name string) []activityCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	var calls []activityCall
	for _, call := range h.calls {
		if call.name == name {
			calls = append(calls, call)
		}
	}
	return calls
}

// attempts counts the attempts made at activity name.
func (h *harness) attempts(name string) int {
	return len(h.callsOf(name))
}

// inputsOf decodes the input of every attempt at activity name, in order.
func inputsOf[T any](h *harness, name string) []T {
	h.t.Helper()
	var inputs []T
	for _, call := range h.callsOf(name) {
		var input T
		require.NoError(h.t, call.args.Get(&input))
		inputs = append(inputs, input)
	}
	return inputs
}

// sequence is the order the named activities started in. A RunTerraform
// reads as the command it ran, since which command runs when is what the
// order says.
func (h *harness) sequence(names ...string) []string {
	h.t.Helper()
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}
	h.mu.Lock()
	calls := append([]activityCall(nil), h.calls...)
	h.mu.Unlock()
	var sequence []string
	for _, call := range calls {
		if !wanted[call.name] {
			continue
		}
		if call.name != domain.RunTerraformActivityName {
			sequence = append(sequence, call.name)
			continue
		}
		var input domain.RunTerraformActivityInput
		require.NoError(h.t, call.args.Get(&input))
		sequence = append(sequence, "terraform "+string(input.Command))
	}
	return sequence
}

// statuses are the run statuses the workflow wrote, in order.
func (h *harness) statuses() []domain.TemplateRunStatus {
	var statuses []domain.TemplateRunStatus
	for _, input := range inputsOf[domain.TemplateRunStatusActivityInput](h, domain.RecordTemplateRunStatusActivityName) {
		statuses = append(statuses, input.Status)
	}
	return statuses
}

// events are the stack template events the workflow recorded, in order.
func (h *harness) events() []domain.TemplateRunEventActivityInput {
	return inputsOf[domain.TemplateRunEventActivityInput](h, domain.RecordTemplateRunEventActivityName)
}

// commands are the Terraform commands the workflow ran, in order.
func (h *harness) commands() []domain.TerraformCommandType {
	var commands []domain.TerraformCommandType
	for _, input := range inputsOf[domain.RunTerraformActivityInput](h, domain.RunTerraformActivityName) {
		commands = append(commands, input.Command)
	}
	return commands
}

// finalLogRows are the rows the workflow wrote for its logs once their
// commands ended, leaving out the live rows written before each started.
func (h *harness) finalLogRows() []domain.TemplateRunLog {
	var rows []domain.TemplateRunLog
	for _, row := range inputsOf[domain.TemplateRunLog](h, domain.RecordTemplateRunLogActivityName) {
		if row.State != domain.TemplateRunLogLive {
			rows = append(rows, row)
		}
	}
	return rows
}

// syncStatuses are the sync statuses the workflow wrote, in order.
func (h *harness) syncStatuses() []domain.TemplateSyncStatusActivityInput {
	return inputsOf[domain.TemplateSyncStatusActivityInput](h, domain.RecordTemplateSyncStatusActivityName)
}

func runInput(operation domain.OperationType) domain.TemplateRunWorkflowInput {
	return domain.TemplateRunWorkflowInput{
		RunID:             "run-1",
		TenantID:          "tenant-1",
		StackTemplateID:   "stack-template-1",
		Operation:         operation,
		SourceRef:         "main",
		ResolvedCommitSHA: "0123456789abcdef0123456789abcdef01234567",
		WorkspaceName:     "default",
		RepoOwner:         "acme",
		RepoName:          "infrastructure",
		RootPath:          "network",
		ConfigJSON:        []byte(`{"region":"eu-west-1"}`),
	}
}

func autoApproved(input domain.TemplateRunWorkflowInput) domain.TemplateRunWorkflowInput {
	input.AutoApprove = true
	return input
}
