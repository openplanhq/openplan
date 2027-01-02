package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// Every paged list reads the rows strictly after its cursor, the last row of
// the page before. Each test arranges three rows, puts the cursor on the one
// the list holds first, and expects exactly the two after it. The cursor's own
// row coming back would mean a < slipped to <=, and the client would see that
// row twice.
//
// The newest-first lists order by created time and then id, and their cursor
// shares its created time with the row after it, which only the id puts
// second. A cursor compared on the time alone would skip that row, and the
// client would never see it.

var (
	createdEarlier = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	createdLater   = createdEarlier.Add(time.Hour)
)

// keys lists the key of each row a page holds, in the order it holds them.
func keys[Row, Key any](rows []Row, key func(Row) Key) []Key {
	listed := make([]Key, 0, len(rows))
	for _, row := range rows {
		listed = append(listed, key(row))
	}
	return listed
}

// @openspec ui/templates#the-order-of-the-list
func TestATemplatesPageStartsRightAfterItsCursor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path, created_at)
		values ('tmpl-1', $1, 'acme', 'infra', 'main', 'one', $2),
			('tmpl-2', $1, 'acme', 'infra', 'main', 'two', $3),
			('tmpl-3', $1, 'acme', 'infra', 'main', 'three', $3)`, tenantA, createdEarlier, createdLater)

	page, err := f.store.ListTemplatesPage(t.Context(), tenantA, &app.TemplateCursor{CreatedAt: createdLater, ID: "tmpl-3"}, 10)

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateID{"tmpl-2", "tmpl-1"}, keys(page, func(template domain.Template) domain.TemplateID { return template.ID }))
}

// @openspec ui/add-template#another-revision
// @openspec ui/change-revision#what-you-can-choose-from
// @openspec ui/registered-template#the-order-of-the-list
func TestATemplatesRevisionsPageStartsRightAfterItsCursor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ('tmpl-1', $1, 'acme', 'infra', 'main', 'web')`, tenantA)
	// Each revision's id doubles as its commit, so no two share one.
	f.exec(`insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref,
			resolved_commit_sha, root_path, name, status, created_at)
		values ('rev-1', $1, 'tmpl-1', 'acme', 'infra', 'main', 'rev-1', 'web', 'web', 'active', $2),
			('rev-2', $1, 'tmpl-1', 'acme', 'infra', 'main', 'rev-2', 'web', 'web', 'active', $3),
			('rev-3', $1, 'tmpl-1', 'acme', 'infra', 'main', 'rev-3', 'web', 'web', 'active', $3)`, tenantA, createdEarlier, createdLater)

	page, err := f.store.ListTemplateRevisionsBySourcePage(t.Context(), tenantA, "tmpl-1", &app.TemplateRevisionCursor{CreatedAt: createdLater, ID: "rev-3"}, 10)

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRevisionID{"rev-2", "rev-1"}, keys(page, func(revision domain.TemplateRevision) domain.TemplateRevisionID { return revision.ID }))
}

// lastActive is a stack as the list orders it: what last happened on it, at a
// time on the morning of createdEarlier's day. With a run in progress it is
// running.
type lastActive struct {
	id      domain.StackID
	kind    string
	minute  int
	running bool
}

// lastActives arranges each stack in tenant A, named after its id.
func (f fixture) lastActives(stacks ...lastActive) {
	f.t.Helper()
	for _, stack := range stacks {
		f.exec(`insert into stacks (id, tenant_id, name, slug, created_by, created_at) values ($1, $2, $1, $1, 'user-1', $3)`,
			stack.id, tenantA, createdEarlier)
		if stack.running {
			f.runOnStack(stack.id, domain.TemplateRunRunning)
		}
		f.exec(`update stack_activity set last_activity = $2, last_activity_at = $3::timestamptz + make_interval(mins => $4) where stack_id = $1`,
			stack.id, stack.kind, createdEarlier, stack.minute)
	}
}

// runOnStack installs a template on the stack and gives it one run in status.
func (f fixture) runOnStack(stack domain.StackID, status domain.TemplateRunStatus) {
	f.t.Helper()
	install := domain.StackTemplateID("st-" + stack)
	f.stackTemplate(tenantA, install)
	f.exec(`update stack_templates set stack_id = $2 where id = $1`, install, stack)
	// The fixture installs in stack-1, which these lists have no use for.
	f.exec(`delete from stacks where id = 'stack-1'`)
	f.run(run{tenant: tenantA, id: domain.TemplateRunID("run-" + stack), stackTemplate: install, operation: domain.OperationApply,
		status: status, revision: desiredRevision, config: desiredConfig, number: 1})
}

func (f fixture) stackPage(after *app.StackPageCursor, limit int, words ...string) []app.ListedStack {
	f.t.Helper()
	return f.visibleStackPage(nil, after, limit, words...)
}

// visibleStackPage is stackPage among the stacks visible names.
func (f fixture) visibleStackPage(visible []domain.StackID, after *app.StackPageCursor, limit int, words ...string) []app.ListedStack {
	f.t.Helper()
	page, err := f.store.ListStacksPage(f.t.Context(), tenantA, visible, after, limit, words)
	require.NoError(f.t, err)
	return page
}

func listedID(stack app.ListedStack) domain.StackID { return stack.ID }

// Its run began before anything else here happened.
// @openspec ui/stacks#stacks-that-are-running
func TestAStackThatIsRunningComesBeforeEveryStackThatIsNot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.lastActives(lastActive{id: "just-ran", kind: "ran", minute: 59}, lastActive{id: "running", kind: "ran", minute: 1, running: true})

	page := f.stackPage(nil, 10)

	assert.Equal(t, []domain.StackID{"running", "just-ran"}, keys(page, listedID))
}

// The page's query names the statuses itself, for speed, so this is what holds
// it to the one definition of a run in progress.
// @openspec ui/stacks#stacks-that-are-running
// @openspec ui/stacks#a-stack-whose-plan-waits
func TestAStackIsRunningWhileARunOnItIsInProgress(t *testing.T) {
	t.Parallel()
	for _, status := range domain.AllTemplateRunStatuses {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.lastActives(lastActive{id: "stack-2", kind: "created"})
			f.runOnStack("stack-2", status)

			page := f.stackPage(nil, 1)

			require.Equal(t, []domain.StackID{"stack-2"}, keys(page, listedID))
			assert.Equal(t, status.InProgress(), page[0].Activity.Kind == domain.StackRunning)
		})
	}
}

// @openspec ui/stacks#stacks-that-arent-running
// @openspec ui/stacks#a-stack-where-nothing-has-happened
// @openspec ui/stacks#a-stack-whose-plan-waits
// @openspec ui/stacks#what-counts-as-a-change
func TestStacksThatAreNotRunningComeByWhenTheyWereLastActiveWhateverItWas(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.lastActives(lastActive{id: "created", kind: "created", minute: 1}, lastActive{id: "ran", kind: "ran", minute: 2},
		lastActive{id: "changed", kind: "changed", minute: 3}, lastActive{id: "created-last", kind: "created", minute: 4})

	page := f.stackPage(nil, 10)

	assert.Equal(t, []domain.StackID{"created-last", "changed", "ran", "created"}, keys(page, listedID))
	assert.Equal(t, domain.StackActivity{Kind: domain.StackChanged, At: createdEarlier.Add(3 * time.Minute)}, utc(page[1].Activity))
}

func utc(activity domain.StackActivity) domain.StackActivity {
	activity.At = activity.At.UTC()
	return activity
}

// Two of the running stacks share their time, and two of the others, so a
// cursor compared on the time alone would skip one. In each part the one that
// was active first has the highest id, so an order by id alone shows.
// @openspec ui/stacks#several-that-are-running
func TestAStacksPageStartsRightAfterItsCursor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.lastActives(
		lastActive{id: "run-3", kind: "ran", minute: 2, running: true}, lastActive{id: "run-2", kind: "ran", minute: 2, running: true},
		lastActive{id: "run-9", kind: "changed", minute: 1, running: true},
		lastActive{id: "idle-3", kind: "ran", minute: 9}, lastActive{id: "idle-2", kind: "changed", minute: 9}, lastActive{id: "idle-9", kind: "created", minute: 0},
	)
	cursor := func(running bool, minute int, id domain.StackID) *app.StackPageCursor {
		return &app.StackPageCursor{Running: running, LastActivityAt: createdEarlier.Add(time.Duration(minute) * time.Minute), ID: id}
	}
	cases := map[string]struct {
		after *app.StackPageCursor
		want  []domain.StackID
	}{
		"the first page":                {nil, []domain.StackID{"run-3", "run-2", "run-9"}},
		"after the first running":       {cursor(true, 2, "run-3"), []domain.StackID{"run-2", "run-9", "idle-3"}},
		"after the last running":        {cursor(true, 1, "run-9"), []domain.StackID{"idle-3", "idle-2", "idle-9"}},
		"after the first of the others": {cursor(false, 9, "idle-3"), []domain.StackID{"idle-2", "idle-9"}},
		"after the last there is":       {cursor(false, 0, "idle-9"), []domain.StackID{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, keys(f.stackPage(tc.after, 3), listedID))
		})
	}
}

// Every word has to be somewhere in the name, the slug or a tag, each in any of
// them, and a tag reads key:value. Atlas is what "100%" and "g_e" would find as
// LIKE patterns.
// @openspec ui/stacks#several-words
// @openspec ui/stacks#part-of-a-word-in-capitals-or-not
// @openspec ui/stacks#a-tag
// @openspec ui/stacks#a-slug-that-isnt-shown
func TestSearchingStacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`insert into stacks (id, tenant_id, name, slug, tags_json, created_by, created_at) values
		('network', $1, 'Shared networking', 'net-core', '{"env": "production", "team": "platform"}', 'user-1', $2),
		('trial', $1, 'Production trial', 'production-trial', '{"env": "dev"}', 'user-1', $2),
		('discounts', $1, 'Save 100%', 'save-100', '{}', 'user-1', $2),
		('billing', $1, 'Billing_EU', 'billing-eu', '{"team": "payments"}', 'user-1', $2),
		('atlas', $1, 'Atlas 1000', 'big-edge', '{}', 'user-1', $2)`, tenantA, createdEarlier)
	cases := map[string]struct {
		words []string
		want  []domain.StackID
	}{
		"nothing typed":                                   {nil, []domain.StackID{"trial", "network", "discounts", "billing", "atlas"}},
		"words of two tags, in any order":                 {[]string{"plat", "prod"}, []domain.StackID{"network"}},
		"words of the name and a tag":                     {[]string{"shared", "platform"}, []domain.StackID{"network"}},
		"a word one of them lacks":                        {[]string{"shared", "payments"}, []domain.StackID{}},
		"part of a word, in capitals":                     {[]string{"PROD"}, []domain.StackID{"trial", "network"}},
		"a slug":                                          {[]string{"net-core"}, []domain.StackID{"network"}},
		"a slug its name gives, which its row leaves out": {[]string{"production-trial"}, []domain.StackID{"trial"}},
		"a tag without its space":                         {[]string{"env:production"}, []domain.StackID{"network"}},
		"a tag as shown, which is two words":              {[]string{"env:", "production"}, []domain.StackID{"trial", "network"}},
		"a percent sign, which matches itself":            {[]string{"100%"}, []domain.StackID{"discounts"}},
		"an underscore, which matches itself":             {[]string{"g_e"}, []domain.StackID{"billing"}},
		"a word nobody has":                               {[]string{"zzz"}, []domain.StackID{}},
		"half of one tag and half of the next":            {[]string{"productionteam"}, []domain.StackID{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, keys(f.stackPage(nil, 10, tc.words...), listedID))
		})
	}
}

func TestAnotherTenantsRunningStacksAreInNoPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.lastActives(lastActive{id: "running", kind: "ran", running: true})

	page, err := f.store.ListStacksPage(t.Context(), tenantB, nil, nil, 10, nil)

	require.NoError(t, err)
	assert.Empty(t, page)
}

// The stacks that were active last don't match, and the page holds one of each
// kind, so a search put on the page instead of on every stack would find none.
// @openspec ui/stacks#a-stack-that-isnt-loaded-yet
func TestSearchingStacksLooksPastThePage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.lastActives(lastActive{id: "web-1", kind: "ran", minute: 9, running: true}, lastActive{id: "pay-1", kind: "ran", minute: 1, running: true},
		lastActive{id: "web-2", kind: "ran", minute: 8}, lastActive{id: "pay-2", kind: "ran", minute: 0})

	found := f.stackPage(nil, 2, "pay")

	assert.Equal(t, []domain.StackID{"pay-1", "pay-2"}, keys(found, listedID))
}

// mixedVisibility is three running stacks and three others, of which the
// caller may view one running pair and one idle pair: run-3 and run-9, idle-2
// and idle-9. The stacks they can't view sit between those they can in each
// part, so a page that held them, or stopped at them, would show.
func (f fixture) mixedVisibility() []domain.StackID {
	f.t.Helper()
	f.lastActives(
		lastActive{id: "run-3", kind: "ran", minute: 2, running: true}, lastActive{id: "run-2", kind: "ran", minute: 2, running: true},
		lastActive{id: "run-9", kind: "changed", minute: 1, running: true},
		lastActive{id: "idle-3", kind: "ran", minute: 9}, lastActive{id: "idle-2", kind: "changed", minute: 9}, lastActive{id: "idle-9", kind: "created", minute: 0},
	)
	return []domain.StackID{"idle-9", "run-3", "idle-2", "run-9"}
}

// Four stacks are visible and the page holds three, so the limit counts
// visible stacks, not stacks read; the running ones still come first; and a
// cursor resumes after the stack it names whether or not that one is visible.
// @openspec ui/stacks#few-stacks-you-can-see-among-many
// @openspec backend/auth/visibility#the-next-page-and-a-search
func TestAStacksPageHoldsOnlyTheVisibleStacksFromItsCursor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	visible := f.mixedVisibility()
	cursor := func(running bool, minute int, id domain.StackID) *app.StackPageCursor {
		return &app.StackPageCursor{Running: running, LastActivityAt: createdEarlier.Add(time.Duration(minute) * time.Minute), ID: id}
	}
	cases := map[string]struct {
		after *app.StackPageCursor
		want  []domain.StackID
	}{
		"the first page":                          {nil, []domain.StackID{"run-3", "run-9", "idle-2"}},
		"after the first running":                 {cursor(true, 2, "run-3"), []domain.StackID{"run-9", "idle-2", "idle-9"}},
		"after a running one they can't view":     {cursor(true, 2, "run-2"), []domain.StackID{"run-9", "idle-2", "idle-9"}},
		"after the last running":                  {cursor(true, 1, "run-9"), []domain.StackID{"idle-2", "idle-9"}},
		"after one of the others they can't view": {cursor(false, 9, "idle-3"), []domain.StackID{"idle-2", "idle-9"}},
		"after the last there is":                 {cursor(false, 0, "idle-9"), []domain.StackID{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, keys(f.visibleStackPage(visible, tc.after, 3), listedID))
		})
	}
}

// @openspec ui/stacks#a-stack-you-cant-see
func TestSearchingStacksFindsOnlyTheVisibleOnes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	visible := f.mixedVisibility()

	found := f.visibleStackPage(visible, nil, 10, "idle")

	assert.Equal(t, []domain.StackID{"idle-2", "idle-9"}, keys(found, listedID))
}

// An empty set is a caller who may view nothing, not one who may view all.
func TestAStacksPageOfNoVisibleStackIsEmpty(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.mixedVisibility()

	assert.Empty(t, f.visibleStackPage([]domain.StackID{}, nil, 10))
}

// The stacks share their creation time, so they go by id.
func TestListingStacksHoldsOnlyTheVisibleOnesNewestFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	visible := f.mixedVisibility()
	cases := map[string]struct {
		visible []domain.StackID
		want    []domain.StackID
	}{
		"every stack":          {nil, []domain.StackID{"run-9", "run-3", "run-2", "idle-9", "idle-3", "idle-2"}},
		"the visible ones":     {visible, []domain.StackID{"run-9", "run-3", "idle-9", "idle-2"}},
		"none of them visible": {[]domain.StackID{}, []domain.StackID{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stacks, err := f.store.ListStacks(t.Context(), tenantA, tc.visible)

			require.NoError(t, err)
			assert.Equal(t, tc.want, keys(stacks, func(stack domain.Stack) domain.StackID { return stack.ID }))
		})
	}
}

func TestAnActorsQueuedWorkPageStartsRightAfterItsCursor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`insert into work_queue (id, kind, resource_key, payload, actor_subject, tenant_id, created_at)
		values (1, 'job', 'export-1', '{}', 'user-1', $1, $2),
			(2, 'job', 'export-2', '{}', 'user-1', $1, $3),
			(3, 'job', 'export-3', '{}', 'user-1', $1, $3)`, tenantA, createdEarlier, createdLater)

	page, err := f.store.ListByActor(t.Context(), string(tenantA), "user-1", &queue.Cursor{CreatedAt: createdLater, ID: 3}, 10)

	require.NoError(t, err)
	assert.Equal(t, []int64{2, 1}, keys(page, func(status queue.Status) int64 { return status.ID }))
}

func TestAUserSearchPageStartsRightAfterItsCursor(t *testing.T) {
	t.Parallel()
	// Ordered by display name and then sub: two users named Ann, then Bob.
	// The cursor's name is the next user's too, so a cursor compared on the
	// name alone would skip the second Ann.
	f := newFixture(t)
	f.exec(`insert into users (sub, email, display_name, first_seen_at, last_seen_at)
		values ('ann-1', '', 'Ann', $1, $1), ('ann-2', '', 'Ann', $1, $1), ('bob', '', 'Bob', $1, $1)`, createdEarlier)

	page, err := f.store.SearchUsers(t.Context(), "", &app.UserCursor{DisplayName: "Ann", Sub: "ann-1"}, 10)

	require.NoError(t, err)
	assert.Equal(t, []string{"ann-2", "bob"}, keys(page, func(user app.UserProfile) string { return user.Sub }))
}

// @openspec ui/runs#the-order-of-the-list
func TestARunsPageStartsRightBelowItsRunNumber(t *testing.T) {
	t.Parallel()
	// Newest first by run number, which is unique per stack template.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: "run-1", stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 1})
	f.run(run{tenant: tenantA, id: "run-2", stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 2})
	f.run(run{tenant: tenantA, id: "run-3", stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 3})

	page, err := f.store.ListTemplateRunsPage(t.Context(), tenantA, webTemplate, 3, 10)

	require.NoError(t, err)
	assert.Equal(t, []int{2, 1}, keys(page, func(run domain.TemplateRun) int { return run.RunNumber }))
}

func TestARunsResourceChangesPageStartsRightAfterItsPosition(t *testing.T) {
	t.Parallel()
	// In reading order, by position.
	f := runIn(t, domain.TemplateRunWaitingApproval)
	f.exec(`insert into template_run_resource_changes (tenant_id, run_id, position, address, mode, type, name, provider_name, action)
		values ($1, $2, 0, 'aws_s3_bucket.logs', 'managed', 'aws_s3_bucket', 'logs', 'aws', 'create'),
			($1, $2, 1, 'aws_s3_bucket.site', 'managed', 'aws_s3_bucket', 'site', 'aws', 'create'),
			($1, $2, 2, 'aws_s3_bucket.www', 'managed', 'aws_s3_bucket', 'www', 'aws', 'create')`, tenantA, webRun)

	page, err := f.store.ListTemplateRunResourceChangesPage(t.Context(), tenantA, webRun, 0, 10)

	require.NoError(t, err)
	assert.Equal(t, []int{1, 2}, keys(page, func(change domain.PlanResourceChange) int { return change.Position }))
}
