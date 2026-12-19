package postgres

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/planbundle"
)

// CreatePlanKey returns the key the run's saved plan is encrypted with, making
// one on first use. The key is stored encrypted with the control plane's
// credential cipher; only the control plane can read it back.
//
// Making it is idempotent under concurrency: the update only fills an empty
// column, and whichever writer lost reads back the winner's key.
func (store *Store) CreatePlanKey(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]byte, error) {
	if key, err := store.PlanKey(ctx, tenantID, runID); err == nil {
		return key, nil
	} else if !errors.Is(err, errNoPlanKey) {
		return nil, err
	}

	key, err := planbundle.NewKey()
	if err != nil {
		return nil, err
	}
	encrypted, err := store.Encrypt(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		return nil, fmt.Errorf("encrypt plan key: %w", err)
	}
	commandTag, err := store.pool.Exec(ctx, `
		update template_runs
		set plan_artifact_dek = $1
		where tenant_id = $2
			and id = $3
			and plan_artifact_dek is null
			and status not in ('completed', 'failed', 'canceled')
	`, encrypted, tenantID, runID)
	if err != nil {
		return nil, fmt.Errorf("store plan key: %w", err)
	}
	if commandTag.RowsAffected() == 0 {
		return store.PlanKey(ctx, tenantID, runID)
	}
	return key, nil
}

// errNoPlanKey is a run without a plan key: none was made yet, or the run is
// terminal and its key was dropped.
var errNoPlanKey = errors.New("run has no plan key")

// PlanKey returns the run's plan key.
func (store *Store) PlanKey(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]byte, error) {
	var encrypted *string
	err := store.pool.QueryRow(ctx, `
		select plan_artifact_dek from template_runs where tenant_id = $1 and id = $2
	`, tenantID, runID).Scan(&encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, app.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read plan key: %w", err)
	}
	if encrypted == nil {
		return nil, errNoPlanKey
	}
	encoded, err := store.Decrypt(*encrypted)
	if err != nil {
		return nil, fmt.Errorf("decrypt plan key: %w", err)
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode plan key: %w", err)
	}
	return key, nil
}

// FinishTemplatePlan records a finished plan and decides what follows it, in
// one transaction with the run row locked:
//
//   - No changes: the run's snapshot is what is live already, so it becomes
//     the stack template's last applied state, and the run completes. That
//     holds for a plan run too: nothing was applied, but nothing needed to
//     be. (A destroy with nothing left to destroy completes the same way; the
//     workflow records the `destroyed` event for it, which is what moves the
//     template's lifecycle.)
//   - Changes on a plan run: the counts are stored and the run completes. A
//     plan run saved no plan, so there is nothing to approve.
//   - Changes on an apply or destroy run: the counts are stored and the run
//     waits for approval as the template's pending plan.
//
// Either way a plan with changes stores its resource changes with its counts;
// nil changes records them as unavailable.
//
// Finishing the same plan again is this write retried after its
// acknowledgement was lost: it answers the same and leaves the same rows,
// down to when the plan became pending or the run went live.
func (store *Store) FinishTemplatePlan(ctx context.Context, input domain.FinishPlanActivityInput, changes *domain.PlanChanges) (domain.PlanOutcome, error) {
	var outcome domain.PlanOutcome
	err := store.withTx(ctx, "finish plan", func(tx pgx.Tx) error {
		var err error
		outcome, err = finishPlan(ctx, tx, input, changes)
		return err
	})
	if err != nil {
		return "", err
	}
	return outcome, nil
}

// finishPlan is FinishTemplatePlan's work, inside its transaction.
func finishPlan(ctx context.Context, tx pgx.Tx, input domain.FinishPlanActivityInput, changes *domain.PlanChanges) (domain.PlanOutcome, error) {
	var outcome domain.PlanOutcome
	var status domain.TemplateRunStatus
	err := tx.QueryRow(ctx, `
		select status
		from template_runs
		where tenant_id = $1 and id = $2 and stack_template_id = $3 and operation = $4
		for update
	`, input.TenantID, input.RunID, input.StackTemplateID, input.Operation).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read finished plan run: %w", err)
	}

	switch {
	case !input.HasChanges:
		if input.Operation != domain.OperationDestroy {
			if _, err := tx.Exec(ctx, `
				update stack_templates
				set `+setLastApplied+`
				from template_runs
				where template_runs.tenant_id = $1
					and template_runs.id = $2
					and stack_templates.tenant_id = template_runs.tenant_id
					and stack_templates.id = template_runs.stack_template_id
			`, input.TenantID, input.RunID); err != nil {
				return "", fmt.Errorf("record plan without changes as applied: %w", err)
			}
		}
		outcome = domain.PlanOutcomeNoChanges
	case input.Operation == domain.OperationPlan:
		if err := recordPlanCounts(ctx, tx, input.TenantID, input.RunID, input.Summary); err != nil {
			return "", err
		}
		if err := recordPlanChanges(ctx, tx, input.TenantID, input.RunID, changes); err != nil {
			return "", err
		}
		outcome = domain.PlanOutcomePlanned
	default:
		outcome = domain.PlanOutcomeWaiting
		if _, err := tx.Exec(ctx, `
			update template_runs set status = $1 where tenant_id = $2 and id = $3
		`, domain.TemplateRunWaitingApproval, input.TenantID, input.RunID); err != nil {
			return "", fmt.Errorf("record plan with changes: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			update stack_templates
			set
				pending_plan_run_id = template_runs.id,
				pending_plan_at = case when stack_templates.pending_plan_run_id = template_runs.id
					then stack_templates.pending_plan_at else now() end
			from template_runs
			where template_runs.tenant_id = $1
				and template_runs.id = $2
				and stack_templates.tenant_id = template_runs.tenant_id
				and stack_templates.id = template_runs.stack_template_id
		`, input.TenantID, input.RunID); err != nil {
			return "", fmt.Errorf("record pending plan: %w", err)
		}
		if err := recordPlanCounts(ctx, tx, input.TenantID, input.RunID, input.Summary); err != nil {
			return "", err
		}
		if err := recordPlanChanges(ctx, tx, input.TenantID, input.RunID, changes); err != nil {
			return "", err
		}
		// The plan is done, and nothing runs while the run waits for a
		// person, so its execution ends here. A run already waiting is this
		// write retried, and its plan already ended. A retry that finds the
		// run approved, or claimed by its apply, fails and rolls back the
		// writes above: the run is past waiting, and a running apply is not
		// the plan's to end.
		ended, err := finishRunningExecution(ctx, tx, input.TenantID, input.RunID, domain.RunPhasePlan, domain.TemplateRunExecutionSucceeded, executionFailure{})
		if err != nil {
			return "", err
		}
		if !ended && status != domain.TemplateRunWaitingApproval {
			return "", fmt.Errorf("finish plan: run %s has no running plan execution", input.RunID)
		}
	}

	return outcome, nil
}

// RecordAutoApprovedPlan records what an auto-approved apply run's plan
// changes, once its apply phase has planned and before it applies that plan:
// the plan's counts on the run's running apply execution, where the applied
// event later puts what the apply did, and its resource changes, as
// FinishTemplatePlan records a plan's. Nil changes records them as
// unavailable. Only a running auto-approved run takes it, and a retry
// records the same again.
func (store *Store) RecordAutoApprovedPlan(ctx context.Context, input domain.RecordAutoApprovedPlanActivityInput, changes *domain.PlanChanges) error {
	return store.withTx(ctx, "record auto-approved plan", func(tx pgx.Tx) error {
		var runID domain.TemplateRunID
		err := tx.QueryRow(ctx, `
			select id
			from template_runs
			where tenant_id = $1 and id = $2 and status = $3 and auto_approve
			for update
		`, input.TenantID, input.RunID, domain.TemplateRunRunning).Scan(&runID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read auto-approved run: %w", err)
		}
		if err := recordRunningCounts(ctx, tx, input.TenantID, input.RunID, input.Summary); err != nil {
			return err
		}
		return recordPlanChanges(ctx, tx, input.TenantID, input.RunID, changes)
	})
}

// BeginTemplateApply claims a run for its apply phase by moving it to running:
// from approved, or, for an auto-approved apply run that never had a plan to
// approve, from queued. The claim starts the run's apply execution as
// workflowID. Losing the claim means the plan was discarded first; the
// conditional update is what makes that race safe, because
// discardTemplateRun makes the same kind of update from the other side.
//
// A run already running is this claim retried after its acknowledgement was
// lost. Nothing else moves an approved or auto-approved run to running, and
// the plan workflow of an approved run has already ended, so it reports the
// claim rather than a lost race, and finds its apply execution already there.
func (store *Store) BeginTemplateApply(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, autoApprove bool, workflowID string) (bool, error) {
	from := domain.TemplateRunApproved
	if autoApprove {
		from = domain.TemplateRunQueued
	}
	var claimed bool
	err := store.withTx(ctx, "claim run for apply", func(tx pgx.Tx) error {
		commandTag, err := tx.Exec(ctx, `
			update template_runs
			set status = $1
			where tenant_id = $2 and id = $3 and status in ($4, $1) and auto_approve = $5
		`, domain.TemplateRunRunning, tenantID, runID, from, autoApprove)
		if err != nil {
			return fmt.Errorf("claim run for apply: %w", err)
		}
		claimed = commandTag.RowsAffected() == 1
		if !claimed {
			return nil
		}
		_, err = insertWorkflowExecution(ctx, tx, tenantID, runID, domain.RunPhaseApply, workflowID, domain.TemplateRunExecutionRunning, executionFailure{})
		return err
	})
	return claimed && err == nil, err
}

// discardTemplateRun discards a run whose plan is waiting for approval, or
// approved but not yet claimed by its apply, ending it canceled. Neither has a
// workflow running: the plan workflow ended when the plan did, and the apply
// workflow has not begun. It reports whether it discarded; false means the run
// has no plan left to discard.
func discardTemplateRun(ctx context.Context, exec pgxExecutor, discard domain.TemplateRunDiscard) (bool, error) {
	commandTag, err := exec.Exec(ctx, `
		update template_runs
		set
			status = $1,
			cancellation_requested_by = $2,
			cancellation_reason = $3,
			cancellation_requested_at = $4,
			completed_at = coalesce(completed_at, now())
		where tenant_id = $5
			and id = $6
			and status in ($7, $8)
	`,
		domain.TemplateRunCanceled,
		discard.RequestedBy,
		discard.Reason,
		discard.RequestedAt,
		discard.TenantID,
		discard.RunID,
		domain.TemplateRunWaitingApproval,
		domain.TemplateRunApproved,
	)
	if err != nil {
		return false, fmt.Errorf("discard run: %w", err)
	}
	if commandTag.RowsAffected() == 0 {
		return false, nil
	}
	if err := releaseRunPlan(ctx, exec, discard.TenantID, discard.RunID); err != nil {
		return false, err
	}
	return true, nil
}

// endTemplateRun ends a queued or running run by hand, as failed, for an
// operator whose run has no workflow left to end it. It is the one write a
// workflow's own failure makes (RecordTemplateRunStatus with failed), made
// from outside the workflow: the running execution and its step end failed
// with the summary, whatever phase they are, or a run no workflow ever
// claimed gets a failed execution of the phase that should have carried it;
// its live logs are lost, the run terminated under them; the run's saved
// plan is released; a destroy that had begun destroying leaves its stack
// template failed. Who ended it and when go in the same columns a discard
// writes.
//
// It reports whether it ended the run; false means the run is not queued or
// running, so it is someone else's to end (discard) or already over. The
// caller checked Temporal first; this write cannot, so it locks the row and
// trusts the caller's answer.
func endTemplateRun(ctx context.Context, exec pgxExecutor, end domain.TemplateRunEnd) (bool, error) {
	var (
		status          domain.TemplateRunStatus
		operation       domain.OperationType
		stackTemplateID domain.StackTemplateID
		autoApprove     bool
	)
	err := exec.QueryRow(ctx, `
		select status, operation, stack_template_id, auto_approve
		from template_runs
		where tenant_id = $1 and id = $2
		for update
	`, end.TenantID, end.RunID).Scan(&status, &operation, &stackTemplateID, &autoApprove)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read run to end: %w", err)
	}
	if status != domain.TemplateRunQueued && status != domain.TemplateRunRunning {
		return false, nil
	}

	var runningPhase domain.RunPhase
	err = exec.QueryRow(ctx, `
		select phase from template_run_workflow_executions
		where tenant_id = $1 and run_id = $2 and status = 'running'
	`, end.TenantID, end.RunID).Scan(&runningPhase)
	switch {
	case err == nil:
		if _, err := finishRunningExecution(ctx, exec, end.TenantID, end.RunID, runningPhase, domain.TemplateRunExecutionFailed, executionFailure{summary: end.Summary}); err != nil {
			return false, err
		}
	case errors.Is(err, pgx.ErrNoRows):
		// Only the plan workflow carries a run from queued, except an
		// auto-approved apply, which the apply workflow claims directly.
		phase := domain.RunPhasePlan
		if autoApprove {
			phase = domain.RunPhaseApply
		}
		if _, err := insertWorkflowExecution(ctx, exec, end.TenantID, end.RunID, phase, end.WorkflowID, domain.TemplateRunExecutionFailed, executionFailure{summary: end.Summary}); err != nil {
			return false, err
		}
	default:
		return false, fmt.Errorf("read running workflow execution: %w", err)
	}

	if _, err := exec.Exec(ctx, `
		update template_runs
		set
			status = $1,
			cancellation_requested_by = $2,
			cancellation_reason = $3,
			cancellation_requested_at = $4,
			completed_at = coalesce(completed_at, now())
		where tenant_id = $5 and id = $6
	`, domain.TemplateRunFailed, end.EndedBy, end.Reason, end.EndedAt, end.TenantID, end.RunID); err != nil {
		return false, fmt.Errorf("end run: %w", err)
	}
	// The workflow that would have recorded these logs is gone, so they were
	// cut off. Left live, the failed run would have them read as a final
	// record that failed, which needs a workflow that ran to the end.
	if _, err := exec.Exec(ctx, `
		update template_run_logs
		set state = $1, lost_reason = $2
		where tenant_id = $3 and run_id = $4 and state = $5
	`, domain.TemplateRunLogLost, domain.LogLostRunTerminated, end.TenantID, end.RunID, domain.TemplateRunLogLive); err != nil {
		return false, fmt.Errorf("end run's live logs: %w", err)
	}
	if operation == domain.OperationDestroy {
		if err := recordInterruptedDestroyLifecycle(ctx, exec, end.TenantID, stackTemplateID); err != nil {
			return false, err
		}
	}
	if err := releaseRunPlan(ctx, exec, end.TenantID, end.RunID); err != nil {
		return false, err
	}
	return true, nil
}
