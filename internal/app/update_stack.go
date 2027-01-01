package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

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

// stackFields is what someone says of a stack, a new one or one there already.
// An empty slug asks for the one the name gives.
type stackFields struct {
	name, slug string
	tags       map[string]string
}

// on puts the fields on stack, or says everything wrong with them.
func (fields stackFields) on(stack domain.Stack) (domain.Stack, error) {
	if err := fields.validate(); err != nil {
		return domain.Stack{}, err
	}
	stack.Name = strings.TrimSpace(fields.name)
	stack.Slug = cmp.Or(strings.TrimSpace(fields.slug), slugFromName(fields.name))
	stack.Tags = cloneStringMap(fields.tags)
	return stack, nil
}

func (fields stackFields) validate() error {
	var problems []error
	nameBlank := strings.TrimSpace(fields.name) == ""
	if nameBlank {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "name is required", "name"))
	}
	switch slug := strings.TrimSpace(fields.slug); {
	case slug != "" && !stackSlug.MatchString(slug):
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
			"slug may contain only lowercase letters, digits and hyphens", "slug"))
	// A slug derived from a blank name is already reported as the name.
	case slug == "" && !nameBlank && slugFromName(fields.name) == "":
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
			"slug can't be derived from this name; give one", "slug"))
	}
	return errors.Join(append(problems, stackTagProblems(fields.tags)...)...)
}

// explain says which field made the slug another stack has, if that is what
// err is. The store knows only that the slug clashed: when none was given it
// came from the name, so the reason goes there, with both ways out.
func (fields stackFields) explain(err error) error {
	switch {
	case !errors.Is(err, ErrDuplicateStackSlug):
		return err
	case strings.TrimSpace(fields.slug) == "":
		return fieldError(ErrDuplicateStackSlug, IssueDuplicate,
			fmt.Sprintf("Another stack already uses the slug %q, made from this name. Choose another name, or give a slug.", slugFromName(fields.name)), "name")
	default:
		return fieldError(ErrDuplicateStackSlug, IssueDuplicate, "Another stack already uses this slug.", "slug")
	}
}
