package postgres_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
	"github.com/vishu42/openplan/internal/queue"
)

// openplan looks at a template's branch again and again, and what it does each
// time follows from what the last sync left in Postgres. The app decides and
// the store remembers, so these look twice, through both, with each sync ended
// as its workflow ends it.

// atCommit is a GitHub whose every branch is at one commit.
type atCommit string

func (commit atCommit) BranchHeads(_ context.Context, _, _ string, branches []string) (map[string]string, error) {
	heads := map[string]string{}
	for _, branch := range branches {
		heads[branch] = string(commit)
	}
	return heads, nil
}

type followed struct {
	fixture
	service *app.Service
}

// followingMain is tmpl-1 on main, synced at commit aaa.
func followingMain(t *testing.T) followed {
	t.Helper()
	pool := postgrestest.MigratedPool(t)
	specs, err := queue.NewSpecRegistry(app.QueueSpecs()...)
	require.NoError(t, err)
	store := postgres.NewStore(pool, postgres.WithQueueSpecs(specs))
	f := fixture{t: t, pool: pool, store: store}
	_, err = store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.recordSync("sync-1", "main", "aaa")
	return followed{fixture: f, service: app.NewService(app.Service{Templates: store, Work: store})}
}

// looksAt has openplan look at main while it is at commit.
func (f followed) looksAt(commit string) {
	f.t.Helper()
	require.NoError(f.t, f.service.SyncMovedTemplates(f.t.Context(), atCommit(commit)))
}

// syncEnds ends the sync under way in state, with no revision to show for it.
func (f followed) syncEnds(state domain.TemplateSyncState) {
	f.t.Helper()
	var id domain.TemplateSyncID
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `select id from template_syncs where status = 'pending'`).Scan(&id))
	require.NoError(f.t, f.store.RecordTemplateSyncStatus(f.t.Context(), domain.TemplateSyncStatusActivityInput{
		SyncID: id, TenantID: tenantA, Status: state, ErrorSummary: "it didn't work",
	}))
}

// syncFinds ends the sync under way with the template at commit, as hash.
func (f followed) syncFinds(commit, hash string) {
	f.t.Helper()
	var id domain.TemplateSyncID
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `select id from template_syncs where status = 'pending'`).Scan(&id))
	read := revisionAt("main", commit)
	read.ContentHash = hash
	_, err := f.store.RecordSyncedTemplateRevision(f.t.Context(), id, read, nil)
	require.NoError(f.t, err)
}

// startedByItself are the commits openplan started a sync of with nobody
// asking, in order.
func (f followed) startedByItself() []string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(),
		`select resolved_commit_sha from template_syncs where requested_by = 'system:template-poll' order by requested_at`)
	require.NoError(f.t, err)
	commits, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(f.t, err)
	return commits
}

// @openspec backend/templates/catalogue#the-branch-has-moved
func TestABranchThatMovedIsSyncedOnceWhileTheSyncIsUnderWay(t *testing.T) {
	t.Parallel()
	f := followingMain(t)

	f.looksAt("bbb")
	f.looksAt("bbb")

	assert.Equal(t, []string{"bbb"}, f.startedByItself())
}

// The sync remembers the commit it read, not the one its revision is of: with
// that one, every look would find the branch ahead and sync it again, for good.
//
// @openspec backend/templates/catalogue#looked-at-once
func TestACommitThatLeftTheTemplateAloneIsLookedAtOnce(t *testing.T) {
	t.Parallel()
	f := followingMain(t)
	latest := f.template("tmpl-1").LatestTemplateRevisionID
	f.looksAt("bbb")
	f.syncFinds("bbb", sameAgain)

	f.looksAt("bbb")
	f.looksAt("bbb")

	assert.Equal(t, []string{"bbb"}, f.startedByItself())
	assert.Equal(t, latest, f.template("tmpl-1").LatestTemplateRevisionID)
}

// @openspec backend/templates/catalogue#a-commit-that-cant-be-used
func TestACommitWhoseSyncFoundItInvalidWaitsForTheBranchToMove(t *testing.T) {
	t.Parallel()
	f := followingMain(t)
	f.looksAt("bbb")
	f.syncEnds(domain.TemplateSyncStateInvalid)

	f.looksAt("bbb")
	f.looksAt("ccc")

	assert.Equal(t, []string{"bbb", "ccc"}, f.startedByItself())
}

// @openspec backend/templates/catalogue#a-sync-that-failed-on-the-way
func TestACommitWhoseSyncFailedOnTheWayIsSyncedAgain(t *testing.T) {
	t.Parallel()
	// GitHub couldn't be reached, say, which is not the commit's doing.
	f := followingMain(t)
	f.looksAt("bbb")
	f.syncEnds(domain.TemplateSyncStateFailed)

	f.looksAt("bbb")

	assert.Equal(t, []string{"bbb", "bbb"}, f.startedByItself())
}
