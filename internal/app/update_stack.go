package app

import (
	"context"
	"fmt"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// UpdateStackCommand changes what a stack is called and tagged. A nil field
// stays as it is, except that a slug made from the name follows the name.
type UpdateStackCommand struct {
	TenantID domain.TenantID
	StackID  domain.StackID
	Name     *string
	// Slug is the stack's from now on, or "" for the one its name gives.
	Slug *string
	// Tags replace every tag the stack has.
	Tags *map[string]string
}

// UpdateStack changes a stack's name, slug and tags, for those who manage it.
//
// Nothing the stack has made goes by any of them. Its templates keep the
// workspace names they were added with, which is where their state is, and its
// AWS connections the names of their roles: both are stored, and must never be
// made again from the stack as it is now.
func (service *Service) UpdateStack(ctx context.Context, command UpdateStackCommand) (domain.Stack, error) {
	attempt := writeAttempt{Operation: domain.AuditOperationUpdateStack, TenantID: command.TenantID, TargetID: string(command.StackID)}
	if _, _, err := service.guardStackWrite(ctx, attempt, command.StackID, authorization.RelationCanManageAccess); err != nil {
		return domain.Stack{}, err
	}

	var fields stackFields
	var updated domain.Stack
	if err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		var err error
		// Over the stack as the store holds it, not as the guard read it: a
		// change made in between must stay.
		updated, err = repository.UpdateStack(ctx, command.TenantID, command.StackID, func(stack domain.Stack) (domain.Stack, error) {
			fields = command.over(stack)
			return fields.on(stack)
		})
		return err
	}); err != nil {
		return domain.Stack{}, fmt.Errorf("update stack: %w", fields.explain(err))
	}
	return updated, nil
}

// over is what the stack is to be called and tagged: what was sent, or else
// what it has.
func (command UpdateStackCommand) over(stack domain.Stack) stackFields {
	fields := stackFields{name: stack.Name, slug: stack.Slug, tags: stack.Tags}
	if SlugIsDerived(stack.Name, stack.Slug) {
		fields.slug = ""
	}
	if command.Name != nil {
		fields.name = *command.Name
	}
	if command.Slug != nil {
		fields.slug = *command.Slug
	}
	if command.Tags != nil {
		fields.tags = *command.Tags
	}
	return fields
}
