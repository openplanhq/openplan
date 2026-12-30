package app_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Role changes keep a stack reachable and openplan administrable: a stack's
// last owner and the platform's last admin can't be demoted or removed, and
// only someone who has signed in can be granted a role.

// soleOwnerWorld is the fixture's stack with olive as its only owner and pat,
// who has signed in, as a viewer.
func soleOwnerWorld(t *testing.T) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.SignedIn(owner, "Olive")
	w.SignedIn("pat", "Pat")
	w.GrantStack(owner, authorization.RelationOwner)
	w.GrantStack("pat", authorization.RelationViewer)
	return w
}

// @openspec backend/auth/changing-access#the-only-owner
// @openspec ui/access#the-only-owner-or-the-only-admin
func TestAssignStackRole_DemotingTheLastOwnerIsRefused(t *testing.T) {
	w := soleOwnerWorld(t)
	grants := w.StackGrants()

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner, Role: "viewer"})

	require.ErrorIs(t, err, app.ErrLastOwner)
	assert.Equal(t, grants, w.StackGrants())
}

func TestAssignStackRole_DemotingTheLastOwnerIsAuditedAsLastOwner(t *testing.T) {
	w := soleOwnerWorld(t)

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner, Role: "viewer"})

	require.Error(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, domain.AuditReasonLastOwner, w.Store.Audit[0].Reason)
}

// @openspec backend/auth/changing-access#the-only-owner
// @openspec ui/access#the-only-owner-or-the-only-admin
func TestRevokeStackRole_RemovingTheLastOwnerIsRefused(t *testing.T) {
	w := soleOwnerWorld(t)
	grants := w.StackGrants()

	err := w.Service.RevokeStackRole(apptest.As(owner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner})

	require.ErrorIs(t, err, app.ErrLastOwner)
	assert.Equal(t, grants, w.StackGrants())
}

func TestRevokeStackRole_RemovingTheLastOwnerIsAuditedAsLastOwner(t *testing.T) {
	w := soleOwnerWorld(t)

	err := w.Service.RevokeStackRole(apptest.As(owner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner})

	require.Error(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, domain.AuditReasonLastOwner, w.Store.Audit[0].Reason)
}

// A person can hold two roles on a stack after concurrent grant writes
// (#422). Grants are listed by relation name, so approver and viewer each sit
// on the side of owner that one sampled role would have missed it from.

func TestAssignStackRole_DemotingTheLastOwnerWhoAlsoHoldsApproverIsRefused(t *testing.T) {
	w := soleOwnerWorld(t)
	w.GrantStack(owner, authorization.RelationApprover)
	grants := w.StackGrants()

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner, Role: "viewer"})

	require.ErrorIs(t, err, app.ErrLastOwner)
	assert.Equal(t, grants, w.StackGrants())
}

func TestRevokeStackRole_RemovingTheLastOwnerWhoAlsoHoldsViewerIsRefused(t *testing.T) {
	w := soleOwnerWorld(t)
	w.GrantStack(owner, authorization.RelationViewer)
	grants := w.StackGrants()

	err := w.Service.RevokeStackRole(apptest.As(owner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner})

	require.ErrorIs(t, err, app.ErrLastOwner)
	assert.Equal(t, grants, w.StackGrants())
}

// The audit records the highest role such a person held, the access the
// change took away, not whichever role the listing happened to put first.

func TestAssignStackRole_PersonHoldingTwoRolesIsAuditedWithTheHigher(t *testing.T) {
	// approver is listed before owner, and owner is the higher.
	w := soleOwnerWorld(t)
	w.GrantStack(owner, authorization.RelationApprover)

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner, Role: "owner"})

	require.NoError(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, "owner", w.Store.Audit[0].OldRole)
}

func TestRevokeStackRole_PersonHoldingTwoRolesIsAuditedWithTheHigher(t *testing.T) {
	// viewer is listed after owner, and owner is the higher.
	w := soleOwnerWorld(t)
	w.GrantStack("oscar", authorization.RelationOwner)
	w.GrantStack(owner, authorization.RelationViewer)

	err := w.Service.RevokeStackRole(apptest.As(owner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner})

	require.NoError(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, "owner", w.Store.Audit[0].OldRole)
}

func TestAssignPlatformRole_PersonHoldingTwoRolesIsAuditedWithTheHigher(t *testing.T) {
	// The platform's ladder is viewer < editor < admin.
	w := apptest.NewWorld(t)
	w.SignedIn("pat", "Pat")
	w.GrantPlatform("ada", authorization.RelationAdmin)
	w.GrantPlatform("pat", authorization.RelationViewer)
	w.GrantPlatform("pat", authorization.RelationEditor)

	_, err := w.Service.AssignPlatformRole(apptest.As("ada"), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "pat", Role: "admin"})

	require.NoError(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, "editor", w.Store.Audit[0].OldRole)
}

func TestRevokePlatformRole_PersonHoldingTwoRolesIsAuditedWithTheHigher(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GrantPlatform("ada", authorization.RelationAdmin)
	w.GrantPlatform("pat", authorization.RelationViewer)
	w.GrantPlatform("pat", authorization.RelationEditor)

	err := w.Service.RevokePlatformRole(apptest.As("ada"), app.RevokePlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "pat"})

	require.NoError(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, "editor", w.Store.Audit[0].OldRole)
}

// soleAdminWorld has ada as the platform's only admin, and pat, who has signed
// in too, with no role.
func soleAdminWorld(t *testing.T) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.SignedIn("ada", "Ada")
	w.SignedIn("pat", "Pat")
	w.GrantPlatform("ada", authorization.RelationAdmin)
	return w
}

// lastAdminRefusals are the ways ada can try to give up the only admin role
// there is, with the event each refusal records.
var lastAdminRefusals = map[string]struct {
	change func(*app.Service) error
	event  domain.SecurityAuditEvent
}{
	"demoting": {
		change: func(s *app.Service) error {
			_, err := s.AssignPlatformRole(apptest.As("ada"), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "ada", Role: "viewer"})
			return err
		},
		event: domain.SecurityAuditEvent{
			ActorSubject: "ada", Action: domain.AuditActionGrant, TargetUser: "ada", TenantID: apptest.Tenant,
			OldRole: "admin", NewRole: "viewer", Outcome: domain.AuditOutcomeFailure,
			Operation: domain.AuditOperationAssignPlatformRole, Reason: domain.AuditReasonLastAdmin, TargetID: "ada",
		},
	},
	"removing": {
		change: func(s *app.Service) error {
			return s.RevokePlatformRole(apptest.As("ada"), app.RevokePlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "ada"})
		},
		event: domain.SecurityAuditEvent{
			ActorSubject: "ada", Action: domain.AuditActionRevoke, TargetUser: "ada", TenantID: apptest.Tenant,
			OldRole: "admin", Outcome: domain.AuditOutcomeFailure,
			Operation: domain.AuditOperationRevokePlatformRole, Reason: domain.AuditReasonLastAdmin, TargetID: "ada",
		},
	},
}

// @openspec backend/auth/changing-access#the-only-admin
// @openspec ui/access#the-only-owner-or-the-only-admin
func TestPlatformRoles_TakingTheLastAdminsRoleIsRefused(t *testing.T) {
	for name, tc := range lastAdminRefusals {
		t.Run(name, func(t *testing.T) {
			w := soleAdminWorld(t)

			err := tc.change(w.Service)

			require.ErrorIs(t, err, app.ErrLastAdmin)
			assert.Equal(t, []string{"ada=admin"}, w.PlatformGrants())
		})
	}
}

// @openspec backend/audit/trail#the-only-owner-or-the-only-admin
func TestPlatformRoles_TakingTheLastAdminsRoleIsAuditedAsLastAdmin(t *testing.T) {
	for name, tc := range lastAdminRefusals {
		t.Run(name, func(t *testing.T) {
			w := soleAdminWorld(t)

			require.Error(t, tc.change(w.Service))

			assert.Equal(t, []domain.SecurityAuditEvent{tc.event}, w.Store.Audit)
		})
	}
}

func TestPlatformRoles_TheLastAdminWhoAlsoHoldsALowerRoleKeepsBoth(t *testing.T) {
	// A race before role changes took turns can have left a person with two.
	for name, tc := range lastAdminRefusals {
		t.Run(name, func(t *testing.T) {
			w := soleAdminWorld(t)
			w.GrantPlatform("ada", authorization.RelationViewer)

			err := tc.change(w.Service)

			require.ErrorIs(t, err, app.ErrLastAdmin)
			assert.Equal(t, []string{"ada=admin", "ada=viewer"}, w.PlatformGrants())
		})
	}
}

func TestRevokePlatformRole_AnAdminNobodyHasSignedInAsCountsAsAnother(t *testing.T) {
	w := soleAdminWorld(t)
	w.GrantPlatform("ghost", authorization.RelationAdmin)

	err := w.Service.RevokePlatformRole(apptest.As("ada"), app.RevokePlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "ada"})

	require.NoError(t, err)
	assert.Equal(t, []string{"ghost=admin"}, w.PlatformGrants())
}

func TestAssignPlatformRole_TheLastAdminCanBeGivenAdminAgain(t *testing.T) {
	w := soleAdminWorld(t)

	_, err := w.Service.AssignPlatformRole(apptest.As("ada"), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "ada", Role: "admin"})

	require.NoError(t, err)
	assert.Equal(t, []string{"ada=admin"}, w.PlatformGrants())
}

// @openspec backend/auth/changing-access#an-owner-beside-another
func TestRevokeStackRole_OwnerWithAnotherOwnerBesideThemCanBeRemoved(t *testing.T) {
	w := soleOwnerWorld(t)
	w.GrantStack("oscar", authorization.RelationOwner)

	err := w.Service.RevokeStackRole(apptest.As(owner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"oscar=owner", "pat=viewer"}, w.StackGrants())
}

// @openspec backend/auth/changing-access#someone-who-has-never-signed-in
func TestAssignStackRole_PersonWhoNeverSignedInCannotBeGranted(t *testing.T) {
	w := soleOwnerWorld(t)

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "ghost", Role: "operator"})

	require.ErrorIs(t, err, app.ErrUserNotProvisioned)
	assert.Equal(t, []fieldProblem{{Path: []string{"user_sub"}, Issue: app.IssueNotSignedIn}}, fieldProblems(err))
	assert.ElementsMatch(t, []string{"olive=owner", "pat=viewer"}, w.StackGrants())
}

// @openspec backend/auth/changing-access#another-role-on-a-stack
// @openspec ui/access#changing-someones-role
func TestAssignStackRole_ReplacesThePersonsRoleRatherThanAddingOne(t *testing.T) {
	// One grant per person is enough on a ladder, and a stale lower role
	// left behind would survive a later demotion.
	w := soleOwnerWorld(t)

	result, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "pat", Role: "operator"})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"olive=owner", "pat=operator"}, w.StackGrants())
	assert.False(t, result.Created, "pat held a role already, so this changed one")
}

func TestAssignStackRole_ChangeIsAuditedWithOldAndNewRole(t *testing.T) {
	w := soleOwnerWorld(t)

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "pat", Role: "operator"})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: owner, Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: apptest.Tenant, StackID: apptest.StackID,
		OldRole: "viewer", NewRole: "operator", Outcome: domain.AuditOutcomeSuccess,
	}}, w.Store.Audit)
}

func TestAssignStackRole_IsAuditedWithTheRequestsID(t *testing.T) {
	// The id the API gave the request, so the row can be found from the
	// response or a log line that carries it.
	w := soleOwnerWorld(t)
	ctx := app.WithRequestID(apptest.As(owner), "req-1")

	_, err := w.Service.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "pat", Role: "operator"})

	require.NoError(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, "req-1", w.Store.Audit[0].CorrelationID)
}

func TestAssignStackRole_PlatformRoleIsNotAStackRole(t *testing.T) {
	// GrantRelation admits platform roles too; admin on a stack would
	// otherwise fail only at the write, as a server error.
	w := soleOwnerWorld(t)

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "pat", Role: "admin"})

	require.ErrorIs(t, err, app.ErrInvalidCommand)
	assert.Equal(t, []fieldProblem{{Path: []string{"role"}, Issue: app.IssueUnsupported}}, fieldProblems(err))
	assert.ElementsMatch(t, []string{"olive=owner", "pat=viewer"}, w.StackGrants())
}

func TestAssignPlatformRole_StackRoleIsNotAPlatformRole(t *testing.T) {
	// GrantRelation admits stack roles too; owner on the platform would
	// otherwise fail only at the write, as a server error.
	w := apptest.NewWorld(t)
	w.SignedIn("pat", "Pat")
	w.GrantPlatform("ada", authorization.RelationAdmin)

	_, err := w.Service.AssignPlatformRole(apptest.As("ada"), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "pat", Role: "owner"})

	require.ErrorIs(t, err, app.ErrInvalidCommand)
	assert.Equal(t, []fieldProblem{{Path: []string{"role"}, Issue: app.IssueUnsupported}}, fieldProblems(err))
	assert.Equal(t, []string{"ada=admin"}, w.PlatformGrants())
}

// Whoever manages access changes anyone's role. On a stack that is its owners,
// and the platform's admins, who need no role on it.
// @openspec backend/auth/changing-access#someone-who-manages-a-stacks-access
func TestStackRoles_WhoeverManagesAccessChangesAnyones(t *testing.T) {
	changes := map[string]struct {
		change func(context.Context, *app.Service) error
		held   []string
	}{
		"giving a role": {
			func(ctx context.Context, s *app.Service) error {
				_, err := s.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "nora", Role: "viewer"})
				return err
			},
			[]string{"nora=viewer", "olive=owner", "oscar=owner", "pat=viewer"},
		},
		"giving the owner role": {
			func(ctx context.Context, s *app.Service) error {
				_, err := s.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "nora", Role: "owner"})
				return err
			},
			[]string{"nora=owner", "olive=owner", "oscar=owner", "pat=viewer"},
		},
		"changing an owner's role": {
			func(ctx context.Context, s *app.Service) error {
				_, err := s.AssignStackRole(ctx, app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "oscar", Role: "viewer"})
				return err
			},
			[]string{"olive=owner", "oscar=viewer", "pat=viewer"},
		},
		"taking an owner's role away": {
			func(ctx context.Context, s *app.Service) error {
				return s.RevokeStackRole(ctx, app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "oscar"})
			},
			[]string{"olive=owner", "pat=viewer"},
		},
	}
	for name, tc := range changes {
		for _, sub := range []string{owner, admin} {
			t.Run(name+" as "+sub, func(t *testing.T) {
				w := soleOwnerWorld(t)
				w.SignedIn("nora", "Nora")
				w.SignedIn("oscar", "Oscar")
				w.GrantStack("oscar", authorization.RelationOwner)
				w.GrantPlatform(admin, authorization.RelationAdmin)

				err := tc.change(apptest.As(sub), w.Service)

				require.NoError(t, err)
				assert.Equal(t, tc.held, w.StackGrants())
			})
		}
	}
}

// On the platform that is its admins, and they change another admin's role too.
// @openspec backend/auth/changing-access#someone-who-manages-the-platforms-access
func TestPlatformRoles_AnAdminChangesAnyones(t *testing.T) {
	changes := map[string]struct {
		change func(*app.Service) error
		held   []string
	}{
		"giving the admin role": {
			func(s *app.Service) error {
				_, err := s.AssignPlatformRole(apptest.As("ada"), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "pat", Role: "admin"})
				return err
			},
			[]string{"ada=admin", "bea=admin", "pat=admin"},
		},
		"changing an admin's role": {
			func(s *app.Service) error {
				_, err := s.AssignPlatformRole(apptest.As("ada"), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "bea", Role: "viewer"})
				return err
			},
			[]string{"ada=admin", "bea=viewer"},
		},
		"taking an admin's role away": {
			func(s *app.Service) error {
				return s.RevokePlatformRole(apptest.As("ada"), app.RevokePlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "bea"})
			},
			[]string{"ada=admin"},
		},
	}
	for name, tc := range changes {
		t.Run(name, func(t *testing.T) {
			w := soleAdminWorld(t)
			w.SignedIn("bea", "Bea")
			w.GrantPlatform("bea", authorization.RelationAdmin)

			err := tc.change(w.Service)

			require.NoError(t, err)
			assert.Equal(t, tc.held, w.PlatformGrants())
		})
	}
}

// Someone who doesn't manage access can't change their own role either.

// @openspec backend/auth/changing-access#their-own-role
func TestRevokeStackRole_SomeoneWhoDoesNotManageAccessKeepsTheirOwnRole(t *testing.T) {
	for _, role := range []string{"viewer", "operator", "approver"} {
		t.Run(role, func(t *testing.T) {
			w := soleOwnerWorld(t)
			w.GrantStack(refused, roleNamed(t, role))

			err := w.Service.RevokeStackRole(apptest.As(refused), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: refused})

			require.ErrorIs(t, err, app.ErrForbidden)
			assert.Equal(t, []string{"olive=owner", "pat=viewer", "rae=" + role}, w.StackGrants())
		})
	}
}

// @openspec backend/auth/changing-access#their-own-role
func TestRevokePlatformRole_SomeoneWhoDoesNotManageAccessKeepsTheirOwnRole(t *testing.T) {
	for _, role := range []string{"viewer", "editor"} {
		t.Run(role, func(t *testing.T) {
			w := soleAdminWorld(t)
			w.GrantPlatform(refused, roleNamed(t, role))

			err := w.Service.RevokePlatformRole(apptest.As(refused), app.RevokePlatformRoleCommand{TenantID: apptest.Tenant, UserSub: refused})

			require.ErrorIs(t, err, app.ErrForbidden)
			assert.Equal(t, []string{"ada=admin", "rae=" + role}, w.PlatformGrants())
		})
	}
}

func roleNamed(t *testing.T, name string) authorization.Relation {
	t.Helper()
	role, err := authorization.GrantRelation(name)
	require.NoError(t, err)
	return role
}

// @openspec backend/auth/changing-access#the-only-owner
func TestStackRoles_APlatformAdminCannotTakeTheLastOwnersRole(t *testing.T) {
	changes := map[string]func(*app.Service) error{
		"demoting": func(s *app.Service) error {
			_, err := s.AssignStackRole(apptest.As(admin), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner, Role: "viewer"})
			return err
		},
		"removing": func(s *app.Service) error {
			return s.RevokeStackRole(apptest.As(admin), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner})
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			w := soleOwnerWorld(t)
			w.GrantPlatform(admin, authorization.RelationAdmin)

			err := change(w.Service)

			require.ErrorIs(t, err, app.ErrLastOwner)
			assert.Equal(t, []string{"olive=owner", "pat=viewer"}, w.StackGrants())
		})
	}
}

// createdByEd is a stack ed, a platform editor, created and shares with olive,
// another owner. ada is an admin.
func createdByEd(t *testing.T) (*apptest.World, domain.StackID) {
	t.Helper()
	w := apptest.NewWorld(t)
	w.SignedIn("ed", "Ed")
	w.GrantPlatform(admin, authorization.RelationAdmin)
	w.GrantPlatform("ed", authorization.RelationEditor)
	stack, err := w.Service.CreateStack(apptest.As("ed"), app.CreateStackCommand{TenantID: apptest.Tenant, Name: "Billing"})
	require.NoError(t, err)
	w.GrantOn(owner, stack.ID, authorization.RelationOwner)
	return w, stack.ID
}

// @openspec backend/auth/changing-access#another-owner-removes-the-creator
func TestRevokeStackRole_AnotherOwnerCanRemoveTheStacksCreator(t *testing.T) {
	w, stack := createdByEd(t)

	err := w.Service.RevokeStackRole(apptest.As(owner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: stack, UserSub: "ed"})

	require.NoError(t, err)
	assert.Equal(t, []string{"olive=owner"}, w.GrantsOn(apptest.StackObjectOf(t, stack)))
}

// @openspec backend/auth/changing-access#another-role-on-the-platform
// @openspec backend/auth/changing-access#a-creator-who-is-no-longer-an-editor
func TestPlatformRoles_ACreatorWhoLosesEditorStillOwnsTheirStack(t *testing.T) {
	changes := map[string]struct {
		change   func(*app.Service) error
		platform []string
	}{
		"demoted": {
			func(s *app.Service) error {
				_, err := s.AssignPlatformRole(apptest.As(admin), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "ed", Role: "viewer"})
				return err
			},
			[]string{"ada=admin", "ed=viewer"},
		},
		"removed": {
			func(s *app.Service) error {
				return s.RevokePlatformRole(apptest.As(admin), app.RevokePlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "ed"})
			},
			[]string{"ada=admin"},
		},
	}
	for name, tc := range changes {
		t.Run(name, func(t *testing.T) {
			w, stack := createdByEd(t)

			err := tc.change(w.Service)

			require.NoError(t, err)
			assert.Equal(t, tc.platform, w.PlatformGrants())
			assert.Equal(t, []string{"ed=owner", "olive=owner"}, w.GrantsOn(apptest.StackObjectOf(t, stack)))
		})
	}
}

// @openspec backend/auth/changing-access#someone-who-has-never-signed-in
func TestAssignPlatformRole_PersonWhoNeverSignedInCannotBeGranted(t *testing.T) {
	w := soleAdminWorld(t)

	_, err := w.Service.AssignPlatformRole(apptest.As("ada"), app.AssignPlatformRoleCommand{TenantID: apptest.Tenant, UserSub: "ghost", Role: "viewer"})

	require.ErrorIs(t, err, app.ErrUserNotProvisioned)
	assert.Equal(t, []fieldProblem{{Path: []string{"user_sub"}, Issue: app.IssueNotSignedIn}}, fieldProblems(err))
	assert.Equal(t, []string{"ada=admin"}, w.PlatformGrants())
}
