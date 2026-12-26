package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/bootstrap"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
)

// Deleting a stack takes everyone's way into it, in the transaction that
// deletes it. That is one claim about two systems sharing a commit, so these
// run the app service over this store and the real OpenFGA datastore, on one
// database.
//
// stack-1 has st-web, planned once and never applied, and a secret. Olive owns
// it, vera views it, ada is a platform admin and rita is root.

type access struct {
	fixture
	auth      *authorization.Authorization
	storeName string // OpenFGA's store
}

func withAccess(t *testing.T) access {
	t.Helper()
	config := postgrestest.Config(t)
	// OpenFGA's tables are in public, whatever schema the pool is on (see
	// authorization.New), so the pool finds the app's in the test's schema and
	// OpenFGA's behind it. Every test has an OpenFGA store of its own.
	require.NoError(t, authorization.Migrate(t.Context(), os.Getenv(postgrestest.DSNVariable)))
	schema := config.RuntimeParams["search_path"]
	config.RuntimeParams["search_path"] = schema + ", public"
	pool := poolOnSchema(t, config)
	require.NoError(t, postgres.Migrate(t.Context(), pool))
	auth, err := authorization.New(t.Context(), pool, schema)
	require.NoError(t, err)
	t.Cleanup(auth.Close)

	a := access{fixture: fixture{t: t, pool: pool, store: postgres.NewStore(pool)}, auth: auth, storeName: schema}
	a.stackTemplate(tenantA, webTemplate)
	a.ranOn(domain.OperationPlan, domain.TemplateRunCompleted, map[domain.RunPhase][]domain.TemplateRunStep{
		domain.RunPhasePlan: {domain.TemplateRunStepPlanning},
	})
	a.templateCredential("cred-web", webTemplate, "TF_VAR_password", 0)
	a.exec(`insert into users (sub, display_name, email, first_seen_at, last_seen_at) values
		('pat', 'Pat', 'pat@example.com', now(), now()), ('ada', 'Ada', 'ada@example.com', now(), now())`)

	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, a.stackObject(), authorization.RelationParent)
	require.NoError(t, err)
	root, err := authorization.NewStructuralRelationship(a.subject("rita"), authorization.Platform, authorization.RelationRoot)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(t.Context(), parent))
	require.NoError(t, auth.Grant(t.Context(), root))
	require.NoError(t, bootstrap.SeedCatalog(t.Context(), auth, tenantA, []domain.Stack{{ID: "stack-1"}}))
	require.NoError(t, auth.Grant(t.Context(),
		a.grant("olive", a.stackObject(), authorization.RelationOwner),
		a.grant("vera", a.stackObject(), authorization.RelationViewer),
		a.grant("ada", authorization.Platform, authorization.RelationAdmin),
	))
	return a
}

func (a access) subject(sub string) authorization.Subject {
	a.t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(a.t, err)
	return subject
}

func (a access) stackObject() authorization.Object {
	a.t.Helper()
	object, err := authorization.ObjectFromID(authorization.TypeStack, "stack-1")
	require.NoError(a.t, err)
	return object
}

func (a access) grant(sub string, object authorization.Object, relation authorization.Relation) authorization.Grant {
	a.t.Helper()
	grant, err := authorization.NewGrant(a.subject(sub), object, relation)
	require.NoError(a.t, err)
	return grant
}

// serviceOver is the app service with store behind every repository a stack's
// reads, roles and delete use.
func (a access) serviceOver(store *postgres.Store) *app.Service {
	return app.NewService(app.Service{
		Authorization: a.auth, Work: store, Stacks: store, StackTemplates: store, TemplateRuns: store,
		TemplateRevisions: store, Templates: store, Audit: store, Users: store,
	})
}

// catalogPlaces is how often the template catalog names stack-1's members.
func (a access) catalogPlaces() int {
	a.t.Helper()
	return a.count(`select count(*) from tuple where store = $1 and object_type = 'catalog' and _user = 'stack:stack-1#member'`, a.auth.StoreID())
}

// roles are who holds a role on stack-1.
func (a access) roles() []string {
	a.t.Helper()
	grants, err := a.auth.ListGrants(a.t.Context(), a.stackObject())
	require.NoError(a.t, err)
	held := []string{}
	for _, grant := range grants {
		held = append(held, grant.Subject().ID()+"="+grant.Relation().String())
	}
	return held
}

func as(ctx context.Context, sub string) context.Context {
	return authentication.ContextWithPrincipal(ctx, authentication.Principal{Subject: sub})
}

func deleteAsOlive(ctx context.Context, service *app.Service) error {
	return service.DeleteStack(as(ctx, "olive"), app.DeleteStackCommand{TenantID: tenantA, StackID: "stack-1"})
}

func TestADeletedStackIsNotThereForAnyone(t *testing.T) {
	t.Parallel()
	reads := map[string]func(context.Context, *app.Service) error{
		"the stack": func(ctx context.Context, service *app.Service) error {
			_, err := service.GetStack(ctx, app.GetStackCommand{TenantID: tenantA, StackID: "stack-1"})
			return err
		},
		"its install's runs": func(ctx context.Context, service *app.Service) error {
			_, err := service.ListTemplateRuns(ctx, app.ListTemplateRunsCommand{
				TenantID: tenantA, StackTemplateID: webTemplate, Page: app.PageRequest{Limit: 10},
			})
			return err
		},
		"its run": func(ctx context.Context, service *app.Service) error {
			_, err := service.GetTemplateRun(ctx, app.GetTemplateRunCommand{TenantID: tenantA, RunID: webRun})
			return err
		},
	}
	a := withAccess(t)
	service := a.serviceOver(a.store)
	require.NoError(t, deleteAsOlive(t.Context(), service))

	for _, sub := range []string{"olive", "vera", "ada", "rita"} {
		for name, read := range reads {
			t.Run(sub+" reads "+name, func(t *testing.T) {
				assert.ErrorIs(t, read(as(t.Context(), sub), service), app.ErrNotFound)
			})
		}
		t.Run(sub+" lists stacks", func(t *testing.T) {
			page, err := service.ListStacks(as(t.Context(), sub), app.ListStacksCommand{TenantID: tenantA, Page: app.PageRequest{Limit: 10}})
			require.NoError(t, err)
			assert.Empty(t, page.Items)
		})
	}
}

func TestADeletedStacksPeopleLoseTheTemplates(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.serviceOver(a.store)
	listTemplates := func(sub string) error {
		_, err := service.ListTemplates(as(t.Context(), sub), app.ListTemplatesCommand{TenantID: tenantA, Page: app.PageRequest{Limit: 10}})
		return err
	}
	require.NoError(t, listTemplates("vera"))

	require.NoError(t, deleteAsOlive(t.Context(), service))

	assert.ErrorIs(t, listTemplates("vera"), app.ErrForbidden)
	assert.NoError(t, listTemplates("ada"), "a platform admin reads them whatever stacks there are")
	assert.Zero(t, a.catalogPlaces())
}

func TestADeleteThatCannotBeAuditedChangesNothing(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.exec(`alter table security_audit_log rename to security_audit_log_gone`)

	require.Error(t, deleteAsOlive(t.Context(), a.serviceOver(a.store)))

	assert.Equal(t, 1, a.count(`select count(*) from stacks where deleted_at is null`))
	assert.Equal(t, 1, a.count(`select count(*) from scoped_credentials`))
	assert.Equal(t, []string{"olive=owner", "vera=viewer"}, a.roles())
	assert.Equal(t, 1, a.catalogPlaces())
	adminStillViews, err := a.auth.Can(t.Context(), "ada", authorization.RelationCanView, a.stackObject())
	require.NoError(t, err)
	assert.True(t, adminStillViews)
}

func TestARoleGrantedAsTheStackIsDeletedIsNotFoundAndLeavesNoAccess(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	commit := a.holdOpen(func(ctx context.Context, repo app.TxRepo) error { return repo.DeleteStack(ctx, deleteOf(tenantA)) })
	outcome := a.racing(func(ctx context.Context, store *postgres.Store) error {
		_, err := a.serviceOver(store).AssignStackRole(as(ctx, "olive"), app.AssignStackRoleCommand{
			TenantID: tenantA, StackID: "stack-1", UserSub: "pat", Role: "owner",
		})
		return err
	})

	require.NoError(t, commit())

	require.ErrorIs(t, outcome(), app.ErrNotFound)
	assert.NotContains(t, a.roles(), "pat=owner")
}

func TestARoleRevokedAsTheStackIsDeletedIsNotFound(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	commit := a.holdOpen(func(ctx context.Context, repo app.TxRepo) error { return repo.DeleteStack(ctx, deleteOf(tenantA)) })
	outcome := a.racing(func(ctx context.Context, store *postgres.Store) error {
		return a.serviceOver(store).RevokeStackRole(as(ctx, "olive"), app.RevokeStackRoleCommand{
			TenantID: tenantA, StackID: "stack-1", UserSub: "vera",
		})
	})

	require.NoError(t, commit())

	assert.ErrorIs(t, outcome(), app.ErrNotFound)
}

func TestADeleteWaitsForARoleBeingGrantedAndTakesItToo(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	commit := a.holdOpen(func(ctx context.Context, repo app.TxRepo) error {
		if err := repo.HoldStack(ctx, tenantA, "stack-1"); err != nil {
			return err
		}
		return a.auth.Grant(ctx, a.grant("pat", a.stackObject(), authorization.RelationOwner))
	})
	outcome := a.racing(func(ctx context.Context, store *postgres.Store) error {
		return deleteAsOlive(ctx, a.serviceOver(store))
	})

	require.NoError(t, commit())

	require.NoError(t, outcome())
	assert.Empty(t, a.roles())
}
