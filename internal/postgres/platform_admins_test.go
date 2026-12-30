package postgres_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
)

// Making someone an admin from the server is one transaction over the roles
// and the audit trail, so these run on the real store and the real OpenFGA
// datastore. The stack is withAccess's: ada is an admin, pat has signed in.

func (a access) platformAdmins(store *postgres.Store) app.PlatformAdmins {
	return app.PlatformAdmins{Work: store, Authorization: a.auth, TenantID: tenantA}
}

// recorded is the whole audit trail, oldest first, without what the database
// adds: an id and a time.
func (a access) recorded() []domain.SecurityAuditEvent {
	a.t.Helper()
	rows, err := a.pool.Query(a.t.Context(), `
		select actor_subject, action, target_user, tenant_id, stack_id, old_role, new_role, outcome, correlation_id, operation, reason, target_id
		from security_audit_log
		order by id`)
	require.NoError(a.t, err)
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.SecurityAuditEvent, error) {
		var e domain.SecurityAuditEvent
		err := row.Scan(&e.ActorSubject, &e.Action, &e.TargetUser, &e.TenantID, &e.StackID, &e.OldRole, &e.NewRole, &e.Outcome, &e.CorrelationID, &e.Operation, &e.Reason, &e.TargetID)
		return e, err
	})
	require.NoError(a.t, err)
	return events
}

func madeAdmin(sub, oldRole string) domain.SecurityAuditEvent {
	return domain.SecurityAuditEvent{
		ActorSubject: "system:make-admin", Action: domain.AuditActionGrant, TargetUser: sub, TenantID: tenantA,
		OldRole: oldRole, NewRole: "admin", Outcome: domain.AuditOutcomeSuccess,
	}
}

func lostAdmin(sub string) domain.SecurityAuditEvent {
	return domain.SecurityAuditEvent{
		ActorSubject: "system:make-admin", Action: domain.AuditActionRevoke, TargetUser: sub, TenantID: tenantA,
		OldRole: "admin", Outcome: domain.AuditOutcomeSuccess,
	}
}

// @openspec backend/audit/trail#from-the-server
// @openspec backend/auth/first-admin#someone-with-other-roles
func TestMakeAdminReplacesALowerPlatformRole(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.NoError(t, a.auth.Grant(t.Context(), a.grant("pat", authorization.Platform, authorization.RelationViewer)))

	_, err := a.platformAdmins(a.store).Make(t.Context(), domain.AuditActorMakeAdmin, "pat", false)

	require.NoError(t, err)
	assert.Equal(t, []string{"admin"}, a.platformRolesOf("pat"))
	assert.Equal(t, []domain.SecurityAuditEvent{madeAdmin("pat", "viewer")}, a.recorded())
}

// @openspec backend/auth/first-admin#someone-with-other-roles
// @openspec backend/auth/first-admin#someone-else-who-isnt-an-admin
func TestMakeAdminLeavesRolesOnStacksAsTheyAre(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	_, err := a.platformAdmins(a.store).Make(t.Context(), domain.AuditActorMakeAdmin, "vera", true)

	require.NoError(t, err)
	assert.Equal(t, []string{"olive=owner", "vera=viewer"}, a.roles())
}

func TestMakeAdminForAnAdminIsRecordedAgain(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	_, err := a.platformAdmins(a.store).Make(t.Context(), domain.AuditActorMakeAdmin, "ada", false)

	require.NoError(t, err)
	assert.Equal(t, []string{"ada"}, a.admins())
	assert.Equal(t, []domain.SecurityAuditEvent{madeAdmin("ada", "admin")}, a.recorded())
}

// @openspec backend/audit/trail#from-the-server
// @openspec backend/auth/first-admin#there-are-other-admins
func TestMakeOnlyAdminTakesTheRoleFromEveryoneElse(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.makeAdmin("bea")

	removed, err := a.platformAdmins(a.store).Make(t.Context(), domain.AuditActorMakeAdmin, "pat", true)

	require.NoError(t, err)
	assert.Equal(t, []string{"ada", "bea"}, removed)
	assert.Equal(t, []string{"pat"}, a.admins())
	assert.Equal(t, []domain.SecurityAuditEvent{madeAdmin("pat", ""), lostAdmin("ada"), lostAdmin("bea")}, a.recorded())
}

// @openspec backend/auth/first-admin#someone-else-who-isnt-an-admin
func TestMakeOnlyAdminLeavesOtherPlatformRolesAlone(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.NoError(t, a.auth.Grant(t.Context(), a.grant("vera", authorization.Platform, authorization.RelationEditor)))

	_, err := a.platformAdmins(a.store).Make(t.Context(), domain.AuditActorMakeAdmin, "pat", true)

	require.NoError(t, err)
	assert.Equal(t, []string{"editor"}, a.platformRolesOf("vera"))
}

func TestMakeOnlyAdminWorksPastTheRolesOneWriteTakes(t *testing.T) {
	// OpenFGA refuses more than 100 tuples in one write.
	t.Parallel()
	a := withAccess(t)
	for person := range 120 {
		require.NoError(t, a.auth.Grant(t.Context(), a.grant(fmt.Sprintf("extra-%03d", person), authorization.Platform, authorization.RelationAdmin)))
	}

	removed, err := a.platformAdmins(a.store).Make(t.Context(), domain.AuditActorMakeAdmin, "pat", true)

	require.NoError(t, err)
	assert.Len(t, removed, 121) // ada and the 120
	assert.Equal(t, []string{"pat"}, a.admins())
}

// @openspec backend/audit/trail#the-entry-cant-be-saved
func TestMakeAdminThatCannotBeAuditedChangesNothing(t *testing.T) {
	t.Parallel()
	for name, only := range map[string]bool{"make-admin": false, "make-admin --only": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)
			a.exec(`alter table security_audit_log rename to security_audit_log_gone`)

			_, err := a.platformAdmins(a.store).Make(t.Context(), domain.AuditActorMakeAdmin, "pat", only)

			require.Error(t, err)
			assert.Equal(t, []string{"ada"}, a.admins())
		})
	}
}

func TestMakeOnlyAdminTakesItsTurnWithAChangeOnAccess(t *testing.T) {
	// ada gives bea admin while the command makes pat the only one. The
	// command came second, so bea loses the role she had just been given.
	t.Parallel()
	a := withAccess(t)
	a.exec(`insert into users (sub, display_name, email, first_seen_at, last_seen_at) values ('bea', 'Bea', '', now(), now())`)
	letGo := a.holdPlatformRoleTurn()
	adaGivesBea := a.racing(a.assignPlatformRole("ada", "bea", "admin"))
	makeOnlyPat := a.racing(func(ctx context.Context, store *postgres.Store) error {
		_, err := a.platformAdmins(store).Make(ctx, domain.AuditActorMakeAdmin, "pat", true)
		return err
	})

	letGo()

	require.NoError(t, adaGivesBea())
	require.NoError(t, makeOnlyPat())
	assert.Equal(t, []string{"pat"}, a.admins())
}

// noAdmins is a without its admin, ada: an install nobody administers yet.
func (a access) noAdmins() access {
	a.t.Helper()
	require.NoError(a.t, a.auth.Revoke(a.t.Context(), a.grant("ada", authorization.Platform, authorization.RelationAdmin)))
	return a
}

func madeFirstAdmin(sub, oldRole string) domain.SecurityAuditEvent {
	event := madeAdmin(sub, oldRole)
	event.ActorSubject = "system:first-admins"
	return event
}

// @openspec backend/audit/trail#from-the-server
// @openspec backend/auth/first-admin#named-and-nobody-is-an-admin
func TestMakeFirstMakesEveryoneNamedAnAdminWhereNobodyIs(t *testing.T) {
	t.Parallel()
	a := withAccess(t).noAdmins()
	require.NoError(t, a.auth.Grant(t.Context(), a.grant("vera", authorization.Platform, authorization.RelationViewer)))

	first, err := a.platformAdmins(a.store).MakeFirst(t.Context(), []string{"vera", "never-signed-in"})

	require.NoError(t, err)
	assert.Equal(t, app.FirstAdmins{Admins: 2, Made: []string{"vera", "never-signed-in"}}, first)
	assert.ElementsMatch(t, []string{"vera", "never-signed-in"}, a.admins())
	assert.Equal(t, []domain.SecurityAuditEvent{madeFirstAdmin("vera", "viewer"), madeFirstAdmin("never-signed-in", "")}, a.recorded())
}

// @openspec backend/auth/first-admin#someone-is-an-admin-already
func TestMakeFirstChangesNobodyWhereSomeoneIsAnAdmin(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	first, err := a.platformAdmins(a.store).MakeFirst(t.Context(), []string{"pat", "ada"})

	require.NoError(t, err)
	assert.Equal(t, app.FirstAdmins{Admins: 1, Ignored: []string{"pat"}}, first)
	assert.Equal(t, []string{"ada"}, a.admins())
	assert.Empty(t, a.recorded())
}

// @openspec backend/auth/first-admin#someone-named-who-was-removed
func TestMakeFirstDoesNotBringBackARemovedAdmin(t *testing.T) {
	t.Parallel()
	a := withAccess(t).noAdmins()
	named := []string{"ada", "pat"}
	_, err := a.platformAdmins(a.store).MakeFirst(t.Context(), named)
	require.NoError(t, err)
	require.NoError(t, a.revokePlatformRole("ada", "pat")(t.Context(), a.store))

	_, err = a.platformAdmins(a.store).MakeFirst(t.Context(), named)

	require.NoError(t, err)
	assert.Equal(t, []string{"ada"}, a.admins())
}

// @openspec backend/auth/first-admin#nobody-is-named
func TestMakeFirstWithNobodyNamedSaysNobodyIsAnAdmin(t *testing.T) {
	t.Parallel()
	a := withAccess(t).noAdmins()

	first, err := a.platformAdmins(a.store).MakeFirst(t.Context(), nil)

	require.NoError(t, err)
	assert.Equal(t, app.FirstAdmins{}, first)
}

// @openspec backend/auth/first-admin#it-cant-be-saved
func TestMakeFirstThatCannotBeAuditedMakesNobodyAnAdmin(t *testing.T) {
	// ada's role is written before pat's entry is refused, and goes with it.
	t.Parallel()
	a := withAccess(t).noAdmins()
	a.exec(`alter table security_audit_log add constraint not_pat check (target_user <> 'pat')`)

	_, err := a.platformAdmins(a.store).MakeFirst(t.Context(), []string{"ada", "pat"})

	require.Error(t, err)
	assert.Empty(t, a.admins())
}

func TestTwoStartsAtOnceMakeEachFirstAdminOnce(t *testing.T) {
	t.Parallel()
	a := withAccess(t).noAdmins()
	letGo := a.holdPlatformRoleTurn()
	start := func(ctx context.Context, store *postgres.Store) error {
		_, err := a.platformAdmins(store).MakeFirst(ctx, []string{"ada", "pat"})
		return err
	}
	one, other := a.racing(start), a.racing(start)

	letGo()

	require.NoError(t, one())
	require.NoError(t, other())
	assert.ElementsMatch(t, []string{"ada", "pat"}, a.admins())
	assert.Equal(t, []domain.SecurityAuditEvent{madeFirstAdmin("ada", ""), madeFirstAdmin("pat", "")}, a.recorded())
}

func TestMakeFirstDoesNotWaitForItsTurnWhereSomeoneIsAnAdmin(t *testing.T) {
	// A role change that lost its connection would otherwise hold up every
	// start of the api until Postgres noticed.
	t.Parallel()
	a := withAccess(t)
	defer a.holdPlatformRoleTurn()()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	_, err := a.platformAdmins(a.store).MakeFirst(ctx, []string{"pat"})

	assert.NoError(t, err)
}
