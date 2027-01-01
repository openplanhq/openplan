package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
)

// Which revisions from other branches are merged is asked of a commit's
// history. Latest stays where it is while commits leave the template alone
// (#1043), so the commit asked is the last one that was found to be latest.

// asked is the commit whose history a sync of tmpl-1 would ask now.
func (f fixture) asked() string {
	f.t.Helper()
	commit, _, err := f.store.RevisionsFromOtherRefs(f.t.Context(), tenantA, "tmpl-1")
	require.NoError(f.t, err)
	return commit
}

// answers records what the history of commit read says of other commits.
func (f fixture) answers(read string, contained map[string]bool) {
	f.t.Helper()
	require.NoError(f.t, f.store.RecordInLatestHistory(f.t.Context(), tenantA, "tmpl-1", read, contained))
}

// mergedAtMMM is tmpl-1 with latest at aaa on main, a revision fff from
// feat/x, and main at mmm, which merged feat/x and left the template alone.
func mergedAtMMM(t *testing.T) fixture {
	t.Helper()
	f, _ := syncedAtAAA(t)
	f.recordSync("sync-f", "feat/x", "fff")
	f.recordSyncOf("sync-m", "main", "mmm", sameAgain)
	return f
}

func TestTheHistoryAskedIsOfTheCommitTheBranchWasLastReadAt(t *testing.T) {
	t.Parallel()
	f := mergedAtMMM(t)

	commit, others, err := f.store.RevisionsFromOtherRefs(t.Context(), tenantA, "tmpl-1")

	require.NoError(t, err)
	assert.Equal(t, "mmm", commit)
	assert.Equal(t, []string{"fff"}, others)
	assert.Equal(t, "aaa", f.template("tmpl-1").LatestCommitSHA)
}

// A stack on fff is told of an update only once its branch is known merged.
func TestAMergeThatLeavesTheTemplateAloneCountsAsAMerge(t *testing.T) {
	t.Parallel()
	f := mergedAtMMM(t)

	f.answers("mmm", map[string]bool{"fff": true})

	assert.Equal(t, new(true), f.inLatestHistory()["fff"])
}

// A tag can be at latest's own commit, so its sync ends on latest too. That
// says nothing of how far main was read, and nothing of what main contains.
func TestRegisteringAnotherRefLeavesTheHistoryAsItWas(t *testing.T) {
	t.Parallel()
	for name, commit := range map[string]string{"at latest's commit": "aaa", "at one of its own": "yyy"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := mergedAtMMM(t)
			f.answers("mmm", map[string]bool{"fff": true})

			f.recordSync("sync-v", "v1", commit)

			assert.Equal(t, "mmm", f.asked())
			assert.Equal(t, new(true), f.inLatestHistory()["fff"])
		})
	}
}

// main was forced back, so what it had of feat/x is gone again.
func TestABranchThatWasResetGetsANewAnswer(t *testing.T) {
	t.Parallel()
	f := mergedAtMMM(t)
	f.answers("mmm", map[string]bool{"fff": true})
	f.recordSyncOf("sync-n", "main", "nnn", sameAgain)

	f.answers("nnn", map[string]bool{"fff": false})

	assert.Equal(t, new(false), f.inLatestHistory()["fff"])
}

func TestAnswersAboutACommitTheBranchHasMovedPastAreDropped(t *testing.T) {
	t.Parallel()
	f := mergedAtMMM(t)
	f.recordSyncOf("sync-n", "main", "nnn", sameAgain)

	f.answers("mmm", map[string]bool{"fff": true})

	assert.Nil(t, f.inLatestHistory()["fff"])
}

// A sync that read nnn has recorded it but not committed. The answers wait for
// the template, and by then mmm isn't the commit to ask any more.
func TestAnswersThatWaitForASyncAreCheckedAfterIt(t *testing.T) {
	t.Parallel()
	f := mergedAtMMM(t)
	f.sync("sync-n", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	syncing := f.begin()
	f.execIn(syncing, `select 1 from templates where id = 'tmpl-1' for no key update`)
	f.execIn(syncing, `
		update template_syncs
		set status = 'completed', resolved_commit_sha = 'nnn', up_to_date = true, completed_at = now(),
			template_revision_id = (select latest_template_revision_id from templates where id = 'tmpl-1')
		where id = 'sync-n'`)
	outcome := f.racing(func(ctx context.Context, store *postgres.Store) error {
		return store.RecordInLatestHistory(ctx, tenantA, "tmpl-1", "mmm", map[string]bool{"fff": true})
	})

	require.NoError(t, syncing.Commit(t.Context()))

	require.NoError(t, outcome())
	assert.Nil(t, f.inLatestHistory()["fff"])
}

// release was registered once, at r11. Following it, latest stays main's until
// release syncs, and asking r11 meanwhile would answer "no" for main's own
// revisions, which are never asked about again once main is followed again.
func TestChangingTheRefAndBackAsksLatestsOwnBranch(t *testing.T) {
	t.Parallel()
	f := mergedAtMMM(t)
	f.recordSync("sync-r", "release", "r11")
	_, err := f.store.ChangeTemplateRef(t.Context(), tenantA, "tmpl-1", "release")
	require.NoError(t, err)

	whileChanging := f.asked()
	_, err = f.store.ChangeTemplateRef(t.Context(), tenantA, "tmpl-1", "main")
	require.NoError(t, err)

	assert.Equal(t, "mmm", whileChanging)
	assert.Equal(t, "mmm", f.asked())
}

// Two syncs of main overlap, and the one asked for first records last: latest
// is where it ended, whatever the other read.
func TestOverlappingSyncsAskACommitThatLatestIsAt(t *testing.T) {
	t.Parallel()
	f, _ := syncedAtAAA(t)
	f.sync("sync-early", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	f.sync("sync-late", "tmpl-1", "main", domain.TemplateSyncStateRunning)
	_, err := f.store.RecordSyncedTemplateRevision(t.Context(), "sync-late", revisionAt("main", "bbb"), nil)
	require.NoError(t, err)

	_, err = f.store.RecordSyncedTemplateRevision(t.Context(), "sync-early", revisionAt("main", "ccc"), nil)
	require.NoError(t, err)

	assert.Equal(t, "ccc", f.template("tmpl-1").LatestCommitSHA)
	assert.Equal(t, "ccc", f.asked())
}

func TestWithoutARevisionThereIsNoHistoryToAsk(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)

	assert.Empty(t, f.asked())
}
