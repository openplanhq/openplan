package app_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Role changes keep a stack reachable: its last owner can't be demoted or
// removed, and only someone who has signed in can be granted a role.

// soleOwnerWorld is the fixture's stack with olive as its only owner and pat,
// who has signed in, as a viewer.
func soleOwnerWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.givenStack()
	w.signedIn(owner, "Olive")
	w.signedIn("pat", "Pat")
	w.grantStack(owner, authorization.RelationOwner)
	w.grantStack("pat", authorization.RelationViewer)
	return w
}

func TestAssignStackRole_DemotingTheLastOwnerIsRefused(t *testing.T) {
	w := soleOwnerWorld(t)
	grants := w.stackGrants()

	_, err := w.service.AssignStackRole(as(owner), app.AssignStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: owner, Role: "viewer"})

	require.ErrorIs(t, err, app.ErrLastOwner)
	assert.Equal(t, grants, w.stackGrants())
}

func TestAssignStackRole_DemotingTheLastOwnerIsAuditedAsLastOwner(t *testing.T) {
	w := soleOwnerWorld(t)

	_, err := w.service.AssignStackRole(as(owner), app.AssignStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: owner, Role: "viewer"})

	require.Error(t, err)
	require.Len(t, w.store.Audit, 1)
	assert.Equal(t, domain.AuditReasonLastOwner, w.store.Audit[0].Reason)
}

func TestRevokeStackRole_RemovingTheLastOwnerIsRefused(t *testing.T) {
	w := soleOwnerWorld(t)
	grants := w.stackGrants()

	err := w.service.RevokeStackRole(as(owner), app.RevokeStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: owner})

	require.ErrorIs(t, err, app.ErrLastOwner)
	assert.Equal(t, grants, w.stackGrants())
}

func TestRevokeStackRole_RemovingTheLastOwnerIsAuditedAsLastOwner(t *testing.T) {
	w := soleOwnerWorld(t)

	err := w.service.RevokeStackRole(as(owner), app.RevokeStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: owner})

	require.Error(t, err)
	require.Len(t, w.store.Audit, 1)
	assert.Equal(t, domain.AuditReasonLastOwner, w.store.Audit[0].Reason)
}

func TestRevokeStackRole_OwnerWithAnotherOwnerBesideThemCanBeRemoved(t *testing.T) {
	w := soleOwnerWorld(t)
	w.grantStack("oscar", authorization.RelationOwner)

	err := w.service.RevokeStackRole(as(owner), app.RevokeStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: owner})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"oscar=owner", "pat=viewer"}, w.stackGrants())
}

func TestAssignStackRole_PersonWhoNeverSignedInCannotBeGranted(t *testing.T) {
	w := soleOwnerWorld(t)

	_, err := w.service.AssignStackRole(as(owner), app.AssignStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: "ghost", Role: "operator"})

	require.ErrorIs(t, err, app.ErrUserNotProvisioned)
	assert.Equal(t, []fieldProblem{{Path: []string{"user_sub"}, Issue: app.IssueNotSignedIn}}, fieldProblems(err))
	assert.ElementsMatch(t, []string{"olive=owner", "pat=viewer"}, w.stackGrants())
}

func TestAssignStackRole_ReplacesThePersonsRoleRatherThanAddingOne(t *testing.T) {
	// One grant per person is enough on a ladder, and a stale lower role
	// left behind would survive a later demotion.
	w := soleOwnerWorld(t)

	result, err := w.service.AssignStackRole(as(owner), app.AssignStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: "pat", Role: "operator"})

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"olive=owner", "pat=operator"}, w.stackGrants())
	assert.False(t, result.Created, "pat held a role already, so this changed one")
}

func TestAssignStackRole_ChangeIsAuditedWithOldAndNewRole(t *testing.T) {
	w := soleOwnerWorld(t)

	_, err := w.service.AssignStackRole(as(owner), app.AssignStackRoleCommand{TenantID: tenant, StackID: stackID, UserSub: "pat", Role: "operator"})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: owner, Action: domain.AuditActionGrant, TargetUser: "pat", TenantID: tenant, StackID: stackID,
		OldRole: "viewer", NewRole: "operator", Outcome: domain.AuditOutcomeSuccess,
	}}, w.store.Audit)
}

func TestAssignPlatformRole_StackRoleIsNotAPlatformRole(t *testing.T) {
	// GrantRelation admits stack roles too; owner on the platform would
	// otherwise fail only at the write, as a server error.
	w := newWorld(t)
	w.signedIn("pat", "Pat")
	w.grantPlatform("ada", authorization.RelationAdmin)

	_, err := w.service.AssignPlatformRole(as("ada"), app.AssignPlatformRoleCommand{TenantID: tenant, UserSub: "pat", Role: "owner"})

	require.ErrorIs(t, err, app.ErrInvalidCommand)
	assert.Equal(t, []fieldProblem{{Path: []string{"role"}, Issue: app.IssueUnsupported}}, fieldProblems(err))
	assert.Equal(t, []string{"ada=admin"}, w.platformGrants())
}
