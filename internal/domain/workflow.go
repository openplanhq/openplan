package domain

// Payloads and names crossing the Temporal boundary.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

const (
	// ControlTaskQueue carries workflow tasks and every activity that touches
	// product state or secrets. Only the control plane polls it.
	ControlTaskQueue = "control"
	// ExecutionTaskQueue carries the activities that run next to tenant
	// Terraform. The executor polls it, and nothing that polls it holds a
	// database connection or a key.
	//
	// Both names are constants rather than configuration: the workflow names the
	// execution queue in its activity options, and a queue named by env on one
	// side and by code on the other fails silently, with tasks waiting on a
	// queue nobody polls. Environments are separated by Temporal namespace.
	ExecutionTaskQueue = "execution"

	// TemplatePlanWorkflowName plans a run. TemplateApplyWorkflowName applies a
	// plan someone approved, or plans and applies an auto-approved run.
	TemplatePlanWorkflowName  = "TemplatePlanWorkflow"
	TemplateApplyWorkflowName = "TemplateApplyWorkflow"
	TemplateSyncWorkflowName  = "TemplateSyncWorkflow"
	// TemplatePollWorkflowName is one tick of the template poll, which the
	// schedule TemplatePollScheduleID starts every interval.
	TemplatePollWorkflowName = "TemplatePollWorkflow"
	TemplatePollScheduleID   = "template-poll"

	RecordTemplateRunStatusActivityName = "RecordTemplateRunStatus"
	RecordTemplateRunLogActivityName    = "RecordTemplateRunLog"
	RecordTemplateRunStepActivityName   = "RecordTemplateRunStep"
	RecordTemplateRunEventActivityName  = "RecordTemplateRunEvent"
	// The sync activities keep the names they had when a sync was called a
	// registration: recorded workflow histories name them, and a renamed
	// activity would fail those histories on replay.
	RecordTemplateSyncStatusActivityName = "RecordTemplateRegistrationStatus"
	RecordTemplateSyncStepActivityName   = "RecordTemplateRegistrationStep"
	PrepareWorkspaceActivityName         = "PrepareWorkspace"
	FetchSourceActivityName              = "FetchSource"
	RunTerraformActivityName             = "RunTerraform"
	UploadLogActivityName                = "UploadLog"
	SyncTemplateActivityName             = "SyncTemplate"
	SealSourceTokenActivityName          = "SealSourceToken"
	SealRunCredentialsActivityName       = "SealRunCredentials" //nolint:gosec // an activity name, not a credential
	ReleaseRunKeyActivityName            = "ReleaseRunKey"
	CleanupWorkspaceActivityName         = "CleanupWorkspace"
	SealPlanKeyActivityName              = "SealPlanKey"
	UploadPlanActivityName               = "UploadPlan"
	DownloadPlanActivityName             = "DownloadPlan"
	FinishPlanActivityName               = "FinishPlan"
	BeginApplyActivityName               = "BeginApply"
	RecordAutoApprovedPlanActivityName   = "RecordAutoApprovedPlan"
	SyncMovedTemplatesActivityName       = "SyncMovedTemplates"
)

const (
	// DefaultTerraformTimeout bounds one Terraform command -- not one run. A
	// run issues several (init, workspace select, plan, apply), and each gets
	// the full budget.
	//
	// It is deliberately generous: an apply that creates a managed database or
	// a cluster legitimately runs for tens of minutes, and a run killed
	// mid-apply leaves state the next run has to reconcile. Deployments that
	// know their templates are shorter than this lower it with
	// OPENPLAN_TERRAFORM_TIMEOUT rather than living with a default that fails
	// honest work.
	DefaultTerraformTimeout = 45 * time.Minute

	// DefaultTemplatePollInterval is how often openplan asks GitHub whether a
	// template's branch moved: soon enough that a merge reads as published,
	// rare enough to cost GitHub one small request per repository.
	DefaultTemplatePollInterval = 5 * time.Minute

	// TerraformHeartbeatInterval is how often a running Terraform command
	// reports liveness, and TerraformHeartbeatTimeout is how long Temporal
	// waits for the next report before failing the activity.
	//
	// The pair is the only thing that makes a lost executor visible before the
	// full Terraform timeout expires.
	//
	// The slack between them is deliberately wide -- six intervals. Terraform
	// commands are not retried, so a heartbeat lost to a GC pause or a blip in
	// the Temporal frontend would kill a run in the middle of an apply, which
	// is far more expensive than noticing a dead executor two minutes later
	// instead of forty seconds later.
	TerraformHeartbeatInterval = 20 * time.Second
	TerraformHeartbeatTimeout  = 6 * TerraformHeartbeatInterval
)

// TemplateRunWorkflowInput starts one Terraform operation for one StackTemplate.
// The apply workflow takes the same input: it re-fetches the same commit and
// applies the plan saved under the same run.
type TemplateRunWorkflowInput struct {
	RunID           TemplateRunID
	TenantID        TenantID
	StackTemplateID StackTemplateID
	Operation       OperationType
	// SourceRef is the desired revision's source_ref, copied when the run
	// starts. What the run executes is ResolvedCommitSHA, because a ref can
	// move between planning and applying; FetchSource checks the ref out only
	// when the commit is empty.
	SourceRef string
	// ResolvedCommitSHA is the commit the desired revision resolved to, and the
	// exact source a run checks out.
	ResolvedCommitSHA string
	WorkspaceName     string
	RepoOwner         string
	RepoName          string
	RootPath          string
	ConfigJSON        json.RawMessage
	// AutoApprove makes an apply run apply straight away, with no approval:
	// its apply phase plans, then applies that plan in the same workspace.
	// Only an apply run takes it.
	AutoApprove bool
	// TerraformTimeout bounds each Terraform command this run issues. It is
	// stamped by the dispatcher from deployment configuration so the value a
	// run was started with stays visible in its workflow history; zero means
	// DefaultTerraformTimeout.
	TerraformTimeout time.Duration
}

// TerraformCommandFailedErrorType is the Temporal application error type a
// RunTerraform failure carries when the command printed an error of its own.
// Its detail is a TerraformCommandFailure.
const TerraformCommandFailedErrorType = "TerraformCommandFailed"

// TerraformCommandFailure is what a failed Terraform command said, kept apart
// from the workflow's wrapper around it so a run can lead with it (issue 522).
type TerraformCommandFailure struct {
	// Message is the command's errors, from its first on, redacted and capped.
	Message string
}

// TemplateRunStatusActivityInput asks the control plane to move a run along
// its lifecycle.
type TemplateRunStatusActivityInput struct {
	RunID           TemplateRunID
	TenantID        TenantID
	StackTemplateID StackTemplateID
	Operation       OperationType
	Status          TemplateRunStatus
	ErrorSummary    string
	// CommandError is what the failed Terraform command said, when the run
	// failed in one that printed an error; ErrorSummary still wraps it.
	CommandError string
	// FailedCommand is the command CommandError came from, set exactly when
	// CommandError is: the run names it rather than leaving its page to work
	// it out from the logs (#536).
	FailedCommand TerraformCommandType
	// Phase is the workflow execution the write belongs to: the one a running
	// write starts, and the one a failed write records when its workflow
	// failed before it could claim the run.
	Phase RunPhase
	// WorkflowID is the Temporal workflow making the write, recorded on the
	// execution the write starts or records.
	WorkflowID string
}

// TemplateRunStepActivityInput records the step a running run has started.
type TemplateRunStepActivityInput struct {
	RunID    TemplateRunID
	TenantID TenantID
	Step     TemplateRunStep
}

// TemplateRunEventActivityInput records something a running run did to its
// stack template.
type TemplateRunEventActivityInput struct {
	RunID           TemplateRunID
	TenantID        TenantID
	StackTemplateID StackTemplateID
	Operation       OperationType
	Event           TemplateRunEvent
	// Summary, when set, records what the run's apply did, on its apply
	// execution. Every apply and destroy carries it; a plan's destroyed
	// event, for a destroy with nothing to destroy, does not.
	Summary *PlanSummary
}

// PrepareWorkspaceActivityInput asks the executor to create a local run workspace.
type PrepareWorkspaceActivityInput struct {
	RunID    TemplateRunID
	TenantID TenantID
}

// PrepareWorkspaceActivityOutput identifies the prepared local run workspace.
type PrepareWorkspaceActivityOutput struct {
	WorkspacePath string
	// PublicKey is the run's sealing key. Its private half never leaves the
	// executor that prepared the workspace.
	PublicKey []byte
}

// RunKeyID names a run's key on the executor holding it.
func RunKeyID(tenantID TenantID, runID TemplateRunID) string {
	return string(tenantID) + "/" + string(runID)
}

// SealSourceTokenActivityInput asks the control plane for a repository token
// sealed to the run's key.
type SealSourceTokenActivityInput struct {
	RepoOwner string
	RepoName  string
	PublicKey []byte
}

// SealSourceTokenActivityOutput carries the sealed token, which is an empty
// string when none could be resolved. FetchHint explains why, for a fetch that
// then fails unauthenticated.
type SealSourceTokenActivityOutput struct {
	SealedToken []byte
	FetchHint   string
}

// SealRunCredentialsActivityInput asks the control plane for a StackTemplate's
// decrypted credentials sealed to the run's key.
type SealRunCredentialsActivityInput struct {
	TenantID        TenantID
	StackTemplateID StackTemplateID
	PublicKey       []byte
	// RunID, Phase and TokenLifetime are what a workload identity token is
	// minted for: the run and phase it names, and the command's budget it
	// must outlive. A seal recorded before workload identity has none of
	// them, and one that asks for a token is refused.
	RunID         TemplateRunID
	Phase         RunPhase
	TokenLifetime time.Duration
}

// SealRunCredentialsActivityOutput carries the sealed environment map.
type SealRunCredentialsActivityOutput struct {
	SealedEnvironment []byte
}

// ReleaseRunKeyActivityInput asks the executor to drop a finished run's key.
type ReleaseRunKeyActivityInput struct {
	TenantID TenantID
	RunID    TemplateRunID
}

// FetchSourceActivityInput asks the executor to clone a template source into a prepared run workspace.
type FetchSourceActivityInput struct {
	RunID         TemplateRunID
	TenantID      TenantID
	WorkspacePath string
	RepoOwner     string
	RepoName      string
	// SourceRef is the run's source ref, the revision's. It is only used
	// when ResolvedCommitSHA is absent, which is true solely for runs queued
	// before the commit was threaded through.
	SourceRef string
	// ResolvedCommitSHA is the exact commit to check out.
	ResolvedCommitSHA string
	RootPath          string
	// SealedToken is the repository token sealed to the run's key.
	SealedToken []byte
	FetchHint   string
}

// FetchSourceActivityOutput identifies the Terraform module directory within the cloned source.
type FetchSourceActivityOutput struct {
	TerraformPath string
}

// RunPhase is the phase of a run a Terraform command belongs to. An approved
// run has both, and both run init and workspace selection, so it keeps their
// logs apart.
type RunPhase string

const (
	RunPhasePlan  RunPhase = "plan"
	RunPhaseApply RunPhase = "apply"
)

// Valid reports whether the phase is one a run has.
func (phase RunPhase) Valid() bool {
	return phase == RunPhasePlan || phase == RunPhaseApply
}

// logNamePattern bounds what a run log may be called. The name is a file name
// on the executor, a segment of its object key and of the API path, so it is
// held to one lowercase path segment rather than to a list of known names.
var logNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// ValidLogName reports whether name can name a run log.
func ValidLogName(name string) bool {
	return logNamePattern.MatchString(name)
}

// RunLogName names the seq'th log a run phase wrote, counting from 1: plan-1,
// plan-2, apply-1. The name only has to be unique within the run and stable
// across retries, so it says nothing about the command: what wrote the log is
// recorded beside it, as its command and run phase. The workflow numbers its
// own commands, so a plan and the apply that follows it a day later never need
// to agree on a count, and a command run twice gets a log each time.
func RunLogName(phase RunPhase, seq int) (string, error) {
	if !phase.Valid() {
		return "", fmt.Errorf("unsupported run phase %q", phase)
	}
	if seq < 1 {
		return "", fmt.Errorf("log number %d, want 1 or more", seq)
	}
	return fmt.Sprintf("%s-%d", phase, seq), nil
}

// RunTerraformActivityInput asks the executor to run one Terraform subprocess command.
type RunTerraformActivityInput struct {
	RunID           TemplateRunID
	TenantID        TenantID
	StackTemplateID StackTemplateID
	WorkspacePath   string
	TerraformPath   string
	WorkspaceName   string
	Command         TerraformCommandType
	// LogName is the log Command spools to, named by the workflow
	// (RunLogName).
	LogName    string
	ConfigJSON json.RawMessage
	// SealedEnvironment is the run's credentials sealed to its key.
	SealedEnvironment []byte
	// Environment is the opened credentials, filled in on the executor. It is
	// excluded from JSON so it can never be written into workflow history.
	Environment map[string]string `json:"-"`
}

// UploadLogActivityInput asks the executor to upload the log RunTerraform
// spooled under LogName.
type UploadLogActivityInput struct {
	TenantID TenantID
	RunID    TemplateRunID
	LogName  string
}

// RunTerraformActivityOutput reports what a Terraform command left behind.
type RunTerraformActivityOutput struct {
	// HasChanges and Summary describe a plan or an apply: whether it would
	// change, or changed, anything, and what. Zero for every other command.
	HasChanges bool
	Summary    PlanSummary
}

// CleanupWorkspaceActivityInput asks the executor to delete a run's workspace
// before its session ends, and with DeletePlan also the run's saved plan.
type CleanupWorkspaceActivityInput struct {
	TenantID      TenantID
	RunID         TemplateRunID
	WorkspacePath string
	DeletePlan    bool
}

// SealPlanKeyActivityInput asks the control plane for the key a run's saved
// plan is encrypted with, sealed to the run's key on the executor now holding
// it. Create makes the key on the plan phase; the apply phase only reads it.
type SealPlanKeyActivityInput struct {
	TenantID  TenantID
	RunID     TemplateRunID
	PublicKey []byte
	Create    bool
}

// SealPlanKeyActivityOutput carries the sealed plan key.
type SealPlanKeyActivityOutput struct {
	SealedPlanKey []byte
}

// PlanArtifactActivityInput asks the executor to upload a run's saved plan
// from TerraformPath, or to download it back there.
type PlanArtifactActivityInput struct {
	TenantID      TenantID
	RunID         TemplateRunID
	TerraformPath string
	SealedPlanKey []byte
}

// PlanOutcome is what happens to a run once its plan has finished.
type PlanOutcome string

const (
	// PlanOutcomeNoChanges: nothing to apply, so the run completes.
	PlanOutcomeNoChanges PlanOutcome = "no_changes"
	// PlanOutcomeWaiting: the plan waits for someone to approve it.
	PlanOutcomeWaiting PlanOutcome = "waiting"
	// PlanOutcomePlanned: a plan run's plan had changes. A plan run only
	// plans, so the run completes with the changes recorded.
	PlanOutcomePlanned PlanOutcome = "planned"
)

// FinishPlanActivityInput records a finished plan and decides what follows.
type FinishPlanActivityInput struct {
	TenantID        TenantID
	RunID           TemplateRunID
	StackTemplateID StackTemplateID
	Operation       OperationType
	HasChanges      bool
	Summary         PlanSummary
}

// RecordAutoApprovedPlanActivityInput records what an auto-approved apply
// run's plan changes, before the apply phase applies it. Only a plan with
// changes is recorded, so there is no HasChanges.
type RecordAutoApprovedPlanActivityInput struct {
	TenantID TenantID
	RunID    TemplateRunID
	Summary  PlanSummary
}

// BeginApplyActivityInput claims a run for its apply phase: an approved run,
// or, with AutoApprove, a queued one that never had a plan to approve.
type BeginApplyActivityInput struct {
	TenantID    TenantID
	RunID       TemplateRunID
	AutoApprove bool
	// WorkflowID is the apply workflow claiming the run, recorded on the
	// apply execution the claim starts.
	WorkflowID string
}

// BeginApplyActivityOutput reports whether the claim won. It loses when the
// plan was discarded after it was approved and before its apply began.
type BeginApplyActivityOutput struct {
	Claimed bool
}

// TemplateSyncWorkflowInput starts template metadata sync for a public GitHub template.
type TemplateSyncWorkflowInput struct {
	SyncID   TemplateSyncID
	TenantID TenantID
	// TemplateID is the template the sync writes its revision into. The
	// API made it when the template was registered; the sync never creates
	// one, so a template deleted mid-sync stays deleted.
	TemplateID TemplateID
	RepoOwner  string
	RepoName   string
	SourceRef  string
	RootPath   string
}

// TemplateSyncActivityInput asks the control plane to sync one template source.
type TemplateSyncActivityInput struct {
	SyncID     TemplateSyncID
	TenantID   TenantID
	TemplateID TemplateID
	RepoOwner  string
	RepoName   string
	SourceRef  string
	RootPath   string
}

// InvalidTemplateErrorType is the Temporal application error type the sync
// activity fails with when no retry can make the sync succeed: its input, its
// repository or the template there is wrong. The error is non-retryable, and
// the workflow records its message as why the sync is invalid.
const InvalidTemplateErrorType = "InvalidTemplate"

// TemplateSyncActivityOutput reports the sync result for one template source.
type TemplateSyncActivityOutput struct {
	// Status and ErrorSummary are set only by releases from before an invalid
	// template was an InvalidTemplateErrorType error, which reported it here
	// with a nil error. The workflow still reads them, since such a result can
	// reach it from history or from an older replica.
	Status TemplateSyncState
	// Recorded is true when the activity's store call already completed the
	// sync with what it found, so the workflow writes no status for it. A
	// result from a release before this field reads false, and the workflow
	// completes that sync itself.
	Recorded           bool
	TemplateRevisionID TemplateRevisionID
	ResolvedCommitSHA  string
	ErrorSummary       string
}

// TemplateSyncStatusActivityInput asks the control plane to persist one sync status transition.
type TemplateSyncStatusActivityInput struct {
	SyncID             TemplateSyncID
	TenantID           TenantID
	Status             TemplateSyncState
	TemplateRevisionID TemplateRevisionID
	ResolvedCommitSHA  string
	ErrorSummary       string
	// ErrorCode is an invalid sync's common cause, when it has one.
	ErrorCode TemplateSyncErrorCode
}

// TemplateSyncStepActivityInput records the step a running sync has
// started.
type TemplateSyncStepActivityInput struct {
	SyncID   TemplateSyncID
	TenantID TenantID
	Step     TemplateSyncStep
}

// TemplateRunWorkflowState is what Temporal holds for one of a run's
// workflows: nothing, a workflow still running, or one that has closed.
type TemplateRunWorkflowState string

const (
	// TemplateRunWorkflowAbsent is a workflow Temporal has no record of: it
	// was never started, or Temporal's own store lost it.
	TemplateRunWorkflowAbsent  TemplateRunWorkflowState = "absent"
	TemplateRunWorkflowRunning TemplateRunWorkflowState = "running"
	TemplateRunWorkflowClosed  TemplateRunWorkflowState = "closed"
)

// TemplateRunWorkflow is Temporal's answer about one of the two workflows
// that can carry a run. It is read, never stored: an operator ending a run
// whose workflow is gone needs to know that it is gone, and what Temporal
// last knew of it.
type TemplateRunWorkflow struct {
	Phase      RunPhase
	WorkflowID string
	State      TemplateRunWorkflowState
	// CloseStatus is how a closed workflow ended, in Temporal's words
	// (completed, failed, terminated, timed_out, canceled). Empty unless State
	// is closed.
	CloseStatus string
}
