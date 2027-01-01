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

// @openspec backend/stacks/changing#another-stacks-slug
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

// @openspec backend/stacks/changing#its-own-slug-again
func TestAStacksOwnSlugIsNoClash(t *testing.T) {
	t.Parallel()
	a := withAccess(t)

	require.NoError(t, a.update(t.Context(), a.store, app.UpdateStackCommand{Slug: new("web"), Name: new("Website")}))

	assert.Equal(t, "web", a.stackOne().Slug)
}

// The second change waits for the first, and is made to the stack as the first
// left it.
// @openspec backend/stacks/changing#two-people-at-once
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

// What the stack has made stays where it is. Below, stack-1 has st-web from
// before, and an install of its own made through the service as olive, when the
// stack was "web"; then it becomes "Billing", with the slug billing.

type nextInstall domain.StackTemplateID

func (id nextInstall) NewStackTemplateID() domain.StackTemplateID { return domain.StackTemplateID(id) }

// installs puts the template on stack-1 once more, and returns the workspace
// it got.
func (a access) installs(id domain.StackTemplateID) string {
	a.t.Helper()
	service := a.openplan()
	service.StackTemplateInstaller, service.StackTemplateIDs = a.store, nextInstall(id)
	_, err := service.AddTemplateToStack(as(a.t.Context(), "olive"), app.AddTemplateToStackCommand{
		TenantID: tenantA, StackID: "stack-1", TemplateRevisionID: desiredRevision, Key: string(id), ConfigJSON: []byte(`{}`),
	})
	require.NoError(a.t, err)
	return a.seen(tenantA, id).WorkspaceName
}

func (a access) becomesBilling() {
	a.t.Helper()
	require.NoError(a.t, a.update(a.t.Context(), a.store, app.UpdateStackCommand{Name: new("Billing")}))
	require.Equal(a.t, "billing", a.stackOne().Slug)
}

// handedWorkspace is the workspace the one piece of queued work tells the
// executor to run Terraform in. The run's row names it too, but no workflow
// reads it there.
func (a access) handedWorkspace() (name string) {
	a.t.Helper()
	require.NoError(a.t, a.pool.QueryRow(a.t.Context(), `select payload->>'WorkspaceName' from work_queue`).Scan(&name))
	return name
}

// The workspace is where a template's state is: in another one, the next plan
// would find nothing and ask to create it all again.
// @openspec backend/stacks/changing#a-template-already-on-the-stack
func TestATemplateKeepsItsWorkspaceWhenItsStackGetsAnotherSlug(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		lifecycle   domain.StackTemplateLifecycle
		operation   domain.OperationType
		autoApprove bool
	}{
		"a plan":                            {domain.StackTemplateActive, domain.OperationPlan, false},
		"an apply":                          {domain.StackTemplateActive, domain.OperationApply, false},
		"an apply that skips approval":      {domain.StackTemplateActive, domain.OperationApply, true},
		"a destroy":                         {domain.StackTemplateActive, domain.OperationDestroy, false},
		"a destroy again, after one failed": {domain.StackTemplateFailed, domain.OperationDestroy, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)
			require.Equal(t, "meg_web_00000001", a.installs("st-00000001"))
			a.exec(`update stack_templates set lifecycle = $1 where id = 'st-00000001'`, tc.lifecycle)
			a.becomesBilling()

			run, err := a.openplan().StartTemplateRun(as(t.Context(), "olive"), app.StartTemplateRunCommand{
				TenantID: tenantA, StackTemplateID: "st-00000001", Operation: tc.operation, AutoApprove: tc.autoApprove,
			})

			require.NoError(t, err)
			assert.Equal(t, "meg_web_00000001", a.handedWorkspace())
			assert.Equal(t, "meg_web_00000001", run.WorkspaceName)
			assert.Equal(t, "meg_web_00000001", a.seen(tenantA, "st-00000001").WorkspaceName)
		})
	}
}

// @openspec backend/stacks/changing#a-template-already-on-the-stack
func TestAPlanIsAppliedInTheWorkspaceItWasMadeIn(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.planWaits()
	a.exec(`update template_runs set workspace_name = 'meg_web_12345678' where id = $1`, waitingRun)
	a.becomesBilling()

	_, err := a.openplan().ApproveRun(as(t.Context(), "olive"), app.ApproveRunCommand{TenantID: tenantA, RunID: waitingRun})

	require.NoError(t, err)
	assert.Equal(t, "meg_web_12345678", a.handedWorkspace())
}

// @openspec backend/stacks/changing#a-template-added-afterwards
func TestATemplateAddedAfterwardsIsNamedAfterTheNewSlug(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.becomesBilling()

	assert.Equal(t, "meg_billing_00000002", a.installs("st-00000002"))
}

type nextConnection struct{}

func (nextConnection) NewAWSConnectionID() domain.AWSConnectionID { return "conn-1" }

// The roles are made in AWS under the names the connection was started with:
// its link may be open in someone's browser, whatever the stack is called by
// the time someone says the roles are there.
// @openspec backend/stacks/changing#aws-roles-already-made
func TestAnAWSConnectionKeepsItsRolesWhenItsStackGetsAnotherName(t *testing.T) {
	t.Parallel()
	for name, startedAgain := range map[string]bool{"started once": false, "started again after the change": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := withAccess(t)
			service := a.openplan()
			service.AWSConnections, service.AWSConnectionIDs = a.store, nextConnection{}
			scope := app.AWSConnectionScope{TenantID: tenantA, Scope: domain.CredentialScopeStack, StackID: "stack-1"}
			start := func() domain.AWSConnection {
				view, err := service.StartAWSConnection(as(t.Context(), "olive"), app.StartAWSConnectionCommand{
					AWSConnectionScope: scope, AccountID: "111111111111",
					PlanPolicyARNs:  []string{"arn:aws:iam::aws:policy/ReadOnlyAccess"},
					ApplyPolicyARNs: []string{"arn:aws:iam::aws:policy/PowerUserAccess"},
				})
				require.NoError(t, err)
				return view.Connection
			}
			started := start()
			require.Contains(t, started.PlanRoleName, "openplan-web-")
			a.becomesBilling()
			if startedAgain {
				assert.Equal(t, started.CloudFormationStack, start().CloudFormationStack)
			}
			_, err := service.ConfirmAWSConnection(as(t.Context(), "olive"), scope)
			require.NoError(t, err)

			// What a run signs in with.
			connected, _, err := a.store.ConnectedAWSConnectionsForStackTemplate(t.Context(), tenantA, webTemplate)

			require.NoError(t, err)
			assert.Equal(t, started.PlanRoleARN(), connected.PlanRoleARN())
			assert.Equal(t, started.ApplyRoleARN(), connected.ApplyRoleARN())
		})
	}
}
