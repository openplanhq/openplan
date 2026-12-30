package app_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Operations that name a stack by id must find it in the request's tenant
// before asking OpenFGA, whose tuples carry no tenant (#741). stack-3 belongs
// to tenant-2 (givenThreeStacks); every call here is made in the fixture's
// tenant, by someone OpenFGA would let act on stack-3.

const ledgerOwner = "oscar"

// stackOperations is every operation that takes a stack id from the caller,
// aimed at stack from the fixture's tenant.
var stackOperations = []struct {
	name string
	call func(ctx context.Context, s *app.Service, stack domain.StackID) error
}{
	{"list stack grants", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.ListStackGrants(ctx, app.ListStackGrantsCommand{TenantID: apptest.Tenant, StackID: stack})
		return err
	}},
	{"search users for a stack", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.SearchUsers(ctx, app.SearchUsersCommand{TenantID: apptest.Tenant, StackID: stack, Query: "pat", Page: firstPage})
		return err
	}},
	{"list stack credentials", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.ListCredentials(ctx, app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: stack})
		return err
	}},
	{"list the stack's template credentials", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.ListStackTemplateCredentials(ctx, apptest.Tenant, stack)
		return err
	}},
	{"list the stack's template aws connections", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.ListStackTemplateAWSConnections(ctx, apptest.Tenant, stack)
		return err
	}},
	{"assign a stack role", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: stack, UserSub: "pat", Role: "owner"})
		return err
	}},
	{"revoke a stack role", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		return s.RevokeStackRole(ctx, app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: stack, UserSub: ledgerOwner})
	}},
	{"create a stack credential", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.CreateCredential(ctx, app.CreateCredentialCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: stack, Name: "TOKEN", Value: "s3cr3t"})
		return err
	}},
	{"delete a stack credential", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		return s.DeleteCredential(ctx, app.DeleteCredentialCommand{TenantID: apptest.Tenant, StackID: stack, CredentialID: "cred-ledger"})
	}},
	{"add a template to the stack", func(ctx context.Context, s *app.Service, stack domain.StackID) error {
		_, err := s.AddTemplateToStack(ctx, app.AddTemplateToStackCommand{TenantID: apptest.Tenant, StackID: stack, TemplateRevisionID: apptest.RevisionID, ConfigJSON: json.RawMessage(`{}`)})
		return err
	}},
}

// givenAnotherTenantsStack is the three stacks, stack-3 owned by ledgerOwner
// and holding a credential of its own, and pat signed in so a role could be
// assigned to them.
func givenAnotherTenantsStack(w *apptest.World) {
	givenThreeStacks(w)
	w.GivenRevision(apptest.RevisionID, apptest.SizeVariable)
	w.GrantOn(ledgerOwner, "stack-3", authorization.RelationOwner)
	w.Store.Users["pat"] = app.UserProfile{Sub: "pat", DisplayName: "Pat", Email: "pat@example.com"}
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{
		ID: "cred-ledger", TenantID: otherTenant, StackID: "stack-3", Name: "TOKEN", Ciphertext: "sealed", CreatedAt: apptest.Now,
	})
}

func TestStackOperation_AnotherTenantsStackIsNotFoundToItsOwner(t *testing.T) {
	for _, op := range stackOperations {
		t.Run(op.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenAnotherTenantsStack(w)

			err := op.call(apptest.As(ledgerOwner), w.Service, "stack-3")

			require.ErrorIs(t, err, app.ErrNotFound)
		})
	}
}

// A platform admin reaches every stack through OpenFGA's parent link, and the
// platform is one per deployment, so it spans tenants: the tenant lookup is
// what stops them.
// @openspec backend/auth/visibility#something-of-another-tenants
func TestStackOperation_AnotherTenantsStackIsNotFoundToAPlatformAdmin(t *testing.T) {
	for _, op := range stackOperations {
		t.Run(op.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenAnotherTenantsStack(w)
			w.GrantPlatform(admin, authorization.RelationAdmin)

			err := op.call(apptest.As(admin), w.Service, "stack-3")

			require.ErrorIs(t, err, app.ErrNotFound)
		})
	}
}

// Another tenant's stack and a stack that doesn't exist get the same answer,
// even for a platform viewer whom OpenFGA lets see every stack, so no id in
// another tenant can be told to exist. Checking before the tenant lookup
// answered ErrForbidden here, and ErrNotFound for the missing one.
// @openspec backend/auth/visibility#something-of-another-tenants
func TestStackOperation_AnotherTenantsStackAnswersLikeAMissingOne(t *testing.T) {
	for _, op := range stackOperations {
		t.Run(op.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenAnotherTenantsStack(w)
			w.GrantPlatform("vera", authorization.RelationViewer)

			another := op.call(apptest.As("vera"), w.Service, "stack-3")
			missing := op.call(apptest.As("vera"), w.Service, "stack-nope")

			require.ErrorIs(t, another, app.ErrNotFound)
			assert.Equal(t, missing.Error(), another.Error())
		})
	}
}

// A role on one stack is no role on another in the same tenant: each
// operation authorizes the stack it was given, not one the caller can reach.
// @openspec backend/auth/changing-access#someone-who-doesnt-manage-a-stacks-access
func TestStackOperation_ARoleOnASiblingStackIsNoRoleHere(t *testing.T) {
	for _, op := range stackOperations {
		t.Run(op.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenAnotherTenantsStack(w)
			w.GrantStack(ledgerOwner, authorization.RelationOwner)

			err := op.call(apptest.As(ledgerOwner), w.Service, "stack-2")

			require.ErrorIs(t, err, app.ErrNotFound)
		})
	}
}

// A refused write is recorded against the stack it was aimed at.
func TestGuardedStackWrite_RefusalRecordsTheStackItWasAimedAt(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAnotherTenantsStack(w)
	w.GrantStack("vic", authorization.RelationViewer)

	_, err := w.Service.AssignStackRole(apptest.As("vic"), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "pat", Role: "owner"})

	require.ErrorIs(t, err, app.ErrForbidden)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, apptest.StackID, w.Store.Audit[0].StackID)
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAssignStackRole_OnAnotherTenantsStackGrantsNothing(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAnotherTenantsStack(w)

	_, _ = w.Service.AssignStackRole(apptest.As(ledgerOwner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: "stack-3", UserSub: "pat", Role: "owner"})

	assert.Equal(t, []authorization.Subject{apptest.SubjectOf(t, ledgerOwner)}, granteesOf(t, w, "stack-3"))
}

// The role revoked is pat's, not the owner's: revoking the last owner is
// refused for its own reason, which would pass this test whatever the tenant.
// @openspec backend/auth/visibility#something-of-another-tenants
func TestRevokeStackRole_OnAnotherTenantsStackRevokesNothing(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAnotherTenantsStack(w)
	w.GrantOn("pat", "stack-3", authorization.RelationViewer)

	_ = w.Service.RevokeStackRole(apptest.As(ledgerOwner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: "stack-3", UserSub: "pat"})

	assert.ElementsMatch(t, []authorization.Subject{apptest.SubjectOf(t, ledgerOwner), apptest.SubjectOf(t, "pat")}, granteesOf(t, w, "stack-3"))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestCreateCredential_OnAnotherTenantsStackStoresNothing(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAnotherTenantsStack(w)

	_, _ = w.Service.CreateCredential(apptest.As(ledgerOwner), app.CreateCredentialCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: "stack-3", Name: "TOKEN", Value: "s3cr3t"})

	assert.Len(t, w.Store.Credentials, 1, "only stack-3's own credential")
}

// granteesOf is the subjects holding a role on stack, read from OpenFGA.
func granteesOf(t *testing.T, w *apptest.World, stack domain.StackID) []authorization.Subject {
	t.Helper()
	grants, err := w.Auth.ListGrants(context.Background(), apptest.StackObjectOf(t, stack))
	require.NoError(t, err)
	subjects := []authorization.Subject{}
	for _, grant := range grants {
		subjects = append(subjects, grant.Subject())
	}
	return subjects
}
