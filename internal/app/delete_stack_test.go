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

// Who can delete a stack, and what is left of anyone's way into it. That the
// delete holds against what others do at the same time, and that it all
// commits or none of it does, is Postgres's to show (internal/postgres).

func deleteStack(ctx context.Context, w *apptest.World) error {
	return w.Service.DeleteStack(ctx, app.DeleteStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})
}

func TestDeleteStack_OwnerDeletesIt(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack("olive", authorization.RelationOwner)

	require.NoError(t, deleteStack(apptest.As("olive"), w))

	assert.Empty(t, w.Store.Stacks)
}

func TestDeleteStack_PlatformAdminDeletesAStackTheyHoldNoRoleOn(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantPlatform("ada", authorization.RelationAdmin)

	require.NoError(t, deleteStack(apptest.As("ada"), w))

	assert.Empty(t, w.Store.Stacks)
}

func TestDeleteStack_CallerWhoCannotSeeItIsToldItIsNotThere(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()

	err := deleteStack(apptest.As("stranger"), w)

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Len(t, w.Store.Stacks, 1)
}

// @openspec backend/stacks/deleting#its-roles
func TestDeleteStack_NobodyHoldsARoleOnItAfterwards(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack("olive", authorization.RelationOwner)
	w.GrantStack("vera", authorization.RelationViewer)

	require.NoError(t, deleteStack(apptest.As("olive"), w))

	assert.Empty(t, w.StackGrants())
}

func TestDeleteStack_PlatformAdminCannotReachItsInstallsAfterwards(t *testing.T) {
	// The install's row is kept, so what makes it a 404 is that nobody can
	// view its stack: the edge platform roles came in by is gone too.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantPlatform("ada", authorization.RelationAdmin)
	require.NoError(t, deleteStack(apptest.As("ada"), w))

	_, err := w.Service.ListTemplateRuns(apptest.As("ada"), app.ListTemplateRunsCommand{
		TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Page: app.PageRequest{Limit: 10},
	})

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestDeleteStack_IsAudited(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack("olive", authorization.RelationOwner)

	require.NoError(t, deleteStack(app.WithRequestID(apptest.As("olive"), "req-1"), w))

	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject:  "olive",
		Action:        domain.AuditActionStackDeleted,
		TenantID:      apptest.Tenant,
		StackID:       apptest.StackID,
		Outcome:       domain.AuditOutcomeSuccess,
		CorrelationID: "req-1",
	}}, w.Store.Audit)
}

func TestDeleteStack_RecordsWhoDeletedItAndWhen(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack("olive", authorization.RelationOwner)

	require.NoError(t, deleteStack(apptest.As("olive"), w))

	assert.Equal(t, []domain.StackDelete{{
		TenantID: apptest.Tenant, StackID: apptest.StackID, DeletedBy: "olive", DeletedAt: apptest.Now,
	}}, w.Store.Deletes)
}

func TestDeleteStack_StackWithAnUnfinishedRunIsRefusedAndNamesIt(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack("olive", authorization.RelationOwner)

	err := deleteStack(apptest.As("olive"), w)

	var inUse *app.StackInUseError
	require.ErrorAs(t, err, &inUse)
	assert.Equal(t, []domain.StackBlocker{{
		StackTemplateID: apptest.StackTemplateID, Reason: domain.StackBlockedByRun,
		RunNumber: apptest.RunNumber, RunStatus: domain.TemplateRunWaitingApproval,
	}}, inUse.Blockers)
}

func TestDeleteStack_RefusedByWhatIsInItChangesNothing(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack("olive", authorization.RelationOwner)
	before, grants := w.Store.Clone(), w.StackGrants()

	err := deleteStack(apptest.As("olive"), w)

	require.ErrorIs(t, err, app.ErrStackInUse)
	assert.Equal(t, before, w.Store.Clone())
	assert.Equal(t, grants, w.StackGrants())
}
