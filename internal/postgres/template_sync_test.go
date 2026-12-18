package postgres_test

import (
	"context"
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/queue"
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

// revisionAt is the revision a sync of ref into tmpl-1 reads at commit sha.
func revisionAt(ref, sha string) domain.TemplateRevision {
	return domain.TemplateRevision{
		TenantID: tenantA, TemplateID: "tmpl-1", RepoOwner: "acme", RepoName: "infra", SourceRef: ref,
		RootPath: "web", ResolvedCommitSHA: sha, Name: "infra", Status: domain.TemplateRevisionActive,
	}
}

// recordSync completes a pending sync of ref into tmpl-1 on commit sha.
func (f fixture) recordSync(id domain.TemplateSyncID, ref, sha string) domain.TemplateRevision {
	f.t.Helper()
	f.sync(id, "tmpl-1", ref, domain.TemplateSyncStatePending)
	revision, err := f.store.RecordSyncedTemplateRevision(f.t.Context(), id, revisionAt(ref, sha), nil)
	require.NoError(f.t, err)
	return revision
}

// syncRecord is what a sync's row holds.
type syncRecord struct {
	status     domain.TemplateSyncState
	revisionID domain.TemplateRevisionID
	summary    string
	upToDate   bool
}

func (f fixture) syncRecord(id domain.TemplateSyncID) syncRecord {
	f.t.Helper()
	var record syncRecord
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `
		select status, coalesce(template_revision_id, ''), error_summary, up_to_date
		from template_syncs
		where id = $1
	`, id).Scan(&record.status, &record.revisionID, &record.summary, &record.upToDate))
	return record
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

func TestRegisteringATemplateRecordsItsFirstSyncBeforeAnyRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)

	err = f.store.InTx(t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		return repo.CreateTemplateSync(ctx, domain.TemplateSync{
			ID: "sync-1", TenantID: tenantA, TemplateID: "tmpl-1", RepoOwner: "acme", RepoName: "infra",
			SourceRef: "main", RootPath: "web", Status: domain.TemplateSyncStatePending,
			RequestedBy: "user-1", RequestedAt: time.Now(),
		})
	})

	require.NoError(t, err)
	got := f.template("tmpl-1")
	require.NotNil(t, got.LatestSync)
	assert.Equal(t, domain.TemplateSyncStatePending, got.LatestSync.Status)
}

func TestRecordingASyncThatFailedBeforeFindingARevisionMarksItFailed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateRunning)

	err = f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: tenantA, Status: domain.TemplateSyncStateFailed, ErrorSummary: "ref not found",
	})

	require.NoError(t, err)
	got := f.template("tmpl-1")
	require.NotNil(t, got.LatestSync)
	assert.Equal(t, domain.TemplateSyncStateFailed, got.LatestSync.Status)
}

func TestRecordingARevisionForASyncThatAlreadyFailedSaysSo(t *testing.T) {
	t.Parallel()
	// A retried activity can arrive after its sync was failed, which recorded
	// no revision: it records nothing and says why.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateFailed)

	_, err = f.store.RecordSyncedTemplateRevision(t.Context(), "sync-1", revisionAt("main", "aaa"), nil)

	assert.ErrorContains(t, err, "it is already failed")
}

// A sync activity whose first attempt completed the sync can still be
// retried, when its worker died before Temporal heard back, and the retry
// can fail where the first did not: the ref moved to a commit without the
// root, or every clone fails. The outcome the workflow then records must not
// overwrite the sync the first attempt completed (#618).
func TestAnOutcomeRecordedForASyncAlreadyCompletedLeavesItsRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	first := f.recordSync("sync-1", "main", "aaa")

	err = f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: tenantA, Status: domain.TemplateSyncStateInvalid, ErrorSummary: `root path "web": directory does not exist`,
	})

	require.NoError(t, err)
	assert.Equal(t, syncRecord{status: domain.TemplateSyncStateCompleted, revisionID: first.ID}, f.syncRecord("sync-1"))
}

// The write that marks a sync running can time out and still commit, after
// its retry let the sync run on and complete.
func TestARunningWriteLandingAfterTheSyncCompletedLeavesItsRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	first := f.recordSync("sync-1", "main", "aaa")

	err = f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: tenantA, Status: domain.TemplateSyncStateRunning,
	})

	require.NoError(t, err)
	assert.Equal(t, syncRecord{status: domain.TemplateSyncStateCompleted, revisionID: first.ID}, f.syncRecord("sync-1"))
}

// The retry finds the revision its first attempt stored, which read on its
// own says the commit was recorded before: up to date. The first attempt found
// it new, and that stands.
func TestARetriedSyncOfTheSameCommitKeepsTheFirstAttemptsRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	first := f.recordSync("sync-1", "main", "aaa")

	_, err = f.store.RecordSyncedTemplateRevision(t.Context(), "sync-1", revisionAt("main", "aaa"), nil)

	require.NoError(t, err)
	assert.Equal(t, syncRecord{status: domain.TemplateSyncStateCompleted, revisionID: first.ID}, f.syncRecord("sync-1"))
}

// The ref moved between the attempts. The sync recorded what it read when it
// completed, and the retry is told that, rather than recording a second
// revision for one sync.
func TestARetriedSyncOfAMovedRefReturnsTheRevisionItsFirstAttemptRecorded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	first := f.recordSync("sync-1", "main", "aaa")

	retried, err := f.store.RecordSyncedTemplateRevision(t.Context(), "sync-1", revisionAt("main", "bbb"), nil)

	require.NoError(t, err)
	assert.Equal(t, first.ID, retried.ID)
	assert.Equal(t, 1, f.count(`select count(*) from template_revisions`))
}

// Two attempts of one sync at once, each with a commit of its own, both past
// storing their revision before either reaches the template. The one that
// takes the template's row first records the sync; the other waits for it,
// finds the sync recorded and gets the first one's revision back.
func TestTwoAttemptsOfOneSyncAtOnceRecordOneRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	store, name := f.namedStore()
	release := f.holdTemplateRow("tmpl-1")
	revisions := make([]domain.TemplateRevision, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for attempt, sha := range []string{"aaa", "bbb"} {
		wg.Go(func() {
			revisions[attempt], errs[attempt] = store.RecordSyncedTemplateRevision(t.Context(), "sync-1", revisionAt("main", sha), nil)
		})
	}
	f.waitForLockWaiters(name, 2)

	release()
	wg.Wait()

	assert.Equal(t, []error{nil, nil}, errs)
	assert.Equal(t, revisions[0].ID, revisions[1].ID)
	assert.Equal(t, 1, f.count(`select count(*) from template_revisions`))
}

// namedStore is a store on f's schema whose connections carry a name of their
// own, returned, so pg_stat_activity can pick them out.
func (f fixture) namedStore() (*postgres.Store, string) {
	f.t.Helper()
	name := "template-sync-" + rand.Text()
	config := f.pool.Config().ConnConfig.Copy()
	config.RuntimeParams["application_name"] = name
	return postgres.NewStore(poolOnSchema(f.t, config)), name
}

// holdTemplateRow locks template id's row as a sync writing its latest
// revision does, until the returned release. A revision's foreign key only
// shares the row, so a sync gets as far as storing its revision and waits on
// the template. The test's end releases it too, so a failed wait does not
// hold the row.
func (f fixture) holdTemplateRow(id domain.TemplateID) func() {
	f.t.Helper()
	tx, err := f.pool.Begin(f.t.Context())
	require.NoError(f.t, err)
	release := sync.OnceFunc(func() { _ = tx.Rollback(context.Background()) })
	f.t.Cleanup(release)
	_, err = tx.Exec(f.t.Context(), `select 1 from templates where tenant_id = $1 and id = $2 for no key update`, tenantA, id)
	require.NoError(f.t, err)
	return release
}

// waitForLockWaiters holds the test until n of the connections named name
// wait on a lock.
func (f fixture) waitForLockWaiters(name string, n int) {
	f.t.Helper()
	require.EventuallyWithT(f.t, func(c *assert.CollectT) {
		var waiting int
		require.NoError(c, f.pool.QueryRow(f.t.Context(), `
			select count(*) from pg_stat_activity where application_name = $1 and wait_event_type = 'Lock'
		`, name).Scan(&waiting))
		assert.Equal(c, n, waiting)
	}, 10*time.Second, 10*time.Millisecond, "the attempts never both waited on a lock")
}

func TestListingRevisionsByIDReadsOnlyThoseAskedFor(t *testing.T) {
	t.Parallel()
	// The fixture records rev-1 and rev-2; rev-gone was never recorded.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	revisions, err := f.store.ListTemplateRevisionsByID(t.Context(), tenantA, []domain.TemplateRevisionID{desiredRevision, "rev-gone"})

	require.NoError(t, err)
	require.Len(t, revisions, 1)
	assert.Equal(t, desiredRevision, revisions[0].ID)
}
