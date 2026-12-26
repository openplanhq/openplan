package postgres_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/postgres"
)

// Platform role changes take turns: each one sees what the one before it
// saved (#1007). That is a claim about two connections and one Postgres, so
// both sides of every race here are the real use case on a connection of its
// own.

// holdPlatformRoleTurn takes the turn every platform role change waits for,
// until the returned release. It lets go by rolling back: the changes that
// wait then go in the order they came, where after a commit they would race.
func (a access) holdPlatformRoleTurn() func() {
	a.t.Helper()
	tx := a.begin()
	a.execIn(tx, `update platform_role_turn set changes = changes + 1`)
	return func() { _ = tx.Rollback(context.Background()) }
}

// makeAdmin makes sub, who has signed in, a platform admin beside ada.
func (a access) makeAdmin(sub string) {
	a.t.Helper()
	a.exec(`insert into users (sub, display_name, email, first_seen_at, last_seen_at) values ($1, $1, $1, now(), now())`, sub)
	require.NoError(a.t, a.auth.Grant(a.t.Context(), a.grant(sub, authorization.Platform, authorization.RelationAdmin)))
}

// platformRolesOf are the platform roles sub holds.
func (a access) platformRolesOf(sub string) []string {
	a.t.Helper()
	grants, err := a.auth.ListGrants(a.t.Context(), authorization.Platform)
	require.NoError(a.t, err)
	held := []string{}
	for _, grant := range grants {
		if grant.Subject().ID() == sub {
			held = append(held, grant.Relation().String())
		}
	}
	return held
}

type roleChange struct{ OldRole, NewRole string }

// auditOf are the changes recorded about sub, in the order they were saved:
// by id, since recorded_at is when a change's transaction began, before it
// waited for its turn.
func (a access) auditOf(sub string) []roleChange {
	a.t.Helper()
	rows, err := a.pool.Query(a.t.Context(), `select old_role, new_role from security_audit_log where target_user = $1 order by id`, sub)
	require.NoError(a.t, err)
	changes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[roleChange])
	require.NoError(a.t, err)
	return changes
}

// assignPlatformRole is actor giving sub a platform role, for racing.
func (a access) assignPlatformRole(actor, sub, role string) func(context.Context, *postgres.Store) error {
	return func(ctx context.Context, store *postgres.Store) error {
		_, err := a.serviceOver(store).AssignPlatformRole(as(ctx, actor), app.AssignPlatformRoleCommand{TenantID: tenantA, UserSub: sub, Role: role})
		return err
	}
}

// onIsolation is a on connections whose transactions have this isolation
// level unless they ask for another, as a database's own setting can make it.
func (a access) onIsolation(level string) access {
	a.t.Helper()
	config := a.pool.Config().ConnConfig.Copy()
	config.RuntimeParams["default_transaction_isolation"] = level
	a.pool = poolOnSchema(a.t, config)
	a.store = postgres.NewStore(a.pool)
	return a
}

func TestTwoRolesForOnePersonAtOnceLeaveOne(t *testing.T) {
	t.Parallel()
	for _, isolation := range []string{"read committed", "repeatable read"} {
		t.Run("where the database's default is "+isolation, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t).onIsolation(isolation)
			a.makeAdmin("bea")
			letGo := a.holdPlatformRoleTurn()
			viewer := a.racing(a.assignPlatformRole("ada", "pat", "viewer"))
			editor := a.racing(a.assignPlatformRole("bea", "pat", "editor"))

			letGo()

			require.NoError(t, viewer())
			require.NoError(t, editor())
			assert.Equal(t, []string{"editor"}, a.platformRolesOf("pat"))
			assert.Equal(t, []roleChange{{"", "viewer"}, {"viewer", "editor"}}, a.auditOf("pat"))
		})
	}
}

func TestAPlatformRoleChangeWithNoTurnToTakeChangesNothing(t *testing.T) {
	// A table that lost its row would let every change through at once, and
	// nothing would say so.
	t.Parallel()
	a := withAccess(t)
	a.exec(`delete from platform_role_turn`)

	err := a.assignPlatformRole("ada", "pat", "viewer")(t.Context(), a.store)

	require.Error(t, err)
	assert.Empty(t, a.platformRolesOf("pat"))
}
