package workflows_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/temporal"

	"github.com/vishu42/openplan/internal/domain"
)

func syncInput() domain.TemplateSyncWorkflowInput {
	return domain.TemplateSyncWorkflowInput{
		SyncID:     "sync-1",
		TenantID:   "tenant-1",
		TemplateID: "template-1",
		RepoOwner:  "acme",
		RepoName:   "infrastructure",
		SourceRef:  "main",
		RootPath:   "network",
	}
}

// syncAnswers arranges what the sync activity reports.
func (h *harness) syncAnswers(output domain.TemplateSyncActivityOutput, err error) {
	h.env.OnActivity(domain.SyncTemplateActivityName, mock.Anything, mock.Anything).Return(output, err)
}

// invalidTemplate is the error the sync activity fails with when no retry
// can make the template valid.
func invalidTemplate(reason string) error {
	return temporal.NewNonRetryableApplicationError(reason, domain.InvalidTemplateErrorType, nil)
}

func TestSyncRecordsItsStepBeforeSyncing(t *testing.T) {
	// The order is the contract: a slow clone shows as syncing, not as the
	// step before it.
	h := newHarness(t)

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, []string{
		domain.RecordTemplateSyncStatusActivityName,
		domain.RecordTemplateSyncStepActivityName,
		domain.SyncTemplateActivityName,
	}, h.sequence(domain.RecordTemplateSyncStatusActivityName, domain.RecordTemplateSyncStepActivityName, domain.SyncTemplateActivityName))
	assert.Equal(t, []domain.TemplateSyncStepActivityInput{{SyncID: "sync-1", TenantID: "tenant-1", Step: domain.TemplateSyncStepSyncing}},
		inputsOf[domain.TemplateSyncStepActivityInput](h, domain.RecordTemplateSyncStepActivityName))
}

func TestSyncClonesTheRepositoryItWasAskedFor(t *testing.T) {
	h := newHarness(t)

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateSyncActivityInput{{
		SyncID: "sync-1", TenantID: "tenant-1", TemplateID: "template-1",
		RepoOwner: "acme", RepoName: "infrastructure", SourceRef: "main", RootPath: "network",
	}}, inputsOf[domain.TemplateSyncActivityInput](h, domain.SyncTemplateActivityName))
}

func TestSyncWhoseActivityRecordedItsOutcomeWritesNoFurtherStatus(t *testing.T) {
	// The activity completed the sync in the transaction that stored its
	// revision; a second write could only contradict it.
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{Recorded: true, TemplateRevisionID: "revision-1"}, nil)

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateSyncStatusActivityInput{
		{SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateRunning},
	}, h.syncStatuses())
}

func TestSyncWhoseActivityRecordedNothingCompletesWithTheRevisionItProduced(t *testing.T) {
	// An activity from a release before Recorded existed reports no status
	// and records nothing: the workflow completes the sync itself.
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{
		TemplateRevisionID: "revision-1", ResolvedCommitSHA: "0123456789abcdef0123456789abcdef01234567",
	}, nil)

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateSyncStatusActivityInput{
		{SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateRunning},
		{
			SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateCompleted,
			TemplateRevisionID: "revision-1", ResolvedCommitSHA: "0123456789abcdef0123456789abcdef01234567",
		},
	}, h.syncStatuses())
}

func TestSyncOfAnInvalidTemplateRecordsWhyAndSucceeds(t *testing.T) {
	// An invalid template is an outcome, not a failure of the workflow: a
	// typo in a root path must not read as an outage on Temporal's side.
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{}, invalidTemplate(`root path "network": directory does not exist`))

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateSyncStatusActivityInput{
		{SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateRunning},
		{SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateInvalid, ErrorSummary: `root path "network": directory does not exist`},
	}, h.syncStatuses())
}

func TestSyncOfAnInvalidTemplateRecordsTheCodeItsErrorCarries(t *testing.T) {
	// The activity names a common cause in the error's details, for clients
	// to word (#455).
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{}, temporal.NewNonRetryableApplicationError(
		`root path "network": directory does not exist`, domain.InvalidTemplateErrorType, nil, domain.TemplateSyncRootPathNotFound))

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateInvalid,
		ErrorSummary: `root path "network": directory does not exist`, ErrorCode: domain.TemplateSyncRootPathNotFound,
	}, h.syncStatusWrite(domain.TemplateSyncStateInvalid))
}

func TestSyncWhoseActivityFromAnEarlierReleaseReportedItInvalidRecordsWhyAndSucceeds(t *testing.T) {
	// A release before invalid templates were errors reported them in its
	// result, and that result can reach this workflow from history or from an
	// older replica.
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{
		Status: domain.TemplateSyncStateInvalid, ErrorSummary: "no Terraform files under network",
	}, nil)

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: "tenant-1", Status: domain.TemplateSyncStateInvalid, ErrorSummary: "no Terraform files under network",
	}, h.syncStatusWrite(domain.TemplateSyncStateInvalid))
}

func TestSyncWhoseActivityFailsIsMarkedFailedWithTheReason(t *testing.T) {
	// The reason is the activity's own message: Temporal's framing of it,
	// which names the worker's host, is no business of the reader's.
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{}, errors.New("persist synced template revision: connection refused"))

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.ErrorContains(t, err, "connection refused")
	failed := h.syncStatusWrite(domain.TemplateSyncStateFailed)
	assert.Equal(t, "persist synced template revision: connection refused", failed.ErrorSummary)
}

func TestSyncRetriesATransientFailureUpToFourAttempts(t *testing.T) {
	// A clone can fail on a network blip or a rate limit; syncRetryPolicy
	// retries it, waiting on the test environment's clock.
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{}, temporal.NewApplicationError("connection reset", "Transient"))

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.Error(t, err)
	assert.Equal(t, 4, h.attempts(domain.SyncTemplateActivityName))
}

func TestSyncDoesNotRetryAnInvalidTemplate(t *testing.T) {
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{}, invalidTemplate("no Terraform files"))

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.NoError(t, err)
	assert.Equal(t, 1, h.attempts(domain.SyncTemplateActivityName))
}

func TestSyncThatCannotMarkItselfRunningFailsWithoutSyncing(t *testing.T) {
	h := newHarness(t)
	h.env.OnActivity(domain.RecordTemplateSyncStatusActivityName, mock.Anything, mock.Anything).Return(
		temporal.NewNonRetryableApplicationError("database unavailable", "Unavailable", nil))

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.ErrorContains(t, err, "database unavailable")
	assert.Zero(t, h.attempts(domain.SyncTemplateActivityName))
}

// failSyncStatusWrite fails recording state.
func failSyncStatusWrite(state domain.TemplateSyncState, err error) func(context.Context, domain.TemplateSyncStatusActivityInput) error {
	return func(_ context.Context, input domain.TemplateSyncStatusActivityInput) error {
		if input.Status == state {
			return err
		}
		return nil
	}
}

func TestSyncWhoseOutcomeCannotBeRecordedFailsAndIsMarkedFailed(t *testing.T) {
	// A swallowed write would leave the sync running for good while the
	// workflow reported success.
	h := newHarness(t)
	h.syncAnswers(domain.TemplateSyncActivityOutput{TemplateRevisionID: "revision-1"}, nil)
	h.env.OnActivity(domain.RecordTemplateSyncStatusActivityName, mock.Anything, mock.Anything).Return(
		failSyncStatusWrite(domain.TemplateSyncStateCompleted, temporal.NewNonRetryableApplicationError("database unavailable", "Unavailable", nil)))

	err := h.run(domain.TemplateSyncWorkflowName, syncInput())

	require.ErrorContains(t, err, "database unavailable")
	assert.Contains(t, h.syncStatusWrite(domain.TemplateSyncStateFailed).ErrorSummary, "database unavailable")
}
