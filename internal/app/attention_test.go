package app_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// Two installs of one template in a stack share their catalogue name, so an
// attention item says when its install's name is shared, and the reader tags
// it with its key (issue #859).

// givenSecondInstall installs the fixture's template, at the fixture's
// revision "network", a second time as id on stackID.
func givenSecondInstall(w *apptest.World, id domain.StackTemplateID, stackID domain.StackID) {
	w.Store.StackTemplates[id] = domain.StackTemplate{
		ID: id, TenantID: apptest.Tenant, StackID: stackID, TemplateID: apptest.TemplateID,
		DesiredTemplateRevisionID: apptest.RevisionID, WorkspaceName: "payments_" + string(id), Lifecycle: domain.StackTemplateActive,
	}
}

// The fixture's waiting plan, run-7, is on st-1, which goes by "network".
func waitingPlanItem(t *testing.T, w *apptest.World) app.AttentionItem {
	t.Helper()
	items, err := w.Service.ListAttention(apptest.As(reader), app.ListAttentionCommand{TenantID: apptest.Tenant})
	require.NoError(t, err)
	require.Len(t, items, 1)
	return items[0]
}

// @openspec ui/every-page#the-same-name-twice-on-a-stack
func TestListAttention_SaysWhenAnotherInstallInTheStackSharesTheName(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	givenSecondInstall(w, "st-1b", apptest.StackID)
	w.GrantPlatform(reader, authorization.RelationViewer)

	item := waitingPlanItem(t, w)

	assert.True(t, item.SharesName)
}

func TestListAttention_AnInstallAloneWithItsNameDoesNotShareIt(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantPlatform(reader, authorization.RelationViewer)

	item := waitingPlanItem(t, w)

	assert.False(t, item.SharesName)
}

// Only the item's own stack counts: the same name on another stack is told
// apart by the stack.
func TestListAttention_AnInstallOnAnotherStackDoesNotShareTheName(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
	givenSecondInstall(w, "st-2", "stack-2")
	w.GrantPlatform(reader, authorization.RelationViewer)

	item := waitingPlanItem(t, w)

	assert.False(t, item.SharesName)
}

// A template whose destroy failed can be destroyed again (#576), so its
// newest destroy can be one still in flight. Its item is about the destroy
// that failed: that is the run it opens, and when it stopped dates it.
// @openspec ui/needs-attention#a-destroy-stopped-partway
// @openspec ui/needs-attention#a-destroy-that-is-tried-again
// @openspec ui/needs-attention#seeing-what-failed
func TestListAttention_AFailedDestroyIsTheDestroyThatFailedNotANewerOne(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	stackTemplate := w.Store.StackTemplates[apptest.StackTemplateID]
	stackTemplate.Lifecycle = domain.StackTemplateFailed
	w.Store.StackTemplates[apptest.StackTemplateID] = stackTemplate
	failedAt := apptest.Now.Add(-2 * time.Hour)
	w.Store.Runs["run-1"] = domain.TemplateRun{
		ID: "run-1", TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationDestroy,
		Status: domain.TemplateRunFailed, RunNumber: 1, CreatedAt: failedAt.Add(-time.Hour), CompletedAt: failedAt,
	}
	w.Store.Runs["run-2"] = domain.TemplateRun{
		ID: "run-2", TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Operation: domain.OperationDestroy,
		Status: domain.TemplateRunQueued, RunNumber: 2, CreatedAt: apptest.Now.Add(-time.Minute),
	}
	w.GrantPlatform(reader, authorization.RelationViewer)

	items, err := w.Service.ListAttention(apptest.As(reader), app.ListAttentionCommand{TenantID: apptest.Tenant})

	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NotNil(t, items[0].Run)
	assert.Equal(t, domain.TemplateRunID("run-1"), items[0].Run.ID)
	assert.Equal(t, failedAt, items[0].At)
}
