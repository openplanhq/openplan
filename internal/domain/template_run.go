package domain

// One Terraform operation against a stack template, and its lifecycle.

import (
	"encoding/json"
	"slices"
	"time"
)

// OperationType identifies what a run is for, as the Terraform CLI would name
// it. A plan run only plans: it shows what would change and ends. An apply run
// saves a plan of the desired state and applies it once someone approves it,
// or, started with auto-approve, plans and applies straight away, with nothing
// to approve. A destroy run saves a plan to destroy everything and applies it
// once approved; it has no auto-approve.
type OperationType string

const (
	OperationPlan    OperationType = "plan"
	OperationApply   OperationType = "apply"
	OperationDestroy OperationType = "destroy"
)

// TerraformCommandType identifies one Terraform subprocess command run by an executor.
type TerraformCommandType string

const (
	TerraformCommandInit            TerraformCommandType = "init"
	TerraformCommandSelectWorkspace TerraformCommandType = "select_workspace"
	TerraformCommandPlan            TerraformCommandType = "plan"
	// TerraformCommandPlanDestroy is a destroy run's plan: a plan to destroy
	// everything the template manages. It is the same step and records the
	// same log as TerraformCommandPlan.
	TerraformCommandPlanDestroy TerraformCommandType = "plan_destroy"
	// TerraformCommandApply and TerraformCommandDestroy both apply the run's
	// saved plan. They stay two commands because a destroy records the
	// destroying and destroyed events around it.
	TerraformCommandApply   TerraformCommandType = "apply"
	TerraformCommandDestroy TerraformCommandType = "destroy"
	// TerraformCommandApplyAutoApprove plans and applies in one go, with no
	// saved plan, so it is the one apply that takes the run's variables. It
	// is the same step and records the same log as TerraformCommandApply.
	// Only an auto-approved run that started before such runs planned first
	// runs it: one now runs TerraformCommandPlan, then TerraformCommandApply
	// on that plan, so its changes are listed as an approved run's are.
	TerraformCommandApplyAutoApprove TerraformCommandType = "apply_auto_approve"
)

// TerraformExecutable is the binary every Terraform command runs.
const TerraformExecutable = "tofu"

// terraformCommandLines is each command as a run's logs show it: what
// actually ran, minus the arguments people do not need to read (the workspace
// name, -input=false, the plan file). -destroy stays because it changes what
// the step means. Both applies of a saved plan, a destroy's included, run
// "apply".
var terraformCommandLines = map[TerraformCommandType]string{
	TerraformCommandInit:             "init",
	TerraformCommandSelectWorkspace:  "workspace select",
	TerraformCommandPlan:             "plan",
	TerraformCommandPlanDestroy:      "plan -destroy",
	TerraformCommandApply:            tofuApply,
	TerraformCommandDestroy:          tofuApply,
	TerraformCommandApplyAutoApprove: tofuApply,
}

// tofuApply is the subcommand all three applies run. It is tofu's word, not
// OperationApply's, which only happens to spell the same.
const tofuApply = "apply"

// Valid reports whether the command is one an executor runs.
func (command TerraformCommandType) Valid() bool {
	_, ok := terraformCommandLines[command]
	return ok
}

// CommandLine is the command as people read it: "tofu plan -destroy". Empty
// for a command that is not valid.
func (command TerraformCommandType) CommandLine() string {
	line, ok := terraformCommandLines[command]
	if !ok {
		return ""
	}
	return TerraformExecutable + " " + line
}

// PlanSummary counts the resource changes in a saved plan. A replacement
// counts once as an add and once as a destroy, as Terraform's own summary line
// does.
type PlanSummary struct {
	Add     int `json:"add"`
	Change  int `json:"change"`
	Destroy int `json:"destroy"`
}

// Valid reports whether the operation is one of the supported operation types.
func (operation OperationType) Valid() bool {
	switch operation {
	case OperationPlan, OperationApply, OperationDestroy:
		return true
	default:
		return false
	}
}

// TemplateRunStatus is a run's lifecycle state: the one fact about a run that
// decides what may happen to it next. It is not progress. What a running run
// is doing is its Step.
type TemplateRunStatus string

const (
	TemplateRunQueued TemplateRunStatus = "queued"
	// TemplateRunRunning is a run a workflow is working on: planning, or,
	// once claimed for its apply, applying. What it is doing right now is its
	// Step.
	TemplateRunRunning         TemplateRunStatus = "running"
	TemplateRunWaitingApproval TemplateRunStatus = "waiting_approval"
	TemplateRunApproved        TemplateRunStatus = "approved"
	TemplateRunCompleted       TemplateRunStatus = "completed"
	TemplateRunFailed          TemplateRunStatus = "failed"
	TemplateRunCanceled        TemplateRunStatus = "canceled"
)

// AllTemplateRunStatuses is every status a run may hold, in lifecycle order.
//
// Valid below checks against it, so a status added to the constants above must
// be added here too, or Valid rejects it.
var AllTemplateRunStatuses = []TemplateRunStatus{
	TemplateRunQueued,
	TemplateRunRunning,
	TemplateRunWaitingApproval,
	TemplateRunApproved,
	TemplateRunCompleted,
	TemplateRunFailed,
	TemplateRunCanceled,
}

// Valid reports whether the status is one of the supported run states.
func (status TemplateRunStatus) Valid() bool {
	return slices.Contains(AllTemplateRunStatuses, status)
}

// Terminal reports whether a run status represents no further workflow work.
func (status TemplateRunStatus) Terminal() bool {
	switch status {
	case TemplateRunCompleted, TemplateRunFailed, TemplateRunCanceled:
		return true
	case TemplateRunQueued, TemplateRunRunning, TemplateRunWaitingApproval, TemplateRunApproved:
		return false
	default:
		return false
	}
}

// InProgress reports whether openplan is at work on a run in this status, or
// about to be. A run that waits for approval waits for a person, so it isn't.
func (status TemplateRunStatus) InProgress() bool {
	switch status {
	case TemplateRunQueued, TemplateRunRunning, TemplateRunApproved:
		return true
	case TemplateRunWaitingApproval, TemplateRunCompleted, TemplateRunFailed, TemplateRunCanceled:
		return false
	default:
		return false
	}
}

// TemplateRunStep is what a running run is doing right now, for the people
// watching it. It is not a status: nothing branches on it. It is recorded when
// a step starts, never when one finishes, and kept when the run ends, so a
// failed run still says where it failed. The zero value is a run that has not
// started a step.
type TemplateRunStep string

const (
	TemplateRunStepWaitingForExecutor TemplateRunStep = "waiting_for_executor"
	TemplateRunStepPreparingWorkspace TemplateRunStep = "preparing_workspace"
	TemplateRunStepFetchingSource     TemplateRunStep = "fetching_source"
	TemplateRunStepRestoringPlan      TemplateRunStep = "restoring_plan"
	TemplateRunStepInitializing       TemplateRunStep = "initializing"
	TemplateRunStepSelectingWorkspace TemplateRunStep = "selecting_workspace"
	TemplateRunStepPlanning           TemplateRunStep = "planning"
	TemplateRunStepSavingPlan         TemplateRunStep = "saving_plan"
	TemplateRunStepApplying           TemplateRunStep = "applying"
)

// AllTemplateRunSteps is every step a run may record, in the order a run
// takes them. The step check constraint in the migrations lists the same
// values.
var AllTemplateRunSteps = []TemplateRunStep{
	TemplateRunStepWaitingForExecutor,
	TemplateRunStepPreparingWorkspace,
	TemplateRunStepFetchingSource,
	TemplateRunStepRestoringPlan,
	TemplateRunStepInitializing,
	TemplateRunStepSelectingWorkspace,
	TemplateRunStepPlanning,
	TemplateRunStepSavingPlan,
	TemplateRunStepApplying,
}

// Valid reports whether the step is one a run may record. The zero value is
// not: it is what a run has before it records one.
func (step TemplateRunStep) Valid() bool {
	return slices.Contains(AllTemplateRunSteps, step)
}

// TemplateRunEvent is something a run did to its stack template. The workflow
// records it as it happens, rather than the store inferring it from a status.
type TemplateRunEvent string

const (
	// TemplateRunApplied is an apply run's apply succeeding: what it applied
	// is now what is live.
	TemplateRunApplied TemplateRunEvent = "applied"
	// TemplateRunDestroying is a destroy run about to destroy. From here, a
	// failure leaves its stack template failed.
	TemplateRunDestroying TemplateRunEvent = "destroying"
	// TemplateRunDestroyed is a destroy run's destroy succeeding, or its plan
	// finding nothing left to destroy.
	TemplateRunDestroyed TemplateRunEvent = "destroyed"
)

// TemplateRunExecutionStatus is where one workflow execution of a run, or one
// step of it, stands: running, or finished one way or the other.
type TemplateRunExecutionStatus string

const (
	TemplateRunExecutionRunning   TemplateRunExecutionStatus = "running"
	TemplateRunExecutionSucceeded TemplateRunExecutionStatus = "succeeded"
	TemplateRunExecutionFailed    TemplateRunExecutionStatus = "failed"
)

// TemplateRunWorkflowExecution is one workflow that carried a run: its plan,
// or its apply. An approved apply run has both; a plan run and an
// auto-approved apply run have one.
type TemplateRunWorkflowExecution struct {
	Phase      RunPhase `json:"phase"`
	WorkflowID string   `json:"workflow_id"`
	// Actor is who started this execution: the run's requester for a plan or
	// an auto-approved apply, and its approver for an approved apply.
	Actor UserID `json:"actor"`
	// ActorDisplayName labels Actor for people, as TriggerActorDisplayName
	// labels the run's trigger actor.
	ActorDisplayName string                     `json:"actor_display_name"`
	Status           TemplateRunExecutionStatus `json:"status"`
	// FinishedAt is omitted from JSON while the execution runs.
	StartedAt    time.Time `json:"started_at"`
	FinishedAt   time.Time `json:"finished_at,omitzero"`
	ErrorSummary string    `json:"error_summary"`
	// CommandError is what the Terraform command it failed in said, its errors
	// from the first on; empty when it did not fail in one.
	CommandError string `json:"command_error"`
	// Summary is what a plan would change, or what an apply did. Nil for a
	// plan with no changes, and until it is known.
	Summary *PlanSummary               `json:"summary"`
	Steps   []TemplateRunStepExecution `json:"steps"`
}

// TemplateRunStepExecution is one step a workflow execution ran. A step runs
// until the next one starts, or until its execution ends.
type TemplateRunStepExecution struct {
	Step      TemplateRunStep            `json:"step"`
	Status    TemplateRunExecutionStatus `json:"status"`
	StartedAt time.Time                  `json:"started_at"`
	// FinishedAt is omitted from JSON while the step runs.
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

// TemplateRun is one Terraform operation against a StackTemplate.
type TemplateRun struct {
	ID                 TemplateRunID      `json:"id"`
	TenantID           TenantID           `json:"tenant_id"`
	StackTemplateID    StackTemplateID    `json:"stack_template_id"`
	TemplateRevisionID TemplateRevisionID `json:"template_revision_id"`
	TemplateID         TemplateID         `json:"template_id"`
	Operation          OperationType      `json:"operation"`
	SourceRef          string             `json:"source_ref"`
	ResolvedCommitSHA  string             `json:"resolved_commit_sha"`
	WorkspaceName      string             `json:"workspace_name"`
	ConfigJSON         json.RawMessage    `json:"config_json"`
	BackendType        string             `json:"backend_type"`
	BackendConfigHash  string             `json:"backend_config_hash"`
	Status             TemplateRunStatus  `json:"status"`
	// Step is what the run is doing, or, once it ended, what it was doing
	// last: the latest step of the workflow execution that started last.
	// Empty until that execution starts a step.
	Step         TemplateRunStep `json:"step"`
	TriggerActor UserID          `json:"trigger_actor"`
	// TriggerActorDisplayName labels TriggerActor for people: the name the
	// users projection holds for that subject, or the subject itself when it
	// has no row. The app fills it on every run it hands out; the store
	// neither reads nor writes it. TriggerActor stays the identity.
	TriggerActorDisplayName string `json:"trigger_actor_display_name"`
	// CreatedAt is when the run was requested. When work started is its
	// executions' StartedAt.
	CreatedAt time.Time `json:"created_at"`
	// CompletedAt is omitted from JSON until the run ends, rather than
	// reading as the zero time.
	CompletedAt time.Time `json:"completed_at,omitzero"`
	// DiscardedBy is who discarded the run's plan, which ended the run, so
	// CompletedAt is when. Empty for a run that ended any other way.
	DiscardedBy UserID `json:"discarded_by"`
	// DiscardedByDisplayName labels DiscardedBy for people, as
	// TriggerActorDisplayName labels the run's trigger actor.
	DiscardedByDisplayName string `json:"discarded_by_display_name"`
	// ErrorSummary is why the run failed: its failed workflow execution's
	// error. Empty otherwise.
	ErrorSummary string `json:"error_summary"`
	// CommandError is that failed execution's CommandError: what Terraform
	// said, apart from the workflow's wrapper in ErrorSummary.
	CommandError string `json:"command_error"`
	// FailedCommand is that execution's command CommandError came from. Empty
	// when CommandError is, and for a run that failed before it was recorded.
	FailedCommand TerraformCommandType `json:"failed_command"`
	// RunNumber counts runs within one stack template, from 1. It is what
	// people see and what URLs carry; ID stays the identity everywhere else.
	RunNumber int `json:"run_number"`
	// AutoApprove means the trigger actor asked an apply run to apply straight
	// away, without waiting for anyone to approve its plan.
	AutoApprove bool `json:"auto_approve"`
	// PlanSummary is what the plan would change, from the run's plan
	// execution, or, for an auto-approved apply, which has no plan execution,
	// its apply execution's: what its plan would change while it applies,
	// then what the apply changed. Nil until known, and for a plan with no
	// changes.
	PlanSummary *PlanSummary `json:"plan_summary"`
	// PlanChangesState says what the run's list of resource changes is:
	// complete, cut short, or unavailable although the plan had changes.
	// Empty until a plan with changes finishes.
	PlanChangesState PlanChangesState `json:"plan_changes_state,omitempty"`
	// PlanChangesTotal counts every resource change the plan had, listed or
	// not. Nil when there is no list.
	PlanChangesTotal *int `json:"plan_changes_total,omitempty"`
	// Executions are the workflows that carried the run, in the order they
	// started, each with its steps. Only a read of one run fills them, empty
	// for a run no workflow has carried yet; a list leaves them nil, which
	// omits the field.
	Executions []TemplateRunWorkflowExecution `json:"executions,omitzero"`
}

// TemplateRunLogState is where a run log's output lives. A log exists from
// the moment its command starts, before any of its output is uploaded.
type TemplateRunLogState string

const (
	// TemplateRunLogLive is a command still running: its output is not in
	// the object store yet.
	TemplateRunLogLive TemplateRunLogState = "live"
	// TemplateRunLogComplete is a log whose output is in the object store.
	TemplateRunLogComplete TemplateRunLogState = "complete"
	// TemplateRunLogLost is a log whose output will never reach the object
	// store; LostReason says why.
	TemplateRunLogLost TemplateRunLogState = "lost"
)

// Valid reports whether state is one the store accepts.
func (state TemplateRunLogState) Valid() bool {
	switch state {
	case TemplateRunLogLive, TemplateRunLogComplete, TemplateRunLogLost:
		return true
	default:
		return false
	}
}

// TemplateRunLogLostReason is why a lost log's output never reached the
// object store.
type TemplateRunLogLostReason string

const (
	// LogLostUploadFailed is a command that finished but whose upload kept
	// failing.
	LogLostUploadFailed TemplateRunLogLostReason = "upload_failed"
	// LogLostExecutorGone is a command whose executor stopped answering
	// before its output was uploaded.
	LogLostExecutorGone TemplateRunLogLostReason = "executor_gone"
	// LogLostRunTerminated is a log whose run's workflow was stopped
	// mid-command, so nothing recorded the log: the run was canceled, or an
	// operator ended it because its workflow was gone.
	LogLostRunTerminated TemplateRunLogLostReason = "run_terminated"
	// LogLostRecordFailed is a log still live after its run completed or
	// failed: the run's commands ran to the end, so the workflow reached the
	// log's final record and could not write it.
	LogLostRecordFailed TemplateRunLogLostReason = "record_failed"
)

// TemplateRunLog is one command's log within a run: where its output lives
// and, once uploaded, its object-store location.
type TemplateRunLog struct {
	TenantID TenantID      `json:"tenant_id"`
	RunID    TemplateRunID `json:"run_id"`
	// Name is unique within the run: the key the log is stored and read
	// under (RunLogName), not something to show.
	Name string `json:"name"`
	// RunPhase and Command are what wrote the log: the run's plan or apply,
	// and the Terraform command it ran. Seq is its place among the phase's
	// logs, from 1, which is the order they ran in.
	RunPhase RunPhase             `json:"run_phase"`
	Seq      int                  `json:"seq"`
	Command  TerraformCommandType `json:"command"`
	// State is where the output lives. LostReason is set only when State is
	// lost.
	State      TemplateRunLogState      `json:"state"`
	LostReason TemplateRunLogLostReason `json:"lost_reason,omitempty"`
	// CommandLine is Command as people read it. Derived when the log is
	// read, never stored, so it follows what the executor runs.
	CommandLine string `json:"command_line"`
	// The object fields are zero unless State is complete: there is nothing
	// in the object store to describe before then.
	ObjectKey   string    `json:"object_key"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	UploadedAt  time.Time `json:"uploaded_at"`
}

// TemplateRunApproval records who approved a waiting run.
// TemplateRunApproval records who approved a waiting run.
type TemplateRunApproval struct {
	RunID      TemplateRunID
	TenantID   TenantID
	ApprovedBy UserID
	ApprovedAt time.Time
}

// TemplateRunDiscard records who threw away a plan waiting for approval, and
// why. A discarded run ends canceled.
type TemplateRunDiscard struct {
	RunID       TemplateRunID
	TenantID    TenantID
	RequestedBy UserID
	Reason      string
	RequestedAt time.Time
}

// TemplateRunEnd records an operator ending a queued or running run by hand,
// because no workflow is left to end it: Temporal lost the workflow, or has
// it closed without this database ever hearing. An ended run fails. Summary
// is why, for the people reading the run; Reason is what the operator said,
// if anything.
type TemplateRunEnd struct {
	RunID    TemplateRunID
	TenantID TenantID
	EndedBy  UserID
	Reason   string
	EndedAt  time.Time
	Summary  string
	// WorkflowID is the workflow that should have carried the run, for a run
	// no workflow ever claimed: its failed execution is recorded under it.
	WorkflowID string
}
