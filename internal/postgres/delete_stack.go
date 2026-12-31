package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

// A stack's row is the lock between deleting it and putting something in it.
// A delete takes it for update, then reads what is inside. Every write that
// puts something in a stack, or changes what a run of it would do, first takes
// it for key share, in the transaction it writes in, and finds no stack once a
// delete has won. So a delete either sees what a write did, or that write
// finds the stack gone.
//
// The foreign keys take the same key share lock, but can't tell a deleted
// stack from a live one: its row is still there.

// holdStack keeps the tenant's stack from being deleted until exec's
// transaction ends. It is ErrNotFound when there is no such stack, or it has
// been deleted, which it waits to know while a delete is in flight.
func holdStack(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, stackID domain.StackID) error {
	return hold(ctx, exec, `
		select 1
		from stacks
		where tenant_id = $1 and id = $2 and deleted_at is null
		for key share
	`, tenantID, stackID)
}

// holdStackOf is holdStack for the stack an install is in, for a write that
// names the install.
func holdStackOf(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) error {
	return hold(ctx, exec, `
		select 1
		from stacks s
		join stack_templates st on st.stack_id = s.id
		where st.tenant_id = $1 and st.id = $2 and s.deleted_at is null
		for key share of s
	`, tenantID, stackTemplateID)
}

// holdOwnerStack is holdStack for a row a stack or one of its installs owns,
// whichever of the two is set.
func holdOwnerStack(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, stackID domain.StackID, stackTemplateID domain.StackTemplateID) error {
	if stackTemplateID != "" {
		return holdStackOf(ctx, exec, tenantID, stackTemplateID)
	}
	return holdStack(ctx, exec, tenantID, stackID)
}

func hold(ctx context.Context, exec pgxExecutor, sql string, args ...any) error {
	held, err := exec.Exec(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("hold stack: %w", err)
	}
	if held.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

// deleteStack marks the stack deleted and erases what has no reason to outlive
// it: its Environment entries and AWS connections, its installs' too, and when
// it was last active, which only a list it is no longer in reads. Its installs,
// their runs and what the runs left stay, as history.
//
// It is refused with a StackInUseError while an install isn't destroyed or has
// a run unfinished. An install no apply ever started on is not in the way: it
// ends destroyed with the stack, so nothing can run on it and its template can
// be deleted.
func deleteStack(ctx context.Context, tx pgx.Tx, stack domain.StackDelete) error {
	if err := hold(ctx, tx, `
		select 1
		from stacks
		where tenant_id = $1 and id = $2 and deleted_at is null
		for update
	`, stack.TenantID, stack.StackID); err != nil {
		return err
	}
	// Read once the lock is held, so it sees every write the lock waited for.
	blockers, err := stackBlockers(ctx, tx, stack.TenantID, stack.StackID)
	if err != nil {
		return err
	}
	if len(blockers) > 0 {
		return &app.StackInUseError{Blockers: blockers}
	}

	for _, write := range []struct{ label, sql string }{
		{"end the stack's installs", `
			update stack_templates
			set lifecycle = 'destroyed', template_id = null
			where tenant_id = $1 and stack_id = $2 and lifecycle <> 'destroyed'`},
		{"erase the stack's credentials", `
			delete from scoped_credentials
			where tenant_id = $1 and (stack_id = $2
				or stack_template_id in (select id from stack_templates where tenant_id = $1 and stack_id = $2))`},
		{"erase the stack's aws connections", `
			delete from aws_connections
			where tenant_id = $1 and (stack_id = $2
				or stack_template_id in (select id from stack_templates where tenant_id = $1 and stack_id = $2))`},
		{"erase the stack's activity", `
			delete from stack_activity
			where tenant_id = $1 and stack_id = $2`},
	} {
		if _, err := tx.Exec(ctx, write.sql, stack.TenantID, stack.StackID); err != nil {
			return fmt.Errorf("%s: %w", write.label, err)
		}
	}
	if _, err := tx.Exec(ctx, `
		update stacks
		set deleted_at = $3, deleted_by = $4
		where tenant_id = $1 and id = $2
	`, stack.TenantID, stack.StackID, stack.DeletedAt, stack.DeletedBy); err != nil {
		return fmt.Errorf("mark stack deleted: %w", err)
	}
	return nil
}

// stackBlockers returns the installs that keep the stack from being deleted,
// by key.
//
// An apply may have run on an install if it has a last apply, if a run of it
// reached its applying step, which is recorded before the command starts and
// so is there however the command ended, or if a run recorded no step at all.
// That one is from before steps were recorded (0029), even one ended since, or
// it ended before its first step, and nothing says which.
func stackBlockers(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, stackID domain.StackID) ([]domain.StackBlocker, error) {
	type install struct {
		blocker        domain.StackBlocker
		lifecycle      domain.StackTemplateLifecycle
		mayHaveApplied bool
	}
	installs, err := queryRows(ctx, exec, "list what is left in a stack", func(row pgx.Row) (install, error) {
		var found install
		err := row.Scan(&found.blocker.StackTemplateID, &found.blocker.Key, &found.lifecycle, &found.mayHaveApplied,
			&found.blocker.RunNumber, &found.blocker.RunStatus)
		return found, err
	}, `
		select st.id, st.key, st.lifecycle,
			st.last_applied_run_id is not null or exists (
				select 1
				from template_runs r
				where r.tenant_id = st.tenant_id and r.stack_template_id = st.id
					and (
						select coalesce(bool_or(s.step = 'applying'), true)
						from template_run_step_executions s
						where s.tenant_id = r.tenant_id and s.run_id = r.id
					)
			),
			coalesce(unfinished.run_number, 0),
			coalesce(unfinished.status, '')
		from stack_templates st
		left join template_runs unfinished
			on unfinished.tenant_id = st.tenant_id and unfinished.stack_template_id = st.id
			and unfinished.status not in ('completed', 'failed', 'canceled')
		where st.tenant_id = $1 and st.stack_id = $2
		order by st.key, st.id
	`, tenantID, stackID)
	if err != nil {
		return nil, err
	}
	var blockers []domain.StackBlocker
	for _, found := range installs {
		found.blocker.Reason = domain.DeleteBlockReason(found.lifecycle, found.mayHaveApplied, found.blocker.RunNumber != 0)
		if found.blocker.Reason != "" {
			blockers = append(blockers, found.blocker)
		}
	}
	return blockers, nil
}
