package postgres_test

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
)

// A revision is made only when the template is another one than in its latest
// revision (#1043). Which hash a commit gets is the sync's to work out; here it
// is given.

// sameAgain is the content hash of the template as tmpl-1 first has it.
const sameAgain = "hash-of-aaa"

// syncedAtAAA is tmpl-1 following main, with a revision at commit aaa.
func syncedAtAAA(t *testing.T) (fixture, domain.TemplateRevision) {
	t.Helper()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	return f, f.recordSync("sync-1", "main", "aaa")
}

// revisions is how many revisions tmpl-1 has.
func (f fixture) revisions() int {
	f.t.Helper()
	return f.count(`select count(*) from template_revisions where template_id = 'tmpl-1'`)
}

// requireUpToDateAt holds tmpl-1 to what a sync that found nothing new leaves:
// latest as it was, and the sync up to date at the commit it read.
func (f fixture) requireUpToDateAt(commit string, latest domain.TemplateRevision) {
	f.t.Helper()
	got := f.template("tmpl-1")
	assert.Equal(f.t, latest.ID, got.LatestTemplateRevisionID)
	require.NotNil(f.t, got.LatestSync)
	assert.Equal(f.t, domain.TemplateSyncStateCompleted, got.LatestSync.Status)
	assert.True(f.t, got.LatestSync.UpToDate)
	assert.Equal(f.t, commit, got.LatestSync.ResolvedCommitSHA)
}

// Two templates share acme/infra, and bbb changes only the one at db.
//
// @openspec backend/templates/catalogue#a-commit-that-leaves-the-template-alone
func TestACommitThatLeavesTheTemplateAloneMakesNoRevision(t *testing.T) {
	t.Parallel()
	f, web := syncedAtAAA(t)
	db := source("tmpl-2", "main")
	db.RootPath = "db"
	_, err := f.store.CreateTemplate(t.Context(), db)
	require.NoError(t, err)
	atDB := func(id domain.TemplateSyncID, sha string) {
		f.sync(id, "tmpl-2", "main", domain.TemplateSyncStatePending)
		read := revisionAt("main", sha)
		read.TemplateID, read.RootPath = "tmpl-2", "db"
		_, err := f.store.RecordSyncedTemplateRevision(t.Context(), id, read, nil)
		require.NoError(t, err)
	}
	atDB("db-1", "aaa")

	returned := f.recordSyncOf("sync-2", "main", "bbb", sameAgain)
	atDB("db-2", "bbb")

	assert.Equal(t, web.ID, returned.ID)
	assert.Equal(t, 1, f.revisions())
	f.requireUpToDateAt("bbb", web)
	assert.Equal(t, "bbb", f.template("tmpl-2").LatestCommitSHA)
}

// @openspec backend/templates/catalogue#a-change-in-its-folder
// @openspec backend/templates/catalogue#several-commits-at-once
func TestADifferentTemplateMakesARevision(t *testing.T) {
	t.Parallel()
	// An empty hash is a sync by an api from before openplan kept one, still
	// running during an upgrade.
	for name, hash := range map[string]string{"another hash": "hash-of-ccc", "no hash": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := syncedAtAAA(t)

			made := f.recordSyncOf("sync-2", "main", "ccc", hash)

			got := f.template("tmpl-1")
			assert.Equal(t, made.ID, got.LatestTemplateRevisionID)
			assert.Equal(t, "ccc", got.LatestCommitSHA)
			assert.False(t, got.LatestSync.UpToDate)
		})
	}
}

// Nobody knows what the template was in a revision without a hash.
//
// @openspec backend/templates/catalogue#a-latest-revision-from-before-openplan-compared-them
func TestTheFirstCommitAfterAnOldRevisionMakesARevision(t *testing.T) {
	t.Parallel()
	for name, hash := range map[string]string{"read with a hash": sameAgain, "read without one": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
			require.NoError(t, err)
			f.recordSyncOf("sync-1", "main", "aaa", "")

			f.recordSyncOf("sync-2", "main", "bbb", hash)

			assert.Equal(t, "bbb", f.template("tmpl-1").LatestCommitSHA)
		})
	}
}

// Latest would stay a revision of the branch the template left, and a stack
// that took it would never be told of the new branch's updates.
//
// @openspec backend/templates/catalogue#the-first-sync-after-it-follows-another-branch
func TestTheFirstSyncOfAnotherFollowedBranchMakesARevision(t *testing.T) {
	t.Parallel()
	f, _ := syncedAtAAA(t)
	_, err := f.store.ChangeTemplateRef(t.Context(), tenantA, "tmpl-1", "release")
	require.NoError(t, err)

	first := f.recordSyncOf("sync-2", "release", "rrr", sameAgain)

	assert.Equal(t, "rrr", f.template("tmpl-1").LatestCommitSHA)
	f.recordSyncOf("sync-3", "release", "sss", sameAgain)
	f.requireUpToDateAt("sss", first)
}

// Somebody asked for that commit by name.
func TestAnotherBranchRegisteredMakesARevisionWithTheSameHash(t *testing.T) {
	t.Parallel()
	f, onMain := syncedAtAAA(t)

	made := f.recordSyncOf("sync-2", "feat/x", "bbb", sameAgain)

	assert.NotEqual(t, onMain.ID, made.ID)
	assert.Equal(t, "bbb", made.ResolvedCommitSHA)
	assert.Equal(t, onMain.ID, f.template("tmpl-1").LatestTemplateRevisionID)
}

// main is another branch too once the template follows release, though latest
// came from it.
func TestTheBranchTheTemplateLeftMakesARevisionWhenRegistered(t *testing.T) {
	t.Parallel()
	f, _ := syncedAtAAA(t)
	_, err := f.store.ChangeTemplateRef(t.Context(), tenantA, "tmpl-1", "release")
	require.NoError(t, err)

	made := f.recordSyncOf("sync-2", "main", "bbb", sameAgain)

	assert.Equal(t, "bbb", made.ResolvedCommitSHA)
}

func TestACommitThatPutsTheTemplateBackIsUpToDate(t *testing.T) {
	t.Parallel()
	f, first := syncedAtAAA(t)
	f.sync("sync-2", "tmpl-1", "main", domain.TemplateSyncStatePending)
	require.NoError(t, f.store.RecordTemplateSyncStatus(t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: "sync-2", TenantID: tenantA, Status: domain.TemplateSyncStateInvalid, ResolvedCommitSHA: "bbb", ErrorSummary: "main.tf: broken",
	}))

	f.recordSyncOf("sync-3", "main", "ccc", sameAgain)

	f.requireUpToDateAt("ccc", first)
	assert.Empty(t, f.template("tmpl-1").LatestSync.ErrorSummary)
}

// The first attempt recorded the sync and was lost before it could say so. By
// the retry the branch has moved on, to another template even.
func TestARetriedSyncThatFoundTheTemplateTheSameChangesNothing(t *testing.T) {
	t.Parallel()
	f, first := syncedAtAAA(t)
	f.recordSyncOf("sync-2", "main", "bbb", sameAgain)

	for _, retry := range []domain.TemplateRevision{revisionAt("main", "bbb"), revisionAt("main", "ccc")} {
		returned, err := f.store.RecordSyncedTemplateRevision(t.Context(), "sync-2", retry, nil)

		require.NoError(t, err)
		assert.Equal(t, first.ID, returned.ID)
	}
	assert.Equal(t, 1, f.revisions())
	f.requireUpToDateAt("bbb", first)
}

// Both read a new version of the template, at commits of their own. Whichever
// takes the template first makes its revision; the other finds it made.
func TestTwoSyncsAtOnceOfOneNewVersionMakeOneRevision(t *testing.T) {
	t.Parallel()
	f, _ := syncedAtAAA(t)
	store, name := f.namedStore()
	release := f.holdRow("templates", "tmpl-1")
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, sha := range []string{"bbb", "ccc"} {
		id := domain.TemplateSyncID("sync-" + sha)
		f.sync(id, "tmpl-1", "main", domain.TemplateSyncStateRunning)
		read := revisionAt("main", sha)
		read.ContentHash = "new version"
		wg.Go(func() {
			_, errs[i] = store.RecordSyncedTemplateRevision(t.Context(), id, read, nil)
		})
	}
	f.waitForLockWaiters(name, 2)

	release()
	wg.Wait()

	assert.Equal(t, []error{nil, nil}, errs)
	assert.Equal(t, 2, f.revisions())
}

func TestASyncWhoseTemplateIsDeletedWhileItWaitsRecordsNothing(t *testing.T) {
	t.Parallel()
	f, _ := syncedAtAAA(t)
	f.sync("sync-2", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	deleting := f.begin()
	f.execIn(deleting, `delete from templates where id = 'tmpl-1'`)
	outcome := f.racing(func(ctx context.Context, store *postgres.Store) error {
		_, err := store.RecordSyncedTemplateRevision(ctx, "sync-2", revisionAt("main", "bbb"), nil)
		return err
	})

	require.NoError(t, deleting.Commit(t.Context()))

	require.ErrorIs(t, outcome(), os.ErrNotExist)
	assert.Zero(t, f.count(`select count(*) from template_revisions`))
}
