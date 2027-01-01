package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
)

// Changing a stack's name, slug and tags, by the app service over this store.
// stack-1 is "web", its slug the name's; olive owns it.

// update is olive's change of stack-1, over store.
func (a access) update(ctx context.Context, store *postgres.Store, command app.UpdateStackCommand) error {
	command.TenantID, command.StackID = tenantA, "stack-1"
	_, err := a.serviceOver(store).UpdateStack(as(ctx, "olive"), command)
	return err
}

func (a access) stackOne() domain.Stack {
	a.t.Helper()
	stack, err := a.store.GetStack(a.t.Context(), tenantA, "stack-1")
	require.NoError(a.t, err)
	return stack
}

func TestAStackCannotTakeAnothersSlug(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		command app.UpdateStackCommand
		field   string
		message string
	}{
		"given": {app.UpdateStackCommand{Slug: new("billing")}, "slug", "Another stack already uses this slug."},
		"from its new name": {app.UpdateStackCommand{Name: new("billing")}, "name",
			`Another stack already uses the slug "billing", made from this name. Choose another name, or give a slug.`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)
			require.NoError(t, a.createStackTwo())
			before := a.stackOne()

			err := a.update(t.Context(), a.store, tc.command)

			require.ErrorIs(t, err, app.ErrDuplicateStackSlug)
			var fieldErr *app.FieldError
			require.ErrorAs(t, err, &fieldErr)
			assert.Equal(t, []string{tc.field}, fieldErr.Path)
			assert.Equal(t, tc.message, fieldErr.Message)
			assert.Equal(t, before, a.stackOne())
		})
	}
}

func TestAStacksOwnSlugIsNoClash(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	require.NoError(t, a.update(t.Context(), a.store, app.UpdateStackCommand{Slug: new("web"), Name: new("Website")}))

	assert.Equal(t, "web", a.stackOne().Slug)
}

// The second change waits for the first, and is made to the stack as the first
// left it.
func TestTwoChangesOfAStackAtOnceBothStay(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	commit := a.holdOpen(func(ctx context.Context, repo app.TxRepo) error {
		_, err := repo.UpdateStack(ctx, tenantA, "stack-1", func(stack domain.Stack) (domain.Stack, error) {
			stack.Name = "Billing"
			return stack, nil
		})
		return err
	})
	outcome := a.racing(func(ctx context.Context, store *postgres.Store) error {
		return a.update(ctx, store, app.UpdateStackCommand{Tags: &map[string]string{"env": "prod"}})
	})

	require.NoError(t, commit())
	require.NoError(t, outcome())

	assert.Equal(t, "Billing", a.stackOne().Name)
	assert.Equal(t, map[string]string{"env": "prod"}, a.stackOne().Tags)
}

func TestAChangeThatMeetsADeleteFindsNoStack(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	commit := a.holdOpen(func(ctx context.Context, repo app.TxRepo) error {
		return repo.DeleteStack(ctx, deleteOf(tenantA))
	})
	outcome := a.racing(func(ctx context.Context, store *postgres.Store) error {
		return a.update(ctx, store, app.UpdateStackCommand{Name: new("Billing")})
	})

	require.NoError(t, commit())

	require.ErrorIs(t, outcome(), app.ErrNotFound)
	assert.Equal(t, 1, a.count(`select count(*) from stacks where id = 'stack-1' and name = 'web' and deleted_at is not null`))
}

// When a stack was last active is what Stacks lists it by, and a change of its
// name isn't activity.
func TestAChangeOfAStackWritesItsNameSlugAndTagsAlone(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	rest := func() (found string) {
		require.NoError(t, a.pool.QueryRow(t.Context(), `
			select jsonb_build_array(
				(select to_jsonb(s) - 'name' - 'slug' - 'tags_json' from stacks s where id = 'stack-1'),
				(select jsonb_agg(activity) from stack_activity activity),
				(select jsonb_agg(install) from stack_templates install))::text`).Scan(&found))
		return found
	}
	before := rest()

	require.NoError(t, a.update(t.Context(), a.store, app.UpdateStackCommand{Name: new("Billing"), Slug: new("bill"), Tags: &map[string]string{"env": "prod"}}))

	assert.Equal(t, "bill", a.stackOne().Slug)
	assert.JSONEq(t, before, rest())
}
