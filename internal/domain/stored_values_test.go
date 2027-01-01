package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/domain"
)

// These values are written to Postgres rows, and several to columns whose
// check constraints list them, so their spelling is a contract with every row
// already stored: a respelled constant reads old rows as unknown. Each
// expected value is the literal the migrations and existing rows hold.

func TestStoredSpelling_StackTemplateLifecycle(t *testing.T) {
	cases := map[domain.StackTemplateLifecycle]string{
		domain.StackTemplateActive:     "active",
		domain.StackTemplateDestroying: "destroying",
		domain.StackTemplateDestroyed:  "destroyed",
		domain.StackTemplateFailed:     "failed",
		domain.StackTemplateOrphaned:   "orphaned",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TemplateRunStatus(t *testing.T) {
	cases := map[domain.TemplateRunStatus]string{
		domain.TemplateRunQueued:          "queued",
		domain.TemplateRunRunning:         "running",
		domain.TemplateRunWaitingApproval: "waiting_approval",
		domain.TemplateRunApproved:        "approved",
		domain.TemplateRunCompleted:       "completed",
		domain.TemplateRunFailed:          "failed",
		domain.TemplateRunCanceled:        "canceled",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TemplateRunStep(t *testing.T) {
	cases := map[domain.TemplateRunStep]string{
		domain.TemplateRunStepWaitingForExecutor: "waiting_for_executor",
		domain.TemplateRunStepPreparingWorkspace: "preparing_workspace",
		domain.TemplateRunStepFetchingSource:     "fetching_source",
		domain.TemplateRunStepRestoringPlan:      "restoring_plan",
		domain.TemplateRunStepInitializing:       "initializing",
		domain.TemplateRunStepSelectingWorkspace: "selecting_workspace",
		domain.TemplateRunStepPlanning:           "planning",
		domain.TemplateRunStepSavingPlan:         "saving_plan",
		domain.TemplateRunStepApplying:           "applying",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TemplateRunExecutionStatus(t *testing.T) {
	cases := map[domain.TemplateRunExecutionStatus]string{
		domain.TemplateRunExecutionRunning:   "running",
		domain.TemplateRunExecutionSucceeded: "succeeded",
		domain.TemplateRunExecutionFailed:    "failed",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_OperationType(t *testing.T) {
	cases := map[domain.OperationType]string{
		domain.OperationPlan:    "plan",
		domain.OperationApply:   "apply",
		domain.OperationDestroy: "destroy",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_RunPhase(t *testing.T) {
	cases := map[domain.RunPhase]string{
		domain.RunPhasePlan:  "plan",
		domain.RunPhaseApply: "apply",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TerraformCommandType(t *testing.T) {
	cases := map[domain.TerraformCommandType]string{
		domain.TerraformCommandInit:             "init",
		domain.TerraformCommandSelectWorkspace:  "select_workspace",
		domain.TerraformCommandPlan:             "plan",
		domain.TerraformCommandPlanDestroy:      "plan_destroy",
		domain.TerraformCommandApply:            "apply",
		domain.TerraformCommandDestroy:          "destroy",
		domain.TerraformCommandApplyAutoApprove: "apply_auto_approve",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TemplateRunLogState(t *testing.T) {
	cases := map[domain.TemplateRunLogState]string{
		domain.TemplateRunLogLive:     "live",
		domain.TemplateRunLogComplete: "complete",
		domain.TemplateRunLogLost:     "lost",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TemplateRunLogLostReason(t *testing.T) {
	cases := map[domain.TemplateRunLogLostReason]string{
		domain.LogLostUploadFailed:  "upload_failed",
		domain.LogLostExecutorGone:  "executor_gone",
		domain.LogLostRunTerminated: "run_terminated",
		domain.LogLostRecordFailed:  "record_failed",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_PlanChangeAction(t *testing.T) {
	cases := map[domain.PlanChangeAction]string{
		domain.PlanChangeCreate:  "create",
		domain.PlanChangeUpdate:  "update",
		domain.PlanChangeReplace: "replace",
		domain.PlanChangeDestroy: "destroy",
		domain.PlanChangeForget:  "forget",
		domain.PlanChangeImport:  "import",
		domain.PlanChangeMove:    "move",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_PlanChangesState(t *testing.T) {
	cases := map[domain.PlanChangesState]string{
		domain.PlanChangesComplete:    "complete",
		domain.PlanChangesTruncated:   "truncated",
		domain.PlanChangesUnavailable: "unavailable",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TemplateSyncState(t *testing.T) {
	cases := map[domain.TemplateSyncState]string{
		domain.TemplateSyncStatePending:   "pending",
		domain.TemplateSyncStateRunning:   "running",
		domain.TemplateSyncStateCompleted: "completed",
		domain.TemplateSyncStateInvalid:   "invalid",
		domain.TemplateSyncStateFailed:    "failed",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_TemplateSyncStep(t *testing.T) {
	assert.Equal(t, "syncing", string(domain.TemplateSyncStepSyncing))
}

func TestStoredSpelling_TemplateRevisionStatus(t *testing.T) {
	cases := map[domain.TemplateRevisionStatus]string{
		domain.TemplateRevisionPendingValidation: "pending_validation",
		domain.TemplateRevisionValidating:        "validating",
		domain.TemplateRevisionActive:            "active",
		domain.TemplateRevisionInvalid:           "invalid",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_StackStatus(t *testing.T) {
	assert.Equal(t, "ready", string(domain.StackStatusReady))
}

func TestStoredSpelling_CredentialScope(t *testing.T) {
	cases := map[domain.CredentialScope]string{
		domain.CredentialScopeStack:         "stack",
		domain.CredentialScopeStackTemplate: "stack_template",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_AuditActionAndOutcome(t *testing.T) {
	cases := map[string]string{
		string(domain.AuditActionGrant):               "grant",
		string(domain.AuditActionRevoke):              "revoke",
		string(domain.AuditActionFailedAccessAttempt): "failed_access_attempt",
		string(domain.AuditActionApprovalGranted):     "approval_granted",
		string(domain.AuditActionApprovalRejected):    "approval_rejected",
		string(domain.AuditActionRunDiscarded):        "run_discarded",
		string(domain.AuditActionStackDeleted):        "stack_deleted",
		string(domain.AuditOutcomeSuccess):            "success",
		string(domain.AuditOutcomeFailure):            "failure",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, value)
	}
}

func TestStoredSpelling_AuditOperation(t *testing.T) {
	// The type's doc says these are stored so that renaming a use case does
	// not change them.
	cases := map[domain.AuditOperation]string{
		domain.AuditOperationRegisterTemplate:            "register_template",
		domain.AuditOperationStartTemplateSync:           "start_template_sync",
		domain.AuditOperationChangeTemplateRef:           "change_template_ref",
		domain.AuditOperationDeleteTemplate:              "delete_template",
		domain.AuditOperationCreateStack:                 "create_stack",
		domain.AuditOperationUpdateStack:                 "update_stack",
		domain.AuditOperationDeleteStack:                 "delete_stack",
		domain.AuditOperationAssignPlatformRole:          "assign_platform_role",
		domain.AuditOperationRevokePlatformRole:          "revoke_platform_role",
		domain.AuditOperationAddTemplateToStack:          "add_template_to_stack",
		domain.AuditOperationAssignStackRole:             "assign_stack_role",
		domain.AuditOperationRevokeStackRole:             "revoke_stack_role",
		domain.AuditOperationCreateCredential:            "create_credential",
		domain.AuditOperationDeleteCredential:            "delete_credential",
		domain.AuditOperationStartTemplateRun:            "start_template_run",
		domain.AuditOperationUpdateStackTemplateConfig:   "update_stack_template_config",
		domain.AuditOperationChangeStackTemplateRevision: "change_stack_template_revision",
		domain.AuditOperationApproveRun:                  "approve_run",
		domain.AuditOperationDiscardRun:                  "discard_run",
		domain.AuditOperationEndRun:                      "end_run",
		domain.AuditOperationStartAWSConnection:          "start_aws_connection",
		domain.AuditOperationConfirmAWSConnection:        "confirm_aws_connection",
		domain.AuditOperationDisconnectAWS:               "disconnect_aws",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}

func TestStoredSpelling_AuditActor(t *testing.T) {
	assert.Equal(t, "system:make-admin", domain.AuditActorMakeAdmin)
	assert.Equal(t, "system:first-admins", domain.AuditActorFirstAdmins)
}

func TestStoredSpelling_AuditReason(t *testing.T) {
	cases := map[domain.AuditReason]string{
		domain.AuditReasonForbidden:        "forbidden",
		domain.AuditReasonNotFound:         "not_found",
		domain.AuditReasonLastOwner:        "last_owner",
		domain.AuditReasonLastAdmin:        "last_admin",
		domain.AuditReasonRunNotApprovable: "run_not_approvable",
		domain.AuditReasonPlanStale:        "plan_stale",
	}
	for value, stored := range cases {
		assert.Equal(t, stored, string(value))
	}
}
