package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

// sync records a sync of ref into template, in state, as RegisterTemplate and
// the sync workflow leave it. Templates here are acme/infra at web.
func (f fixture) sync(id domain.TemplateSyncID, template domain.TemplateID, ref string, state domain.TemplateSyncState) {
	f.t.Helper()
	f.exec(`
		insert into template_syncs (id, tenant_id, repo_owner, repo_name, source_ref, root_path, status, requested_by, requested_at, template_id)
		values ($1, $2, 'acme', 'infra', $3, 'web', $4, 'user-1', clock_timestamp(), $5)
	`, id, tenantA, ref, state, template)
}

// recordSync completes a pending sync of ref into tmpl-1 on commit sha.
func (f fixture) recordSync(id domain.TemplateSyncID, ref, sha string) domain.TemplateRevision {
	f.t.Helper()
	f.sync(id, "tmpl-1", ref, domain.TemplateSyncStatePending)
	revision, err := f.store.RecordSyncedTemplateRevision(f.t.Context(), id, domain.TemplateRevision{
		TenantID: tenantA, TemplateID: "tmpl-1", RepoOwner: "acme", RepoName: "infra", SourceRef: ref,
		RootPath: "web", ResolvedCommitSHA: sha, Name: "infra", Status: domain.TemplateRevisionActive,
	}, nil)
	require.NoError(f.t, err)
	return revision
}

func (f fixture) template(id domain.TemplateID) domain.Template {
	f.t.Helper()
	template, err := f.store.GetTemplate(f.t.Context(), tenantA, id)
	require.NoError(f.t, err)
	return template
}

func TestSyncingTheTemplatesRefOntoACommitAFeatureSyncRecordedMovesLatest(t *testing.T) {
	t.Parallel()
	// feat/x is synced at bbb, then main fast-forwards onto bbb and is synced:
	// the revision stays the one feat/x recorded, and becomes latest.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	feature := f.recordSync("sync-feat", "feat/x", "bbb")

	f.recordSync("sync-main", "main", "bbb")

	got := f.template("tmpl-1")
	assert.Equal(t, feature.ID, got.LatestTemplateRevisionID)
	require.NotNil(t, got.LatestSync)
	assert.False(t, got.LatestSync.UpToDate, "a sync that moved latest found something new")
	assert.Equal(t, "main", got.LatestSync.SourceRef)
}

func TestSyncingAnotherRefLeavesLatestAndNamesThatRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	onMain := f.recordSync("sync-main", "main", "aaa")

	f.recordSync("sync-feat", "feat/x", "bbb")

	got := f.template("tmpl-1")
	assert.Equal(t, onMain.ID, got.LatestTemplateRevisionID)
	require.NotNil(t, got.LatestSync)
	assert.Equal(t, "feat/x", got.LatestSync.SourceRef)
}

func TestSyncingTheCommitAlreadyLatestIsUpToDate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-1", "main", "aaa")

	f.recordSync("sync-2", "main", "aaa")

	got := f.template("tmpl-1")
	require.NotNil(t, got.LatestSync)
	assert.True(t, got.LatestSync.UpToDate)
}
