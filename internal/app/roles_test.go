package app_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Role changes keep a stack reachable: its last owner can't be demoted or
// removed, and only someone who has signed in can be granted a role.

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

func TestRevokeStackRole_OwnerWithAnotherOwnerBesideThemCanBeRemoved(t *testing.T) {
	w := soleOwnerWorld(t)
	w.GrantStack("oscar", authorization.RelationOwner)

	err := w.Service.RevokeStackRole(apptest.As(owner), app.RevokeStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: owner})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"oscar=owner", "pat=viewer"}, w.StackGrants())
}

func TestAssignStackRole_PersonWhoNeverSignedInCannotBeGranted(t *testing.T) {
	w := soleOwnerWorld(t)

	_, err := w.Service.AssignStackRole(apptest.As(owner), app.AssignStackRoleCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, UserSub: "ghost", Role: "operator"})

	require.ErrorIs(t, err, app.ErrUserNotProvisioned)
	assert.Equal(t, []fieldProblem{{Path: []string{"user_sub"}, Issue: app.IssueNotSignedIn}}, fieldProblems(err))
	assert.ElementsMatch(t, []string{"olive=owner", "pat=viewer"}, w.StackGrants())
}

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
