package app

import (
	"context"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// platformRoleChange gives Subject the platform role Desired, or none when
// Desired is the zero Relation. Actor is who the audit trail says did it.
type platformRoleChange struct {
	Actor    string
	TenantID domain.TenantID
	Subject  authorization.Subject
	Desired  authorization.Relation
}

// changePlatformRole makes one change with its audit event, inside the
// caller's transaction, and returns the grants the person held before. Every
// platform role change goes through it. It takes the turn before it reads who
// holds what, so it sees what the change before it saved (#1007).
func changePlatformRole(ctx context.Context, auth *authorization.Authorization, repository TxRepo, change platformRoleChange) ([]authorization.Grant, error) {
	if err := repository.TakePlatformRoleTurn(ctx); err != nil {
		return nil, err
	}
	held, err := convergeGrant(ctx, auth, authorization.Platform, change.Subject, change.Desired, nil)
	if err != nil {
		return nil, err
	}
	action := domain.AuditActionGrant
	if change.Desired == (authorization.Relation{}) {
		action = domain.AuditActionRevoke
	}
	return held, appendAuditEvent(ctx, repository, domain.SecurityAuditEvent{
		ActorSubject: change.Actor,
		Action:       action,
		TargetUser:   change.Subject.ID(),
		TenantID:     change.TenantID,
		OldRole:      highestRole(held, platformRoles),
		NewRole:      change.Desired.String(),
		Outcome:      domain.AuditOutcomeSuccess,
	})
}
