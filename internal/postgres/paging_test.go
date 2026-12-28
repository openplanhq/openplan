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

// @openspec ui/stacks#the-order-of-the-list
func TestAStacksPageStartsRightAfterItsCursor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-1', $1, 'one', 'one', 'user-1', $2),
			('stack-2', $1, 'two', 'two', 'user-1', $3),
			('stack-3', $1, 'three', 'three', 'user-1', $3)`, tenantA, createdEarlier, createdLater)

	page, err := f.store.ListStacksPage(t.Context(), tenantA, &app.StackPageCursor{CreatedAt: createdLater, ID: "stack-3"}, 10, "")

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-2", "stack-1"}, keys(page, func(stack domain.Stack) domain.StackID { return stack.ID }))
}

// No cursor here: the newest stack doesn't match, and the page holds two, so a
// filter put on the page instead of on every stack would miss the oldest.
// @openspec ui/stacks#filter-by-name
func TestSearchingStacksFindsPartOfANameOrASlugWhateverTheCase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.exec(`insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-1', $1, 'Payments', 'payments', 'user-1', $2),
			('stack-2', $1, 'Billing', 'pay-eu', 'user-1', $3),
			('stack-3', $1, 'Search', 'search', 'user-1', $3)`, tenantA, createdEarlier, createdLater)

	found, err := f.store.ListStacksPage(t.Context(), tenantA, nil, 2, "PAY")

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-2", "stack-1"}, keys(found, func(stack domain.Stack) domain.StackID { return stack.ID }))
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
