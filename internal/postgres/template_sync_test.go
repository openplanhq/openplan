package postgres_test

import (
	"context"
	"fmt"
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

// revisionAt is the revision a sync of ref into tmpl-1 reads at commit sha,
// whose subject line is "Add the network". The template is another one at each
// commit.
func revisionAt(ref, sha string) domain.TemplateRevision {
	return domain.TemplateRevision{
		TenantID: tenantA, TemplateID: "tmpl-1", RepoOwner: "acme", RepoName: "infra", SourceRef: ref,
		RootPath: "web", ResolvedCommitSHA: sha, CommitSubject: "Add the network",
		ContentHash: "hash-of-" + sha, Name: "infra", Status: domain.TemplateRevisionActive,
	}
}

// recordSync completes a pending sync of ref into tmpl-1 on commit sha, where
// the template is another one than at any other commit.
func (f fixture) recordSync(id domain.TemplateSyncID, ref, sha string) domain.TemplateRevision {
	f.t.Helper()
	return f.recordSyncOf(id, ref, sha, "hash-of-"+sha)
}

// recordSyncOf is recordSync where the template has the content hash given.
func (f fixture) recordSyncOf(id domain.TemplateSyncID, ref, sha, hash string) domain.TemplateRevision {
	f.t.Helper()
	f.sync(id, "tmpl-1", ref, domain.TemplateSyncStatePending)
	read := revisionAt(ref, sha)
	read.ContentHash = hash
	revision, err := f.store.RecordSyncedTemplateRevision(f.t.Context(), id, read, nil)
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

// @openspec backend/templates/catalogue#another-branch-or-tag
// @openspec ui/register-template#another-branch-or-tag-of-it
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

// @openspec ui/registered-template#a-sync-that-found-nothing-new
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

// @openspec ui/registered-template#syncing-it
func TestSyncingANewCommitOfTheTemplatesRefMakesItTheLatest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-1", "main", "aaa")

	f.recordSync("sync-2", "main", "bbb")

	assert.Equal(t, "bbb", f.template("tmpl-1").LatestCommitSHA)
}

// @openspec ui/templates#another-branch-or-tag-to-follow
// @openspec ui/registered-template#changing-its-ref
func TestChangingATemplatesRefKeepsTheCommitItIsOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-1", "main", "aaa")

	changed, err := f.store.ChangeTemplateRef(t.Context(), tenantA, "tmpl-1", "release/2")

	require.NoError(t, err)
	assert.Equal(t, "release/2", changed.SourceRef)
	assert.Equal(t, "aaa", changed.LatestCommitSHA)
}

// @openspec ui/templates#the-commit-it-is-on
func TestATemplatesLatestCommitIsItsLatestRevisionsNotItsNewest(t *testing.T) {
	t.Parallel()
	// feat/x is synced after main: its revision bbb is newer, but only main's
	// moves latest, so the template is still on aaa.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-main", "main", "aaa")
	f.recordSync("sync-feat", "feat/x", "bbb")

	got := f.template("tmpl-1")

	assert.Equal(t, "aaa", got.LatestCommitSHA)
}

func TestATemplatesLatestCommitSubjectIsItsLatestRevisionsSubject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-main", "main", "aaa")

	got := f.template("tmpl-1")

	assert.Equal(t, "Add the network", got.LatestCommitSubject)
}

// @openspec backend/templates/catalogue#a-commit-that-cant-be-read
// @openspec ui/templates#the-commit-it-is-on
// @openspec ui/registered-template#a-commit-that-cant-be-read
func TestATemplateWhoseLatestSyncFailedKeepsItsLatestRevisionsCommit(t *testing.T) {
	t.Parallel()
	// The failed sync recorded no revision, so aaa is still what stacks get.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-main", "main", "aaa")
	f.sync("sync-later", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	require.NoError(t, f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-later", TenantID: tenantA, Status: domain.TemplateSyncStateFailed, ErrorSummary: "ref not found",
	}))

	got := f.template("tmpl-1")

	assert.Equal(t, "aaa", got.LatestCommitSHA)
}

// A stack moves to another revision only when someone moves it, so what
// happens to its template leaves it alone, the plan it has waiting included.
// @openspec backend/templates/catalogue#a-new-revision
func TestANewRevisionLeavesTheStacksThatHaveTheTemplateAsTheyWere(t *testing.T) {
	t.Parallel()
	changes := map[string]func(fixture){
		"its branch moved": func(f fixture) { f.recordSync("sync-1", "main", "ccc") },
		"it follows another branch": func(f fixture) {
			_, err := f.store.ChangeTemplateRef(f.t.Context(), tenantA, "tmpl-1", "release")
			require.NoError(f.t, err)
			f.recordSync("sync-1", "release", "ccc")
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
				status: domain.TemplateRunWaitingApproval, revision: desiredRevision, config: desiredConfig, number: 1})
			f.pendingPlan(webTemplate, webRun)
			before := f.seen(tenantA, webTemplate)

			change(f)

			require.Equal(t, "ccc", f.template("tmpl-1").LatestCommitSHA)
			assert.Equal(t, before, f.seen(tenantA, webTemplate))
			assert.Equal(t, 1, f.count(`select count(*) from template_runs where status = 'waiting_approval'`), "the plan still waits")
			assert.Equal(t, 1, f.count(`select count(*) from template_runs`), "no run started")
		})
	}
}

func TestATemplateWithNoRevisionHasNoLatestCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)

	got := f.template("tmpl-1")

	assert.Empty(t, got.LatestCommitSHA)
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

func TestRecordingAnInvalidSyncWithACodeGivesTheTemplatesLatestSyncThatCode(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateRunning)

	err = f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: tenantA, Status: domain.TemplateSyncStateInvalid,
		ErrorSummary: `root path "web": directory does not exist`, ErrorCode: domain.TemplateSyncRootPathNotFound,
	})

	require.NoError(t, err)
	got := f.template("tmpl-1")
	require.NotNil(t, got.LatestSync)
	assert.Equal(t, domain.TemplateSyncRootPathNotFound, got.LatestSync.ErrorCode)
}

// The codes are API contract: one the API does not document never reaches a
// client.
func TestRecordingASyncWithACodeTheAPIDoesNotListIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateRunning)

	err = f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: tenantA, Status: domain.TemplateSyncStateInvalid,
		ErrorSummary: "ref not found", ErrorCode: "branch_missing",
	})

	assert.ErrorContains(t, err, "template_syncs_error_code_check")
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

// Two attempts of one sync at once, each with a commit of its own. The one that
// takes the template's row first records the sync; the other waits for it,
// finds the sync recorded and gets the first one's revision back.
func TestTwoAttemptsOfOneSyncAtOnceRecordOneRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	store, name := f.namedStore()
	// A sync locks the template's row this way before anything else.
	release := f.holdRow("templates", "tmpl-1")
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

// variables is what the product lists of revision's variables, in its order.
func (f fixture) variables(revision domain.TemplateRevisionID) []domain.TemplateVariable {
	f.t.Helper()
	variables, err := f.store.GetTemplateRevisionVariables(f.t.Context(), tenantA, revision)
	require.NoError(f.t, err)
	return variables
}

// recordSyncWithVariables records a pending sync of main into tmpl-1, at
// commit aaa, that read variables.
func (f fixture) recordSyncWithVariables(variables []domain.TemplateVariable) (domain.TemplateRevision, error) {
	f.t.Helper()
	_, err := f.store.CreateTemplate(f.t.Context(), source("tmpl-1", "main"))
	require.NoError(f.t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStatePending)
	return f.store.RecordSyncedTemplateRevision(f.t.Context(), "sync-1", revisionAt("main", "aaa"), variables)
}

// numberedVariables is n required variables, var_000 on.
func numberedVariables(n int) []domain.TemplateVariable {
	variables := make([]domain.TemplateVariable, n)
	for i := range variables {
		variables[i] = domain.TemplateVariable{Name: fmt.Sprintf("var_%03d", i), Required: true}
	}
	return variables
}

// @openspec ui/variables#the-values-it-has
// @openspec ui/registered-template#what-it-takes
func TestASyncedRevisionsVariablesAreAllThereByName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	revision, err := f.recordSyncWithVariables([]domain.TemplateVariable{
		{Name: "region", TypeExpression: "string", Description: "Where it lives", Required: true, Sensitive: true},
		{Name: "cidrs", TypeExpression: "list(string)", HasDefault: true, HasValidation: true},
	})

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateVariable{
		{TemplateRevisionID: revision.ID, Name: "cidrs", TypeExpression: "list(string)", HasDefault: true, HasValidation: true},
		{TemplateRevisionID: revision.ID, Name: "region", TypeExpression: "string", Description: "Where it lives", Required: true, Sensitive: true},
	}, f.variables(revision.ID))
}

func TestRecordingASyncedRevisionStoresAllOfManyVariables(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	revision, err := f.recordSyncWithVariables(numberedVariables(500))

	require.NoError(t, err)
	assert.Equal(t, 500, f.count(`select count(*) from template_variables where template_revision_id = $1`, revision.ID))
}

func TestRecordingASyncedRevisionWithoutVariablesCompletesTheSync(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	revision, err := f.recordSyncWithVariables(nil)

	require.NoError(t, err)
	assert.Empty(t, f.variables(revision.ID))
	assert.Equal(t, syncRecord{status: domain.TemplateSyncStateCompleted, revisionID: revision.ID}, f.syncRecord("sync-1"))
}

// Variables are written in the transaction that records the revision and
// completes the sync, so one the table refuses leaves none of it behind.
func TestRecordingASyncedRevisionWhoseVariablesCollideRecordsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	_, err := f.recordSyncWithVariables([]domain.TemplateVariable{{Name: "region"}, {Name: "region"}})

	require.Error(t, err)
	assert.Equal(t, 0, f.count(`select count(*) from template_revisions`))
	assert.Equal(t, domain.TemplateSyncStatePending, f.syncRecord("sync-1").status)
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

func recordSyncStep(f fixture, id domain.TemplateSyncID) error {
	return f.store.RecordTemplateSyncStep(f.t.Context(), domain.TemplateSyncStepActivityInput{
		SyncID: id, TenantID: tenantA, Step: domain.TemplateSyncStepSyncing,
	})
}

func TestARunningSyncsStepIsRecorded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateRunning)

	err = recordSyncStep(f, "sync-1")

	require.NoError(t, err)
	assert.Equal(t, 1, f.count(`select count(*) from template_syncs where id = 'sync-1' and step = 'syncing'`))
}

func TestAFinishedSyncTakesNoStep(t *testing.T) {
	t.Parallel()
	// A finished sync's step says where it ended; a step written late, by an
	// activity retried after the sync completed, must not move it.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-1", "main", "aaa")

	err = recordSyncStep(f, "sync-1")

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from template_syncs where id = 'sync-1' and step = ''`))
}

func TestAFailedSyncKeepsTheCommitItWasStartedFor(t *testing.T) {
	t.Parallel()
	// The template poll queues a sync with the commit it saw. Failing must not
	// blank it, or the next poll would sync that commit again.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	f.exec(`update template_syncs set resolved_commit_sha = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa' where id = 'sync-1'`)

	err = f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-1", TenantID: tenantA, Status: domain.TemplateSyncStateInvalid, ErrorSummary: "no Terraform files under web",
	})

	require.NoError(t, err)
	assert.Equal(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", f.template("tmpl-1").LatestSync.ResolvedCommitSHA)
}

func TestListAllTemplatesReadsEveryTenantsTemplatesByRepository(t *testing.T) {
	t.Parallel()
	// The poll asks each repository once, so one repository's templates come
	// together, whatever their tenant or the order they were made in.
	f := newFixture(t)
	for _, template := range []domain.Template{
		{ID: "tmpl-2", TenantID: tenantA, RepoOwner: "acme", RepoName: "infra", SourceRef: "main", RootPath: "web"},
		{ID: "tmpl-1", TenantID: tenantB, RepoOwner: "acme", RepoName: "apps", SourceRef: "main", RootPath: "web"},
		{ID: "tmpl-3", TenantID: tenantA, RepoOwner: "acme", RepoName: "infra", SourceRef: "main", RootPath: "db"},
	} {
		_, err := f.store.CreateTemplate(t.Context(), template)
		require.NoError(t, err)
	}
	f.sync("sync-1", "tmpl-2", "main", domain.TemplateSyncStateInvalid)

	templates, err := f.store.ListAllTemplates(t.Context())

	require.NoError(t, err)
	var ids []domain.TemplateID
	for _, template := range templates {
		ids = append(ids, template.ID)
	}
	assert.Equal(t, []domain.TemplateID{"tmpl-1", "tmpl-2", "tmpl-3"}, ids)
	require.NotNil(t, templates[1].LatestSync)
	assert.Equal(t, domain.TemplateSyncStateInvalid, templates[1].LatestSync.Status)
}

// givenFeatureRevisions is tmpl-1 on main at commit bbb, with aaa and ccc first
// synced from feat/x.
func (f fixture) givenFeatureRevisions() {
	f.t.Helper()
	_, err := f.store.CreateTemplate(f.t.Context(), source("tmpl-1", "main"))
	require.NoError(f.t, err)
	f.recordSync("sync-a", "feat/x", "aaa")
	f.recordSync("sync-c", "feat/x", "ccc")
	f.recordSync("sync-b", "main", "bbb")
}

// inLatestHistory is each of tmpl-1's revisions' answer, by commit.
func (f fixture) inLatestHistory() map[string]*bool {
	f.t.Helper()
	revisions, err := f.store.ListTemplateRevisionsBySourcePage(f.t.Context(), tenantA, "tmpl-1", nil, 100)
	require.NoError(f.t, err)
	answers := map[string]*bool{}
	for _, revision := range revisions {
		answers[revision.ResolvedCommitSHA] = revision.InLatestHistory
	}
	return answers
}

// @openspec backend/templates/catalogue#another-branch-or-tag
func TestRevisionsFromOtherRefsLeavesOutTheTemplatesOwn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.givenFeatureRevisions()

	latest, commits, err := f.store.RevisionsFromOtherRefs(t.Context(), tenantA, "tmpl-1")

	require.NoError(t, err)
	assert.Equal(t, "bbb", latest)
	assert.ElementsMatch(t, []string{"aaa", "ccc"}, commits)
}

func TestRecordingHistoryAnswersOnlyTheCommitsNamed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.givenFeatureRevisions()
	f.recordSync("sync-d", "feat/x", "ddd")

	err := f.store.RecordInLatestHistory(t.Context(), tenantA, "tmpl-1", "bbb", map[string]bool{"aaa": true, "ccc": false})

	require.NoError(t, err)
	assert.Equal(t, map[string]*bool{"aaa": new(true), "ccc": new(false), "ddd": nil, "bbb": nil}, f.inLatestHistory())
}

func TestHistoryReadAgainstAnOlderLatestIsDropped(t *testing.T) {
	t.Parallel()
	// Two syncs can overlap: the slower one read its history before latest
	// moved to bbb, so its answers are about a commit no longer latest.
	f := newFixture(t)
	f.givenFeatureRevisions()

	err := f.store.RecordInLatestHistory(t.Context(), tenantA, "tmpl-1", "older", map[string]bool{"aaa": true})

	require.NoError(t, err)
	assert.Nil(t, f.inLatestHistory()["aaa"])
}

func TestHistoryRecordedWhileASyncMovesLatestIsDropped(t *testing.T) {
	t.Parallel()
	// The other sync has moved latest to aaa and forgotten the old answers,
	// but not committed: these answers wait for it, then find bbb is no
	// longer latest.
	f := newFixture(t)
	f.givenFeatureRevisions()
	store, name := f.namedStore()
	moving, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = moving.Rollback(context.WithoutCancel(t.Context())) }()
	_, err = moving.Exec(t.Context(), `
		update templates set latest_template_revision_id = (select id from template_revisions where resolved_commit_sha = 'aaa')
		where id = 'tmpl-1'`)
	require.NoError(t, err)
	_, err = moving.Exec(t.Context(), `update template_revisions set in_latest_history = null where template_id = 'tmpl-1'`)
	require.NoError(t, err)
	recorded := make(chan error, 1)
	go func() {
		recorded <- store.RecordInLatestHistory(t.Context(), tenantA, "tmpl-1", "bbb", map[string]bool{"ccc": true})
	}()
	f.waitForLockWaiters(name, 1)

	require.NoError(t, moving.Commit(t.Context()))

	require.NoError(t, <-recorded)
	assert.Nil(t, f.inLatestHistory()["ccc"])
}

func TestTwoSyncsAnsweringAtOnceTakeTurns(t *testing.T) {
	t.Parallel()
	// Each writes the same revisions, in no set order: side by side they
	// deadlock, and one sync's answers are lost. The transaction held open
	// here is the first one's.
	f := newFixture(t)
	f.givenFeatureRevisions()
	store, name := f.namedStore()
	first, err := f.pool.Begin(t.Context())
	require.NoError(t, err)
	defer func() { _ = first.Rollback(context.WithoutCancel(t.Context())) }()
	_, err = first.Exec(t.Context(), `select 1 from templates where id = 'tmpl-1' for share`)
	require.NoError(t, err)
	second := make(chan error, 1)
	go func() {
		second <- store.RecordInLatestHistory(t.Context(), tenantA, "tmpl-1", "bbb", map[string]bool{"aaa": true})
	}()

	f.waitForLockWaiters(name, 1)

	require.NoError(t, first.Commit(t.Context()))
	require.NoError(t, <-second)
	assert.Equal(t, new(true), f.inLatestHistory()["aaa"])
}

// @openspec ui/registered-template#syncing-it
func TestMovingLatestForgetsWhatWasInItsHistory(t *testing.T) {
	t.Parallel()
	// The next answer may never come, if GitHub can't be reached: until it
	// does, an answer about the old latest must not stand in for it.
	f := newFixture(t)
	f.givenFeatureRevisions()
	require.NoError(t, f.store.RecordInLatestHistory(t.Context(), tenantA, "tmpl-1", "bbb", map[string]bool{"aaa": true, "ccc": false}))

	f.recordSync("sync-e", "main", "eee")

	answers := f.inLatestHistory()
	assert.Nil(t, answers["aaa"])
	assert.Nil(t, answers["ccc"])
}

func TestATemplatesHistoryAnswersLeaveAnothersAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.givenFeatureRevisions()
	other := source("tmpl-2", "main")
	other.RootPath = "db"
	_, err := f.store.CreateTemplate(t.Context(), other)
	require.NoError(t, err)
	f.exec(`
		insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref, resolved_commit_sha, root_path, name, description, tags_json, status, in_latest_history)
		values ('rev-other', $1, 'tmpl-2', 'acme', 'infra', 'feat/x', 'aaa', 'db', 'infra', '', '[]', 'active', true)`, tenantA)

	require.NoError(t, f.store.RecordInLatestHistory(t.Context(), tenantA, "tmpl-1", "bbb", map[string]bool{"aaa": false}))
	f.recordSync("sync-e", "main", "eee")

	assert.Equal(t, 1, f.count(`select count(*) from template_revisions where id = 'rev-other' and in_latest_history`))
}

func TestSyncingTheCommitAlreadyLatestKeepsItsHistoryAnswers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.givenFeatureRevisions()
	require.NoError(t, f.store.RecordInLatestHistory(t.Context(), tenantA, "tmpl-1", "bbb", map[string]bool{"aaa": true}))

	f.recordSync("sync-e", "main", "bbb")

	assert.Equal(t, new(true), f.inLatestHistory()["aaa"])
}
