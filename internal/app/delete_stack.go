package app

import (
	"context"
	"fmt"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// DeleteStackCommand asks the app to delete one stack.
type DeleteStackCommand struct {
	TenantID domain.TenantID
	StackID  domain.StackID
}

// DeleteStack deletes a stack whose installs are destroyed or were never
// applied, for whoever manages its access: its owners and platform
// administrators. Its secrets and everyone's way into it go; its installs and
// their runs stay stored, as history nobody can open.
//
// The store refuses it with a StackInUseError naming what is in the way. It
// decides, not a check here, because it holds the stack against whatever
// others are putting in it. The relationships go in the same transaction,
// the parent edge with the grants, so the stack and everything under it
// become ErrNotFound for everyone at once: each read and write under a stack
// asks whether the caller can view it.
func (service *Service) DeleteStack(ctx context.Context, command DeleteStackCommand) error {
	attempt := writeAttempt{Operation: domain.AuditOperationDeleteStack, TenantID: command.TenantID, TargetID: string(command.StackID)}
	principal, stack, err := service.guardStackWrite(ctx, attempt, command.StackID, authorization.RelationCanManageAccess)
	if err != nil {
		return err
	}
	object, err := authorization.ObjectFromID(authorization.TypeStack, string(stack.ID))
	if err != nil {
		return fmt.Errorf("delete stack: %w", err)
	}
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		if err := repository.DeleteStack(ctx, domain.StackDelete{
			TenantID:  command.TenantID,
			StackID:   stack.ID,
			DeletedBy: domain.UserID(principal.Subject),
			DeletedAt: service.Clock.Now(),
		}); err != nil {
			return err
		}
		if err := service.Authorization.RevokeAll(ctx, object); err != nil {
			return err
		}
		return appendAuditEvent(ctx, repository, domain.SecurityAuditEvent{
			ActorSubject: principal.Subject,
			Action:       domain.AuditActionStackDeleted,
			TenantID:     command.TenantID,
			StackID:      stack.ID,
			Outcome:      domain.AuditOutcomeSuccess,
		})
	}); err != nil {
		return fmt.Errorf("delete stack: %w", err)
	}
	return nil
}
