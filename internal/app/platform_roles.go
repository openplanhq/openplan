package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// platformRoleChange gives Subject the platform role Desired, or none when
// Desired is the zero Relation. Actor is who the audit trail says did it.
type platformRoleChange struct {
	Actor    string
	TenantID domain.TenantID
	Subject  authorization.Subject
	Desired  authorization.Relation
	// Guard is convergeGrant's.
	Guard func(grants, held []authorization.Grant) error
}

// action is what the audit trail calls the change.
func (change platformRoleChange) action() domain.AuditAction {
	if change.Desired == (authorization.Relation{}) {
		return domain.AuditActionRevoke
	}
	return domain.AuditActionGrant
}

// changePlatformRole makes one change with its audit event, inside the
// caller's transaction, and returns the grants the person held before. Every
// platform role change goes through it. It takes the turn before it reads who
// holds what, so it sees what the change before it saved (#1007).
func changePlatformRole(ctx context.Context, auth *authorization.Authorization, repository TxRepo, change platformRoleChange) ([]authorization.Grant, error) {
	if err := repository.TakePlatformRoleTurn(ctx); err != nil {
		return nil, err
	}
	held, err := convergeGrant(ctx, auth, authorization.Platform, change.Subject, change.Desired, change.Guard)
	if err != nil {
		return nil, err
	}
	return held, appendAuditEvent(ctx, repository, domain.SecurityAuditEvent{
		ActorSubject: change.Actor,
		Action:       change.action(),
		TargetUser:   change.Subject.ID(),
		TenantID:     change.TenantID,
		OldRole:      highestRole(held, platformRoles),
		NewRole:      change.Desired.String(),
		Outcome:      domain.AuditOutcomeSuccess,
	})
}

// setPlatformRole makes the change principal asked for as operation, unless it
// would leave the platform without an admin: with nobody above admin, nobody
// could give the role back. Everyone who holds the role counts, also an id
// nobody has signed in with.
func (service *Service) setPlatformRole(ctx context.Context, principal authentication.Principal, operation domain.AuditOperation, change platformRoleChange) ([]authorization.Grant, error) {
	change.Actor = principal.Subject
	change.Guard = func(grants, held []authorization.Grant) error {
		if change.Desired != authorization.RelationAdmin && soleHolder(grants, held, authorization.RelationAdmin) {
			return fmt.Errorf("%w: make someone else an admin first", ErrLastAdmin)
		}
		return nil
	}

	var before []authorization.Grant
	err := service.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		var err error
		before, err = changePlatformRole(ctx, service.Authorization, repository, change)
		return err
	})
	if errors.Is(err, ErrLastAdmin) {
		service.auditRejection(ctx, principal, domain.SecurityAuditEvent{
			Action:     change.action(),
			TargetUser: change.Subject.ID(),
			TenantID:   change.TenantID,
			OldRole:    authorization.RelationAdmin.String(),
			NewRole:    change.Desired.String(),
			Operation:  operation,
			Reason:     domain.AuditReasonLastAdmin,
			TargetID:   change.Subject.ID(),
		})
	}
	return before, err
}
