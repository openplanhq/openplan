package workflows

import (
	"errors"
	"time"

	"github.com/vishu42/openplan/internal/domain"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// syncRetryPolicy is the retry policy for template-sync activities. A clone
// can fail on a network blip or a GitHub rate limit, and the store on an
// outage, so those are retried. A template no retry can make valid fails
// with an error that says so itself, a non-retryable
// domain.InvalidTemplateErrorType, so this policy names no error types.
var syncRetryPolicy = &temporal.RetryPolicy{
	InitialInterval:    30 * time.Second,
	BackoffCoefficient: 2.0,
	MaximumInterval:    5 * time.Minute,
	MaximumAttempts:    4,
}

// TemplateSyncWorkflow syncs a template: it clones and parses the template as
// the sync's one step, and its status is lifecycle's.
func TemplateSyncWorkflow(ctx workflow.Context, input domain.TemplateSyncWorkflowInput) error {
	r := newTemplateSync(ctx, input)
	return r.lifecycle(r.sync)
}

// templateSync is one template sync, as the workflow carries it out. It
// holds the control-queue context and the sync's input, and it is the sync's
// Recorder. Its status is written only by lifecycle.
//
// A sync has no executor session: it clones and parses a repository but runs
// none of its code, so all of its work, the step included, schedules on the
// control plane, on r.ctx.
type templateSync struct {
	ctx   workflow.Context
	input domain.TemplateSyncWorkflowInput
}

// newTemplateSync sets the options for every activity the sync schedules.
func newTemplateSync(ctx workflow.Context, input domain.TemplateSyncWorkflowInput) *templateSync {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue:           domain.ControlTaskQueue,
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         syncRetryPolicy,
	})
	return &templateSync{ctx: ctx, input: input}
}

// sync clones the sync's repository at its ref and parses the
// template it holds, as the sync's one step.
func (r *templateSync) sync() (domain.TemplateSyncActivityOutput, error) {
	var synced domain.TemplateSyncActivityOutput
	err := ExecuteStep(r.ctx, r, domain.TemplateSyncStepSyncing, domain.SyncTemplateActivityName, domain.TemplateSyncActivityInput{
		SyncID:     r.input.SyncID,
		TenantID:   r.input.TenantID,
		TemplateID: r.input.TemplateID,
		RepoOwner:  r.input.RepoOwner,
		RepoName:   r.input.RepoName,
		SourceRef:  r.input.SourceRef,
		RootPath:   r.input.RootPath,
	}).Get(r.ctx, &synced)
	return synced, err
}

// Record records the step the sync is starting.
func (r *templateSync) Record(step domain.TemplateSyncStep) error {
	return execute(r.ctx, domain.RecordTemplateSyncStepActivityName, domain.TemplateSyncStepActivityInput{
		SyncID:   r.input.SyncID,
		TenantID: r.input.TenantID,
		Step:     step,
	}, nil)
}

// lifecycle carries a sync through its status. It marks the sync
// running, runs work, and records what work found unless work's activity
// recorded it already: why the template is invalid, with its code, or the
// revision a completed sync produced. A sync that reports no status of its
// own completed.
//
// An invalid template is the sync's outcome, so the workflow succeeds: a
// typo in a root path is not an outage. Any other error, including one
// writing that outcome, marks the sync failed before lifecycle returns it, as
// recordFailure says.
func (r *templateSync) lifecycle(work func() (domain.TemplateSyncActivityOutput, error)) (err error) {
	setStatus := func(status domain.TemplateSyncStatusActivityInput) error {
		status.SyncID = r.input.SyncID
		status.TenantID = r.input.TenantID
		return execute(r.ctx, domain.RecordTemplateSyncStatusActivityName, status, nil)
	}
	defer func() {
		err = recordFailure(err, func() error {
			return setStatus(domain.TemplateSyncStatusActivityInput{
				Status:       domain.TemplateSyncStateFailed,
				ErrorSummary: failureReason(err),
			})
		})
	}()

	if err := setStatus(domain.TemplateSyncStatusActivityInput{
		Status: domain.TemplateSyncStateRunning,
	}); err != nil {
		return err
	}
	synced, err := work()
	var invalid *temporal.ApplicationError
	if errors.As(err, &invalid) && invalid.Type() == domain.InvalidTemplateErrorType {
		return setStatus(domain.TemplateSyncStatusActivityInput{
			Status:       domain.TemplateSyncStateInvalid,
			ErrorSummary: invalid.Message(),
			ErrorCode:    invalidCode(invalid),
		})
	}
	if err != nil {
		return err
	}
	// The sync activity's store call completed the sync in the transaction
	// that recorded its revision. The decision rides on the activity's result,
	// which is in the history, so it replays, and it holds whichever release
	// ran the activity: one from before records no sync and says so.
	if synced.Recorded {
		return nil
	}
	// A result from an earlier release: one that reported an invalid
	// template in its status rather than as an error, or one from before
	// Recorded, whose sync the workflow completes.
	status := synced.Status
	if status == "" {
		status = domain.TemplateSyncStateCompleted
	}
	return setStatus(domain.TemplateSyncStatusActivityInput{
		Status:             status,
		TemplateRevisionID: synced.TemplateRevisionID,
		ResolvedCommitSHA:  synced.ResolvedCommitSHA,
		ErrorSummary:       synced.ErrorSummary,
	})
}

// invalidCode is the common cause the sync activity gave an invalid template,
// or none: an error from a release before codes carries no details.
func invalidCode(invalid *temporal.ApplicationError) domain.TemplateSyncErrorCode {
	var code domain.TemplateSyncErrorCode
	if !invalid.HasDetails() || invalid.Details(&code) != nil {
		return ""
	}
	return code
}

// failureReason is what the sync's readers are told failed it: the failed
// activity's own message, without Temporal's framing of it (the activity's
// name and event IDs, the worker's identity) or the causes Temporal records
// under it. Those causes are for Temporal, which looks for context.Canceled
// among them; the sync activity's is its message as first written, before
// the activity made it fit to show, naming the api's temporary clone (#889).
func failureReason(err error) string {
	if activityErr, ok := errors.AsType[*temporal.ActivityError](err); ok {
		if failure, ok := activityErr.Unwrap().(interface{ Message() string }); ok {
			return failure.Message()
		}
	}
	return err.Error()
}
