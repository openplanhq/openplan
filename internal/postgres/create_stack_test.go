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

type nextStackID domain.StackID

func (id nextStackID) NewStackID() domain.StackID { return domain.StackID(id) }

func (a access) createStack(id domain.StackID, name, slug string) error {
	service := a.serviceOver(a.store)
	service.StackIDs = nextStackID(id)
	_, err := service.CreateStack(as(a.t.Context(), "ada"), app.CreateStackCommand{TenantID: tenantA, Name: name, Slug: slug})
	return err
}

func (a access) createStackTwo() error { return a.createStack("stack-2", "Billing", "") }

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

// The name is what was sent, so the reason is on it, and says both ways out.
// @openspec ui/create-stack#a-name-too-close-to-another-stacks
func TestCreatingAStackWhoseNameGivesATakenSlugSaysHowToGetAnother(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.NoError(t, a.createStackTwo())

	err := a.createStack("stack-3", "billing", "")

	var fieldErr *app.FieldError
	require.ErrorAs(t, err, &fieldErr)
	assert.Equal(t, []string{"name"}, fieldErr.Path)
	assert.Equal(t, `Another stack already uses the slug "billing", made from this name. Choose another name, or give a slug.`, fieldErr.Message)
}

// @openspec ui/create-stack#a-slug-another-stack-has
func TestCreatingAStackWithATakenSlugSaysSoOfTheSlug(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	require.NoError(t, a.createStackTwo())

	err := a.createStack("stack-3", "Invoices", "billing")

	var fieldErr *app.FieldError
	require.ErrorAs(t, err, &fieldErr)
	assert.Equal(t, []string{"slug"}, fieldErr.Path)
	assert.Equal(t, "Another stack already uses this slug.", fieldErr.Message)
	assert.Zero(t, a.count(`select count(*) from stacks where id = 'stack-3'`))
}
