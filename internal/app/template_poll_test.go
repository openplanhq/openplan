package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/domain"
)

const (
	syncedSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	headSHA   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// asked is one question to a repository: its branches, as the poll put them.
type asked struct {
	repository string
	branches   []string
}

// remote stands in for GitHub: it answers each repository from heads, or
// with its error in failing, and records every question.
type remote struct {
	heads   map[string]map[string]string
	failing map[string]error
	asked   []asked
	// meanwhile runs while the poll waits on the answer, as a person may act
	// while GitHub is slow.
	meanwhile func()
}

func (r *remote) BranchHeads(_ context.Context, owner, repo string, branches []string) (map[string]string, error) {
	repository := owner + "/" + repo
	r.asked = append(r.asked, asked{repository, branches})
	if r.meanwhile != nil {
		r.meanwhile()
	}
	if err := r.failing[repository]; err != nil {
		return nil, err
	}
	return r.heads[repository], nil
}

// givenTemplate stores a template of owner/repo at root on main whose latest
// revision is syncedSHA, with its newest sync as sync says.
func givenTemplate(w *apptest.World, id domain.TemplateID, repo, root string, sync *domain.LatestTemplateSync) {
	w.Store.Templates[id] = domain.Template{
		ID: id, TenantID: apptest.Tenant, RepoOwner: "acme", RepoName: repo, SourceRef: "main", RootPath: root,
		LatestCommitSHA: syncedSHA, LatestSync: sync,
	}
}

func syncedAt(sha string) *domain.LatestTemplateSync {
	return &domain.LatestTemplateSync{Status: domain.TemplateSyncStateCompleted, SourceRef: "main", ResolvedCommitSHA: sha, RequestedAt: apptest.Now.Add(-time.Hour)}
}

// @openspec backend/templates/catalogue#the-branch-has-moved
func TestSyncMovedTemplatesQueuesASyncOfTheCommitTheBranchMovedTo(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{heads: map[string]map[string]string{"acme/infra": {"main": headSHA}}})

	require.NoError(t, err)
	require.Len(t, w.Store.Syncs, 1)
	sync := w.Store.Syncs[0]
	assert.Equal(t, domain.TemplateID("tmpl-1"), sync.TemplateID)
	assert.Equal(t, "main", sync.SourceRef)
	assert.Equal(t, headSHA, sync.ResolvedCommitSHA)
	assert.Equal(t, domain.UserID("system:template-poll"), sync.RequestedBy)
	assert.Equal(t, domain.TemplateSyncStatePending, sync.Status)
	require.Len(t, w.Store.Enqueued, 1)
	assert.Equal(t, app.KindStartTemplateSync, w.Store.Enqueued[0].Kind)
}

func TestSyncMovedTemplatesLeavesATemplateOnTheCommitItSynced(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{heads: map[string]map[string]string{"acme/infra": {"main": syncedSHA}}})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Syncs)
	assert.Empty(t, w.Store.Enqueued)
}

func TestSyncMovedTemplatesLeavesACommitItAlreadyFoundInvalid(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", &domain.LatestTemplateSync{
		Status: domain.TemplateSyncStateInvalid, SourceRef: "main", ResolvedCommitSHA: headSHA, RequestedAt: apptest.Now.Add(-time.Hour),
	})

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{heads: map[string]map[string]string{"acme/infra": {"main": headSHA}}})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Syncs)
}

func TestSyncMovedTemplatesLeavesATemplateWhoseSyncIsUnderWay(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", &domain.LatestTemplateSync{
		Status: domain.TemplateSyncStatePending, SourceRef: "main", RequestedAt: apptest.Now.Add(-time.Minute),
	})

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{heads: map[string]map[string]string{"acme/infra": {"main": headSHA}}})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Syncs)
}

func TestSyncMovedTemplatesAsksEachRepositoryOnce(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))
	givenTemplate(w, "tmpl-2", "infra", "db", syncedAt(syncedSHA))
	givenTemplate(w, "tmpl-3", "infra", "net", syncedAt(syncedSHA))
	net := w.Store.Templates["tmpl-3"]
	net.SourceRef = "release"
	w.Store.Templates["tmpl-3"] = net
	givenTemplate(w, "tmpl-4", "other", "web", syncedAt(syncedSHA))
	r := &remote{}

	err := w.Service.SyncMovedTemplates(context.Background(), r)

	require.NoError(t, err)
	assert.Equal(t, []asked{{"acme/infra", []string{"main", "release"}}, {"acme/other", []string{"main"}}}, r.asked)
}

func TestSyncMovedTemplatesStaggersTheSyncsItQueues(t *testing.T) {
	t.Parallel()
	// One push can move every template of a repository. The first sync starts
	// at once and each one after it 2 seconds later, whichever repository it
	// clones; tmpl-2 has nothing to sync, so it takes no turn.
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))
	givenTemplate(w, "tmpl-2", "infra", "db", syncedAt(headSHA))
	givenTemplate(w, "tmpl-3", "infra", "net", syncedAt(syncedSHA))
	givenTemplate(w, "tmpl-4", "other", "web", syncedAt(syncedSHA))

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{heads: map[string]map[string]string{
		"acme/infra": {"main": headSHA}, "acme/other": {"main": headSHA},
	}})

	require.NoError(t, err)
	require.Len(t, w.Store.Enqueued, 3)
	assert.Equal(t, time.Duration(0), w.Store.Enqueued[0].Delay)
	assert.Equal(t, 2*time.Second, w.Store.Enqueued[1].Delay)
	assert.Equal(t, 4*time.Second, w.Store.Enqueued[2].Delay)
}

// @openspec backend/templates/catalogue#a-repository-that-cant-be-reached
func TestSyncMovedTemplatesGoesOnPastARepositoryItCannotReach(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))
	givenTemplate(w, "tmpl-2", "other", "web", syncedAt(syncedSHA))

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{
		failing: map[string]error{"acme/infra": errors.New("fatal: repository not found")},
		heads:   map[string]map[string]string{"acme/other": {"main": headSHA}},
	})

	require.NoError(t, err)
	require.Len(t, w.Store.Syncs, 1)
	assert.Equal(t, domain.TemplateID("tmpl-2"), w.Store.Syncs[0].TemplateID)
}

func TestSyncMovedTemplatesStopsOnceItIsCancelled(t *testing.T) {
	t.Parallel()
	// The api shuts down while the first repository answers: the second is
	// not asked, and the poll doesn't read as having gone through them all.
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))
	givenTemplate(w, "tmpl-2", "other", "web", syncedAt(syncedSHA))
	ctx, cancel := context.WithCancel(context.Background())
	r := &remote{meanwhile: cancel}

	err := w.Service.SyncMovedTemplates(ctx, r)

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []asked{{"acme/infra", []string{"main"}}}, r.asked)
}

// @openspec backend/templates/catalogue#no-such-branch
func TestSyncMovedTemplatesLeavesATemplateWhoseBranchIsGone(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{heads: map[string]map[string]string{"acme/infra": {}}})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Syncs)
}

func TestSyncMovedTemplatesSkipsASyncItCannotQueue(t *testing.T) {
	t.Parallel()
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))
	w.Store.RefuseEnqueue = errors.New("outbox unavailable")

	err := w.Service.SyncMovedTemplates(context.Background(), &remote{heads: map[string]map[string]string{"acme/infra": {"main": headSHA}}})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Syncs)
}

func TestSyncMovedTemplatesLeavesATemplateSomeoneSyncedWhileItAsked(t *testing.T) {
	t.Parallel()
	// The list is read before GitHub answers, which can take seconds per
	// repository: a Sync pressed meanwhile is not doubled.
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))
	r := &remote{heads: map[string]map[string]string{"acme/infra": {"main": headSHA}}}
	r.meanwhile = func() {
		template := w.Store.Templates["tmpl-1"]
		template.LatestSync = &domain.LatestTemplateSync{Status: domain.TemplateSyncStatePending, SourceRef: "main", RequestedAt: apptest.Now}
		w.Store.Templates["tmpl-1"] = template
	}

	err := w.Service.SyncMovedTemplates(context.Background(), r)

	require.NoError(t, err)
	assert.Empty(t, w.Store.Syncs)
}

func TestSyncMovedTemplatesLeavesATemplateWhoseRefChangedWhileItAsked(t *testing.T) {
	t.Parallel()
	// A sync of the old ref would become the newest sync and hide the outcome
	// of the change's own.
	w := apptest.NewWorld(t)
	givenTemplate(w, "tmpl-1", "infra", "web", syncedAt(syncedSHA))
	r := &remote{heads: map[string]map[string]string{"acme/infra": {"main": headSHA}}}
	r.meanwhile = func() {
		template := w.Store.Templates["tmpl-1"]
		template.SourceRef = "release"
		w.Store.Templates["tmpl-1"] = template
	}

	err := w.Service.SyncMovedTemplates(context.Background(), r)

	require.NoError(t, err)
	assert.Empty(t, w.Store.Syncs)
}
