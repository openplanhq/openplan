package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// A stack and its creator's role on it are saved in one transaction. That is
// one claim about two systems sharing a commit, so these run on withAccess's
// real store and real OpenFGA datastore. ada, a platform admin, creates
// stack-2.

type stackTwo struct{}

func (stackTwo) NewStackID() domain.StackID { return "stack-2" }

func (a access) createStackTwo() error {
	service := a.serviceOver(a.store)
	service.StackIDs = stackTwo{}
	_, err := service.CreateStack(as(a.t.Context(), "ada"), app.CreateStackCommand{TenantID: tenantA, Name: "Billing"})
	return err
}

func stackTwoObject(t *testing.T) authorization.Object {
	t.Helper()
	object, err := authorization.ObjectFromID(authorization.TypeStack, "stack-2")
	require.NoError(t, err)
	return object
}

// @openspec backend/auth/changing-access#a-new-stack
func TestACreatedStackIsOwnedByItsCreator(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	require.NoError(t, a.createStackTwo())

	assert.Equal(t, 1, a.count(`select count(*) from stacks where id = 'stack-2'`))
	grants, err := a.auth.ListGrants(t.Context(), stackTwoObject(t))
	require.NoError(t, err)
	assert.Equal(t, []authorization.Grant{a.grant("ada", stackTwoObject(t), authorization.RelationOwner)}, grants)
}

// @openspec backend/auth/changing-access#the-owner-cant-be-saved
func TestAStackWhoseOwnerCannotBeSavedIsNotCreated(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	// OpenFGA refuses a write that holds something it already has: here the
	// creator's role on the stack.
	require.NoError(t, a.auth.Grant(t.Context(), a.grant("ada", stackTwoObject(t), authorization.RelationOwner)))

	require.Error(t, a.createStackTwo())

	assert.Zero(t, a.count(`select count(*) from stacks where id = 'stack-2'`))
}
