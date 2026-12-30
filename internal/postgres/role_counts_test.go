package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

// Nothing remembers what a person was allowed: each request goes by the roles
// they hold when it is made. That is a claim about what the permission engine
// reads back from Postgres after another request's commit, so these run on
// withAccess's real store and real OpenFGA datastore. olive owns stack-1, ada is
// a platform admin, and pat, who has signed in, holds no role.

// getsStack is what sub is answered when they ask for the stack.
func (a access) getsStack(sub string, id domain.StackID) error {
	_, err := a.serviceOver(a.store).GetStack(as(a.t.Context(), sub), app.GetStackCommand{TenantID: tenantA, StackID: id})
	return err
}

func (a access) getsStackOne(sub string) error { return a.getsStack(sub, "stack-1") }

// assignOnStackOne is olive giving sub a role on stack-1.
func (a access) assignOnStackOne(sub, role string) {
	a.t.Helper()
	_, err := a.serviceOver(a.store).AssignStackRole(as(a.t.Context(), "olive"), app.AssignStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: sub, Role: role})
	require.NoError(a.t, err)
}

// @openspec backend/auth/roles#a-role-is-given
func TestARoleOnAStackCountsFromTheNextRequest(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.ErrorIs(t, a.getsStackOne("pat"), app.ErrNotFound)

	a.assignOnStackOne("pat", "viewer")

	assert.NoError(t, a.getsStackOne("pat"))
}

// @openspec backend/auth/roles#a-role-is-given
func TestARoleOnThePlatformCountsFromTheNextRequest(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.ErrorIs(t, a.getsStackOne("pat"), app.ErrNotFound)

	require.NoError(t, a.assignPlatformRole("ada", "pat", "viewer")(t.Context(), a.store))

	assert.NoError(t, a.getsStackOne("pat"))
}

// @openspec backend/auth/roles#a-stack-created-later
func TestARoleOnThePlatformCountsOnAStackCreatedLater(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.NoError(t, a.assignPlatformRole("ada", "pat", "viewer")(t.Context(), a.store))

	require.NoError(t, a.createStackTwo())

	assert.NoError(t, a.getsStack("pat", "stack-2"))
}

// @openspec backend/auth/roles#a-role-is-taken-away
func TestARoleTakenAwayOnAStackStopsCountingAtTheNextRequest(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.NoError(t, a.getsStackOne("vera"))

	require.NoError(t, a.serviceOver(a.store).RevokeStackRole(as(t.Context(), "olive"), app.RevokeStackRoleCommand{TenantID: tenantA, StackID: "stack-1", UserSub: "vera"}))

	assert.ErrorIs(t, a.getsStackOne("vera"), app.ErrNotFound)
}

// @openspec backend/auth/roles#a-role-is-taken-away
func TestARoleTakenAwayOnThePlatformStopsCountingAtTheNextRequest(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.NoError(t, a.assignPlatformRole("ada", "pat", "viewer")(t.Context(), a.store))
	require.NoError(t, a.getsStackOne("pat"))

	require.NoError(t, a.revokePlatformRole("ada", "pat")(t.Context(), a.store))

	assert.ErrorIs(t, a.getsStackOne("pat"), app.ErrNotFound)
}

// @openspec backend/auth/roles#a-role-is-lowered
func TestALoweredRoleAllowsOnlyWhatTheNewOneDoesFromTheNextRequest(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	listsGrants := func() error {
		_, err := a.serviceOver(a.store).ListStackGrants(as(t.Context(), "pat"), app.ListStackGrantsCommand{TenantID: tenantA, StackID: "stack-1"})
		return err
	}
	a.assignOnStackOne("pat", "owner")
	require.NoError(t, listsGrants())

	a.assignOnStackOne("pat", "viewer")

	assert.ErrorIs(t, listsGrants(), app.ErrForbidden)
	assert.NoError(t, a.getsStackOne("pat"))
}
