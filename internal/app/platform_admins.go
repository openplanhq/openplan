package app

import (
	"context"
	"slices"

	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// PlatformAdmins makes people admins without asking who wants it: whoever runs
// the server does, through openplan-api make-admin or
// OPENPLAN_FIRST_ADMIN_IDS. It is not part of Service, which the api's handlers
// hold, so no route can reach it.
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
		if err := admins.give(ctx, repository, actor, subject); err != nil {
			return err
		}
		if !only {
			return nil
		}
		held, err := admins.held(ctx)
		if err != nil {
			return err
		}
		for _, grant := range held {
			if grant.Subject() == subject {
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

// FirstAdmins is what MakeFirst found and did.
type FirstAdmins struct {
	// Admins is how many people are admins now.
	Admins int
	// Made are the subs it made admins, and Ignored those it was given that
	// aren't, because openplan already had an admin.
	Made, Ignored []string
}

// MakeFirst makes everyone in ids an admin where nobody is one yet, whether or
// not they have ever signed in, and changes nobody where someone is: an admin
// who was removed doesn't come back with the next start. All of it, audit
// events included, is saved together or not at all.
func (admins PlatformAdmins) MakeFirst(ctx context.Context, ids []string) (FirstAdmins, error) {
	// Without the turn first: only an install without an admin has to wait for
	// a role change under way, or for one whose connection was lost.
	first, err := admins.already(ctx, ids)
	if err != nil || first.Admins > 0 || len(ids) == 0 {
		return first, err
	}
	err = admins.Work.InTx(ctx, func(ctx context.Context, repository TxRepo, _ queue.Enqueuer) error {
		if err := repository.TakePlatformRoleTurn(ctx); err != nil {
			return err
		}
		// Another api starting beside this one may have had the turn before.
		if first, err = admins.already(ctx, ids); err != nil || first.Admins > 0 {
			return err
		}
		for _, id := range ids {
			subject, err := authorization.SubjectFromOIDCSub(id)
			if err != nil {
				return err
			}
			if err := admins.give(ctx, repository, domain.AuditActorFirstAdmins, subject); err != nil {
				return err
			}
		}
		first = FirstAdmins{Admins: len(ids), Made: ids}
		return nil
	})
	if err != nil {
		return FirstAdmins{}, err
	}
	return first, nil
}

// already is how many admins there are, and which of ids aren't among them if
// there are any.
func (admins PlatformAdmins) already(ctx context.Context, ids []string) (FirstAdmins, error) {
	held, err := admins.held(ctx)
	if err != nil || len(held) == 0 {
		return FirstAdmins{}, err
	}
	first := FirstAdmins{Admins: len(held)}
	for _, id := range ids {
		if !slices.ContainsFunc(held, func(grant authorization.Grant) bool { return grant.Subject().ID() == id }) {
			first.Ignored = append(first.Ignored, id)
		}
	}
	return first, nil
}

// give makes subject an admin, in place of any other platform role they hold.
func (admins PlatformAdmins) give(ctx context.Context, repository TxRepo, actor string, subject authorization.Subject) error {
	change := platformRoleChange{Actor: actor, TenantID: admins.TenantID, Subject: subject, Desired: authorization.RelationAdmin}
	_, err := changePlatformRole(ctx, admins.Authorization, repository, change)
	return err
}

// held are the grants of the admin role.
func (admins PlatformAdmins) held(ctx context.Context) ([]authorization.Grant, error) {
	grants, err := admins.Authorization.ListGrants(ctx, authorization.Platform)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(grants, func(grant authorization.Grant) bool { return grant.Relation() != authorization.RelationAdmin }), nil
}
