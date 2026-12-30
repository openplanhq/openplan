package app_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
)

// A template is its repository and root path (#747). The fixture's template is
// acme/infra at the repository root, following main.

func registerAs(t *testing.T, w *apptest.World, ref string) app.StartedTemplateSync {
	t.Helper()
	w.GrantPlatform("ada", authorization.RelationAdmin)
	started, err := w.Service.RegisterTemplate(apptest.As("ada"), app.RegisterTemplateCommand{
		TenantID: apptest.Tenant, RepoOwner: "acme", RepoName: "infra", SourceRef: ref, RootPath: ".",
	})
	require.NoError(t, err)
	return started
}

func queuedSyncRef(t *testing.T, w *apptest.World) string {
	t.Helper()
	require.Len(t, w.Store.Enqueued, 1)
	var payload app.StartTemplateSyncPayload
	require.NoError(t, json.Unmarshal(w.Store.Enqueued[0].Payload, &payload))
	return payload.SourceRef
}

// @openspec backend/templates/catalogue#another-branch-or-tag
// @openspec ui/register-template#another-branch-or-tag-of-it
func TestRegisteringAnotherRefSyncsThatRefIntoTheTemplate(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()

	started := registerAs(t, w, "feat/x")

	assert.Equal(t, apptest.TemplateID, started.Template.ID)
	assert.Equal(t, "main", started.Template.SourceRef)
	assert.Equal(t, apptest.TemplateID, started.Sync.TemplateID)
	assert.Equal(t, "feat/x", started.Sync.SourceRef)
	assert.Equal(t, "feat/x", queuedSyncRef(t, w))
	assert.Len(t, w.Store.Templates, 1)
}

// @openspec ui/register-template#the-same-module-again
func TestRegisteringTheTemplatesOwnRefSyncsIt(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()

	started := registerAs(t, w, "main")

	assert.Equal(t, "main", started.Sync.SourceRef)
	assert.Equal(t, "main", queuedSyncRef(t, w))
}

// @openspec ui/registered-template#changing-its-ref
func TestChangingATemplatesRefSyncsTheNewRef(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantPlatform("ada", authorization.RelationAdmin)

	started, err := w.Service.ChangeTemplateRef(apptest.As("ada"), app.ChangeTemplateRefCommand{
		TenantID: apptest.Tenant, TemplateID: apptest.TemplateID, SourceRef: "release/2",
	})

	require.NoError(t, err)
	assert.Equal(t, "release/2", started.Template.SourceRef)
	assert.Equal(t, "release/2", queuedSyncRef(t, w))
}

// @openspec ui/registered-template#syncing-it
func TestSyncingATemplateSyncsTheRefItFollows(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantPlatform("ada", authorization.RelationAdmin)

	started, err := w.Service.StartTemplateSync(apptest.As("ada"), app.StartTemplateSyncCommand{TenantID: apptest.Tenant, TemplateID: apptest.TemplateID})

	require.NoError(t, err)
	assert.Equal(t, apptest.TemplateID, started.Sync.TemplateID)
	assert.Equal(t, "main", queuedSyncRef(t, w))
}
