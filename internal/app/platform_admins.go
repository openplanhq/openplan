package app

import (
	"context"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// PlatformAdmins makes people admins without asking who wants it: whoever runs
// the server does, through openplan-api make-admin. It is not part of Service,
// which the api's handlers hold, so no route can reach it.
type PlatformAdmins struct {
	Work          UnitOfWork
	Authorization *authorization.Authorization
	TenantID      domain.TenantID
}

// Make gives sub the admin role, in place of any other platform role they
// hold, and with only takes it from everyone else. It returns who lost it, by
// sub. All of it, audit events included, is saved together or not at all.
//
// It doesn't ask whether sub has ever signed in: the caller does, before, since
// that lookup takes a connection of its own.
func (admins PlatformAdmins) Make(ctx context.Context, actor, sub string, only bool) (removed []string, err error) {
	subject, err := authorization.SubjectFromOIDCSub(sub)
	if err != nil {
		return nil, err
	}
	err = admins.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		change := platformRoleChange{Actor: actor, TenantID: admins.TenantID, Subject: subject, Desired: authorization.RelationAdmin}
		if _, err := changePlatformRole(ctx, admins.Authorization, repository, change); err != nil {
			return err
		}
		if !only {
			return nil
		}
		grants, err := admins.Authorization.ListGrants(ctx, authorization.Platform)
		if err != nil {
			return err
		}
		for _, grant := range grants {
			if grant.Relation() != authorization.RelationAdmin || grant.Subject().ID() == sub {
				continue
			}
			// One at a time: there can be more than OpenFGA takes in one write.
			if err := admins.Authorization.Revoke(ctx, grant); err != nil {
				return err
			}
			taken := platformRoleChange{Actor: actor, TenantID: admins.TenantID, Subject: grant.Subject()}
			if err := appendAuditEvent(ctx, repository, taken.event(authorization.RelationAdmin.String())); err != nil {
				return err
			}
			removed = append(removed, grant.Subject().ID())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return removed, nil
}
