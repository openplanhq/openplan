package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// What a read returns, beyond whether it is allowed: a list holds only what
// the caller may see, never another stack's items or another tenant's, and
// the reads that name people hand out emails only to those who manage access.
//
// OpenFGA's tuples carry no tenant (there is one platform per deployment), so
// a role on a stack reaches it whatever tenant a request names. Tenant
// isolation rests on the repository reads, which every list and get here is
// scoped by.

const otherTenant domain.TenantID = "tenant-2"

// givenThreeStacks is the fixture's stack-1, stack-2 beside it in the same
// tenant, and stack-3 in another tenant, newest last to oldest first.
func givenThreeStacks(w *apptest.World) {
	w.GivenStack()
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
	w.GivenStackIn(otherTenant, "stack-3", "Ledger", apptest.Now.Add(-12*time.Hour))
}

func stackIDs(stacks []app.ListedStack) []domain.StackID {
	ids := []domain.StackID{}
	for _, stack := range stacks {
		ids = append(ids, stack.ID)
	}
	return ids
}

// @openspec ui/stacks#whose-stacks
func TestListStacks_ListsOnlyTheStacksTheCallerCanView(t *testing.T) {
	// reader owns stack-3, but it is another tenant's.
	w := apptest.NewWorld(t)
	givenThreeStacks(w)
	w.GrantStack(reader, authorization.RelationViewer)
	w.GrantOn(reader, "stack-3", authorization.RelationOwner)

	page, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: firstPage})

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-1"}, stackIDs(page.Items))
}

// @openspec backend/auth/roles#a-platform-viewer
func TestListStacks_PlatformViewerSeesEveryStackOfTheTenantAndNoOther(t *testing.T) {
	// Newest first: stack-2 was created a day after stack-1.
	w := apptest.NewWorld(t)
	givenThreeStacks(w)
	w.GrantPlatform(reader, authorization.RelationViewer)

	page, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: firstPage})

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-2", "stack-1"}, stackIDs(page.Items))
}

// An administrator's list skips the per-stack checks, so the tenant filter is
// all that stands between them and another tenant's stacks.
func TestListStacks_PlatformAdminSeesEveryStackOfTheTenantAndNoOther(t *testing.T) {
	w := apptest.NewWorld(t)
	givenThreeStacks(w)
	w.GrantPlatform(admin, authorization.RelationAdmin)

	page, err := w.Service.ListStacks(apptest.As(admin), app.ListStacksCommand{TenantID: apptest.Tenant, Page: firstPage})

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-2", "stack-1"}, stackIDs(page.Items))
}

func TestGetStack_AnotherTenantsStackIsNotFoundEvenToItsOwner(t *testing.T) {
	w := apptest.NewWorld(t)
	givenThreeStacks(w)
	w.GrantOn(reader, "stack-3", authorization.RelationOwner)

	_, err := w.Service.GetStack(apptest.As(reader), app.GetStackCommand{TenantID: apptest.Tenant, StackID: "stack-3"})

	require.ErrorIs(t, err, app.ErrNotFound)
}

// givenAnotherStacksRun is givenEveryReadTarget with stack-2 beside it, whose
// st-2's run #3, run-other, has a plan-1 and an apply-1 log of its own.
func givenAnotherStacksRun(w *apptest.World) {
	givenEveryReadTarget(w)
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
	w.Store.StackTemplates["st-2"] = domain.StackTemplate{ID: "st-2", TenantID: apptest.Tenant, StackID: "stack-2", TemplateID: apptest.TemplateID, Lifecycle: domain.StackTemplateActive}
	w.Store.Runs["run-other"] = domain.TemplateRun{ID: "run-other", TenantID: apptest.Tenant, StackTemplateID: "st-2", Status: domain.TemplateRunCompleted, RunNumber: 3, CompletedAt: apptest.Now}
	w.Store.Logs = append(w.Store.Logs, plan1Log("run-other"), domain.TemplateRunLog{
		TenantID: apptest.Tenant, RunID: "run-other", Name: "apply-1", RunPhase: domain.RunPhaseApply, Seq: 1,
		Command: domain.TerraformCommandApply, State: domain.TemplateRunLogComplete, ObjectKey: "logs/run-other/apply-1",
	})
	w.Store.LogBodies["logs/run-other/apply-1"] = []byte("Apply complete!\n")
}

func TestListTemplateRuns_ListsOnlyThatTemplatesRuns(t *testing.T) {
	// reader views both stacks, so only the template and the tenant can
	// keep run-other and run-elsewhere out; run-elsewhere is another tenant's
	// filed under the same template id.
	w := apptest.NewWorld(t)
	givenAnotherStacksRun(w)
	w.Store.Runs["run-elsewhere"] = domain.TemplateRun{ID: "run-elsewhere", TenantID: otherTenant, StackTemplateID: apptest.StackTemplateID, RunNumber: 6}
	w.GrantStack(reader, authorization.RelationViewer)
	w.GrantOn(reader, "stack-2", authorization.RelationViewer)

	page, err := w.Service.ListTemplateRuns(apptest.As(reader), app.ListTemplateRunsCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Page: firstPage})

	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, apptest.RunID, page.Items[0].ID)
}

func TestGetTemplateRunByNumber_NumberOnlyAnotherTemplateHasIsNotFound(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAnotherStacksRun(w)
	w.GrantStack(reader, authorization.RelationViewer)
	w.GrantOn(reader, "stack-2", authorization.RelationViewer)

	_, err := w.Service.GetTemplateRunByNumber(apptest.As(reader), app.GetTemplateRunByNumberCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, RunNumber: 3})

	require.ErrorIs(t, err, app.ErrNotFound)
}

// The log is looked up under the run the caller was authorized on, so a run
// they can view is no way into the logs of one they can't.
// @openspec backend/auth/visibility#through-a-run-or-a-stack-they-can-see
func TestGetTemplateRunLog_LogOfARunTheCallerCannotViewIsNotFoundThroughOneTheyCan(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAnotherStacksRun(w)
	w.GrantStack(reader, authorization.RelationViewer)

	_, err := w.Service.GetTemplateRunLog(apptest.As(reader), app.GetTemplateRunLogCommand{TenantID: apptest.Tenant, RunID: apptest.RunID, Name: "apply-1"})

	require.ErrorIs(t, err, app.ErrNotFound)
}

// @openspec backend/auth/visibility#a-list
func TestListTemplateRunLogs_ListsOnlyThatRunsLogs(t *testing.T) {
	// run-other's plan-1 shares a name with run-7's; the other tenant's row
	// shares run-7's id.
	w := apptest.NewWorld(t)
	givenAnotherStacksRun(w)
	elsewhere := plan1Log(apptest.RunID)
	elsewhere.TenantID = otherTenant
	elsewhere.Name = "apply-1"
	w.Store.Logs = append(w.Store.Logs, elsewhere)
	w.GrantStack(reader, authorization.RelationViewer)
	w.GrantOn(reader, "stack-2", authorization.RelationViewer)

	logs, err := w.Service.ListTemplateRunLogs(apptest.As(reader), app.ListTemplateRunLogsCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, apptest.RunID, logs[0].RunID)
	assert.Equal(t, "plan-1", logs[0].Name)
}

func TestListTemplates_ListsOnlyTheTenantsTemplates(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.Store.Templates["tpl-elsewhere"] = domain.Template{ID: "tpl-elsewhere", TenantID: otherTenant, RepoOwner: "rival", RepoName: "infra"}
	w.GrantPlatform(reader, authorization.RelationViewer)

	page, err := w.Service.ListTemplates(apptest.As(reader), app.ListTemplatesCommand{TenantID: apptest.Tenant, Page: firstPage})

	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, apptest.TemplateID, page.Items[0].ID)
}

// @openspec backend/auth/visibility#a-list
func TestListTemplateRevisionsForTemplate_ListsOnlyThatTemplatesRevisions(t *testing.T) {
	// rev-other is another template's; rev-elsewhere is another tenant's,
	// filed under the same template id.
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.Store.Revisions["rev-other"] = domain.TemplateRevision{ID: "rev-other", TenantID: apptest.Tenant, TemplateID: "tpl-other"}
	w.Store.Revisions["rev-elsewhere"] = domain.TemplateRevision{ID: "rev-elsewhere", TenantID: otherTenant, TemplateID: apptest.TemplateID}
	w.GrantPlatform(reader, authorization.RelationViewer)

	page, err := w.Service.ListTemplateRevisionsForTemplate(apptest.As(reader), app.ListTemplateRevisionsForTemplateCommand{TenantID: apptest.Tenant, TemplateID: apptest.TemplateID, Page: firstPage})

	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, apptest.RevisionID, page.Items[0].ID)
}

// @openspec ui/environment#adding-to-a-template
func TestListCredentials_StackScopeListsOnlyThatStacksCredentials(t *testing.T) {
	// The stack template's credential is a different scope, and stack-2's a
	// different stack.
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{ID: "cred-other", TenantID: apptest.Tenant, StackID: "stack-2", Name: "TOKEN", Ciphertext: "x", Sensitive: true})
	w.GrantStack(owner, authorization.RelationOwner)

	listed, err := w.Service.ListCredentials(apptest.As(owner), app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID})

	require.NoError(t, err)
	assert.Equal(t, []app.CredentialMetadata{{
		ID: apptest.CredentialID, Name: "AWS_REGION", Scope: domain.CredentialScopeStack, StackID: apptest.StackID,
		Sensitive: false, Value: "eu-west-1", CreatedAt: apptest.Now,
	}}, listed)
}

// signedIn projects sub with an email, as the sign-in callback does.
func signedIn(w *apptest.World, sub, name, email string) {
	w.Store.Users[sub] = app.UserProfile{Sub: sub, DisplayName: name, Email: email}
}

// people is a stack-1 owner and viewer, stack-2's owner, and a platform
// administrator and editor, each signed in with an email.
func givenPeople(w *apptest.World) {
	w.GivenStack()
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
	signedIn(w, owner, "Olive", "olive@example.com")
	signedIn(w, "pat", "Pat", "pat@example.com")
	signedIn(w, "sid", "Sid", "sid@example.com")
	signedIn(w, admin, "Ada", "ada@example.com")
	signedIn(w, "ed", "Ed", "ed@example.com")
	w.GrantStack(owner, authorization.RelationOwner)
	w.GrantStack("pat", authorization.RelationViewer)
	w.GrantOn("sid", "stack-2", authorization.RelationOwner)
	w.GrantPlatform(admin, authorization.RelationAdmin)
	w.GrantPlatform("ed", authorization.RelationEditor)
}

// Who holds a role on the platform reaches the stack through it, but holds no
// grant on it, so isn't listed.
// @openspec ui/access#on-a-stack
func TestListStackGrants_IsThatStacksGrantsWithTheirEmailsAndNoOthers(t *testing.T) {
	w := apptest.NewWorld(t)
	givenPeople(w)

	result, err := w.Service.ListStackGrants(apptest.As(owner), app.ListStackGrantsCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})

	require.NoError(t, err)
	assert.ElementsMatch(t, []app.GrantView{
		{UserSub: owner, Role: "owner", DisplayName: "Olive", Email: "olive@example.com"},
		{UserSub: "pat", Role: "viewer", DisplayName: "Pat", Email: "pat@example.com"},
	}, result.Grants)
}

// @openspec ui/access#on-the-platform
func TestListPlatformGrants_IsThePlatformsGrantsWithTheirEmailsAndNoStacks(t *testing.T) {
	w := apptest.NewWorld(t)
	givenPeople(w)

	result, err := w.Service.ListPlatformGrants(apptest.As(admin), app.ListPlatformGrantsCommand{TenantID: apptest.Tenant})

	require.NoError(t, err)
	assert.ElementsMatch(t, []app.GrantView{
		{UserSub: admin, Role: "admin", DisplayName: "Ada", Email: "ada@example.com"},
		{UserSub: "ed", Role: "editor", DisplayName: "Ed", Email: "ed@example.com"},
	}, result.Grants)
}

// The search is a directory of everyone who has signed in, not of the
// stack's members (docs/openapi.yaml): an operator of one stack finds people
// who hold no role on it, emails included. Pinned so that narrowing or
// widening it is a decision.
// @openspec ui/access#finding-someone
func TestSearchUsers_StackOperatorFindsEveryoneSignedInWithTheirEmails(t *testing.T) {
	// "example" is in every email; the answer is ordered by display name.
	w := apptest.NewWorld(t)
	givenPeople(w)
	w.GrantStack("otis", authorization.RelationOperator)

	page, err := w.Service.SearchUsers(apptest.As("otis"), app.SearchUsersCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, Query: "example", Page: firstPage})

	require.NoError(t, err)
	assert.Equal(t, []app.UserProfile{
		{Sub: admin, DisplayName: "Ada", Email: "ada@example.com"},
		{Sub: "ed", DisplayName: "Ed", Email: "ed@example.com"},
		{Sub: owner, DisplayName: "Olive", Email: "olive@example.com"},
		{Sub: "pat", DisplayName: "Pat", Email: "pat@example.com"},
		{Sub: "sid", DisplayName: "Sid", Email: "sid@example.com"},
	}, page.Items)
}

// An owner gives people roles, so they find whoever has signed in: sid, whose
// role is on another stack, and nora, who has none anywhere.
// @openspec backend/auth/visibility#someone-with-no-role-yet
func TestSearchUsers_StackOwnerFindsSomeoneWithNoRoleOnTheStack(t *testing.T) {
	w := apptest.NewWorld(t)
	givenPeople(w)
	signedIn(w, "nora", "Nora", "nora@example.com")

	byName, err := w.Service.SearchUsers(apptest.As(owner), app.SearchUsersCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, Query: "nor", Page: firstPage})
	require.NoError(t, err)
	byEmail, err := w.Service.SearchUsers(apptest.As(owner), app.SearchUsersCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, Query: "sid@", Page: firstPage})
	require.NoError(t, err)

	assert.Equal(t, []app.UserProfile{{Sub: "nora", DisplayName: "Nora", Email: "nora@example.com"}}, byName.Items)
	assert.Equal(t, []app.UserProfile{{Sub: "sid", DisplayName: "Sid", Email: "sid@example.com"}}, byEmail.Items)
}

// givenStacksByAge is stack-1, then stack-2, then stack-4, each a day
// newer than the last; reader views stack-1 and stack-4, not stack-2.
func givenStacksByAge(w *apptest.World, names ...string) {
	w.GivenStackIn(apptest.Tenant, "stack-1", names[0], apptest.Now.Add(-48*time.Hour))
	w.GivenStackIn(apptest.Tenant, "stack-2", names[1], apptest.Now.Add(-24*time.Hour))
	w.GivenStackIn(apptest.Tenant, "stack-4", names[2], apptest.Now)
	w.GrantOn(reader, "stack-1", authorization.RelationViewer)
	w.GrantOn(reader, "stack-4", authorization.RelationViewer)
}

// The next page starts after the last stack handed out, and the stack between
// the two, which the caller can't view, is left out of it.
// @openspec backend/auth/visibility#the-next-page-and-a-search
func TestListStacks_NextPageHoldsOnlyStacksTheCallerCanView(t *testing.T) {
	w := apptest.NewWorld(t)
	givenStacksByAge(w, "Payments", "Billing", "Ledger")
	first, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: app.PageRequest{Limit: 1}})
	require.NoError(t, err)
	require.Equal(t, []domain.StackID{"stack-4"}, stackIDs(first.Items))

	next, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: app.PageRequest{Limit: 1, Cursor: first.NextCursor}})

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-1"}, stackIDs(next.Items))
}

// A cursor to a page with nothing on it would say that something is hidden.
// @openspec backend/auth/visibility#stacks-and-what-needs-attention
// @openspec ui/stacks#whose-stacks
func TestListStacks_ThereIsNoNextPageWhenOnlyStacksTheCallerCannotViewAreLeft(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStackIn(apptest.Tenant, "stack-1", "Payments", apptest.Now)
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
	w.GrantOn(reader, "stack-1", authorization.RelationViewer)

	page, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: app.PageRequest{Limit: 1}})

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-1"}, stackIDs(page.Items))
	assert.Empty(t, page.NextCursor)
}

// q matches name or slug whatever the case, and a match the caller can't
// view is still left out.
// @openspec backend/auth/visibility#the-next-page-and-a-search
// @openspec ui/stacks#a-stack-you-cant-see
func TestListStacks_QueryListsOnlyMatchingStacksTheCallerCanView(t *testing.T) {
	w := apptest.NewWorld(t)
	givenStacksByAge(w, "Payments", "Payroll", "Billing")

	page, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Query: "PAY", Page: app.PageRequest{Limit: 1}})

	require.NoError(t, err)
	assert.Equal(t, []domain.StackID{"stack-1"}, stackIDs(page.Items))
	assert.Empty(t, page.NextCursor, "a cursor would say that something is hidden")
}

// As someone types them: the words are the server's to tell apart.
// @openspec ui/stacks#several-words
// @openspec ui/stacks#a-tag
func TestListStacks_AQueryIsSearchedByItsWords(t *testing.T) {
	w := apptest.NewWorld(t)
	givenStacksByAge(w, "Payments", "Billing", "Ledger")
	stack := w.Store.Stacks["stack-1"]
	stack.Tags = map[string]string{"env": "production", "team": "platform"}
	w.Store.Stacks["stack-1"] = stack

	for _, query := range []string{"plat prod", "  prod   pay ", "env: production", "env:production"} {
		t.Run(query, func(t *testing.T) {
			page, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Query: query, Page: firstPage})

			require.NoError(t, err)
			assert.Equal(t, []domain.StackID{"stack-1"}, stackIDs(page.Items))
		})
	}
}

// One in three of 90 can be viewed, many-3 the newest of them, so the 20 on a
// page are the next 20 of those, in the list's order, and the second page
// holds the 10 left.
// @openspec backend/auth/visibility#the-next-page-and-a-search
// @openspec ui/stacks#few-stacks-you-can-see-among-many
func TestListStacks_APageIsFullHoweverFewStacksTheCallerCanView(t *testing.T) {
	w := apptest.NewWorld(t)
	givenManyStacks(w, 90)
	var viewable []domain.StackID
	for i := 3; i <= 90; i += 3 {
		id := domain.StackID(fmt.Sprintf("many-%d", i))
		w.GrantOn(reader, id, authorization.RelationViewer)
		viewable = append(viewable, id)
	}

	first, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: app.PageRequest{Limit: 20}})
	require.NoError(t, err)
	second, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: app.PageRequest{Limit: 20, Cursor: first.NextCursor}})
	require.NoError(t, err)

	assert.Equal(t, viewable[:20], stackIDs(first.Items))
	assert.Equal(t, viewable[20:], stackIDs(second.Items))
	assert.Empty(t, second.NextCursor)
}

// A tab that was open through the upgrade still holds one.
func TestListStacks_ACursorFromBeforeTheOrderChangedIsRefused(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.GrantStack(reader, authorization.RelationViewer)
	old := app.EncodeCursor("stacks", app.TemplateCursor{CreatedAt: apptest.Now, ID: "stack-1"})

	_, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Page: app.PageRequest{Limit: 20, Cursor: old}})

	assert.ErrorIs(t, err, app.ErrInvalidQuery)
}

// 200 letters of Hindi are 600 bytes.
func TestASearchIsLimitedByItsCharactersNotItsBytes(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.GrantStack(reader, authorization.RelationOwner)
	searches := map[string]func(query string) error{
		"stacks": func(query string) error {
			_, err := w.Service.ListStacks(apptest.As(reader), app.ListStacksCommand{TenantID: apptest.Tenant, Query: query, Page: firstPage})
			return err
		},
		"people": func(query string) error {
			_, err := w.Service.SearchUsers(apptest.As(reader), app.SearchUsersCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, Query: query, Page: firstPage})
			return err
		},
	}
	for name, search := range searches {
		t.Run(name, func(t *testing.T) {
			assert.NoError(t, search(strings.Repeat("न", 200)))
			assert.ErrorIs(t, search(strings.Repeat("न", 201)), app.ErrInvalidCommand)
		})
	}
}

// stackUnreadable is an engine that can't read who holds a role on one stack:
// a read of that stack's tuple fails, and so does any read of tuples that
// reaches one of its, which is how ListObjects meets it.
type stackUnreadable struct {
	storage.OpenFGADatastore
	stack string
}

var errUnreadable = errors.New("connection reset")

func (store stackUnreadable) ReadUserTuple(ctx context.Context, storeID string, filter storage.ReadUserTupleFilter, options storage.ReadUserTupleOptions) (*openfgav1.Tuple, error) {
	if filter.Object == store.stack {
		return nil, errUnreadable
	}
	return store.OpenFGADatastore.ReadUserTuple(ctx, storeID, filter, options)
}

func (store stackUnreadable) Read(ctx context.Context, storeID string, filter storage.ReadFilter, options storage.ReadOptions) (storage.TupleIterator, error) {
	return store.failingAt(store.OpenFGADatastore.Read(ctx, storeID, filter, options))
}

func (store stackUnreadable) ReadStartingWithUser(ctx context.Context, storeID string, filter storage.ReadStartingWithUserFilter, options storage.ReadStartingWithUserOptions) (storage.TupleIterator, error) {
	return store.failingAt(store.OpenFGADatastore.ReadStartingWithUser(ctx, storeID, filter, options))
}

func (store stackUnreadable) ReadUsersetTuples(ctx context.Context, storeID string, filter storage.ReadUsersetTuplesFilter, options storage.ReadUsersetTuplesOptions) (storage.TupleIterator, error) {
	return store.failingAt(store.OpenFGADatastore.ReadUsersetTuples(ctx, storeID, filter, options))
}

func (store stackUnreadable) failingAt(tuples storage.TupleIterator, err error) (storage.TupleIterator, error) {
	if err != nil {
		return nil, err
	}
	return unreadableTuples{TupleIterator: tuples, stack: store.stack}, nil
}

// unreadableTuples fails where the stack's tuple would have come.
type unreadableTuples struct {
	storage.TupleIterator
	stack string
}

func (tuples unreadableTuples) Next(ctx context.Context) (*openfgav1.Tuple, error) {
	return tuples.about(tuples.TupleIterator.Next(ctx))
}

func (tuples unreadableTuples) Head(ctx context.Context) (*openfgav1.Tuple, error) {
	return tuples.about(tuples.TupleIterator.Head(ctx))
}

func (tuples unreadableTuples) about(tuple *openfgav1.Tuple, err error) (*openfgav1.Tuple, error) {
	if err == nil && tuple.GetKey().GetObject() == tuples.stack {
		return nil, errUnreadable
	}
	return tuple, err
}

// Leaving the stack out would say that the caller can't see it. reader views
// both stacks, and only stack-2 can't be checked.
// @openspec backend/auth/visibility#a-stack-that-cant-be-checked
func TestLists_AStackThatCannotBeCheckedFailsTheWholeList(t *testing.T) {
	lists := map[string]read{
		"stacks": func(ctx context.Context, s *app.Service) error {
			_, err := s.ListStacks(ctx, app.ListStacksCommand{TenantID: apptest.Tenant, Page: firstPage})
			return err
		},
		"stack summaries": func(ctx context.Context, s *app.Service) error {
			_, err := s.ListStackSummaries(ctx, app.ListStacksCommand{TenantID: apptest.Tenant, Page: firstPage})
			return err
		},
		"attention": func(ctx context.Context, s *app.Service) error {
			_, err := s.ListAttention(ctx, app.ListAttentionCommand{TenantID: apptest.Tenant})
			return err
		},
	}
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			auth, err := authorization.NewWithDatastore(t.Context(), stackUnreadable{memory.New(), "stack:stack-2"}, "openplan")
			require.NoError(t, err)
			t.Cleanup(auth.Close)
			w.Auth, w.Service.Authorization = auth, auth
			givenThreeStacks(w)
			w.GrantStack(reader, authorization.RelationViewer)
			w.GrantOn(reader, "stack-2", authorization.RelationViewer)

			err = list(apptest.As(reader), w.Service)

			// A failure, not a decision: OpenFGA answers a datastore error
			// to ListObjects as its own internal error, so the cause isn't
			// in the message, but neither is a refusal.
			require.Error(t, err)
			assert.NotErrorIs(t, err, app.ErrUnauthenticated)
			assert.NotErrorIs(t, err, app.ErrForbidden)
			assert.NotErrorIs(t, err, app.ErrNotFound)
		})
	}
}

// anotherTenantsTargets are reads of another tenant's rows filed under ids a
// platform administrator of this one can reach: OpenFGA can't tell the
// tenants apart, so the repository read must.
var anotherTenantsTargets = []struct {
	name  string
	given func(*apptest.World)
	read  read
}{
	{
		name:  "run",
		given: givenAnotherTenantsRunOfST1,
		read:  getRun("run-x"),
	},
	{
		name:  "run by number",
		given: givenAnotherTenantsRunOfST1,
		read:  getRunByNumber(3),
	},
	{
		name:  "stack template's runs",
		given: givenAnotherTenantsStackTemplateOnStack1,
		read:  listRuns("st-x"),
	},
	{
		name:  "stack template's credentials",
		given: givenAnotherTenantsStackTemplateOnStack1,
		read:  listCredentials(domain.CredentialScopeStackTemplate, "", "st-x"),
	},
	{
		name: "log of a run",
		given: func(w *apptest.World) {
			elsewhere := plan1Log(apptest.RunID)
			elsewhere.TenantID = otherTenant
			elsewhere.Name = "apply-1"
			w.Store.Logs = append(w.Store.Logs, elsewhere)
		},
		read: readLog(apptest.RunID, "apply-1"),
	},
	{
		name: "revision's variables",
		given: func(w *apptest.World) {
			w.Store.Revisions["rev-x"] = domain.TemplateRevision{ID: "rev-x", TenantID: otherTenant, TemplateID: apptest.TemplateID}
		},
		read: getVariables("rev-x"),
	},
}

// givenAnotherTenantsRunOfST1 is run #3, run-x, of another tenant, filed
// under st-1.
func givenAnotherTenantsRunOfST1(w *apptest.World) {
	w.Store.Runs["run-x"] = domain.TemplateRun{ID: "run-x", TenantID: otherTenant, StackTemplateID: apptest.StackTemplateID, RunNumber: 3}
}

// givenAnotherTenantsStackTemplateOnStack1 is another tenant's st-x, filed
// under stack-1.
func givenAnotherTenantsStackTemplateOnStack1(w *apptest.World) {
	w.Store.StackTemplates["st-x"] = domain.StackTemplate{ID: "st-x", TenantID: otherTenant, StackID: apptest.StackID, Lifecycle: domain.StackTemplateActive}
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestRead_AnotherTenantsRowIsNotFoundEvenToAPlatformAdmin(t *testing.T) {
	for _, tc := range anotherTenantsTargets {
		t.Run(tc.name, func(t *testing.T) {
			w := apptest.NewWorld(t)
			givenEveryReadTarget(w)
			tc.given(w)
			w.GrantPlatform(admin, authorization.RelationAdmin)

			err := tc.read(apptest.As(admin), w.Service)

			require.ErrorIs(t, err, app.ErrNotFound)
		})
	}
}

func TestGetStack_ListsOnlyTheTenantsTemplatesOnIt(t *testing.T) {
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	givenAnotherTenantsStackTemplateOnStack1(w)
	w.GrantStack(reader, authorization.RelationViewer)

	view, err := w.Service.GetStack(apptest.As(reader), app.GetStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})

	require.NoError(t, err)
	require.Len(t, view.Templates, 1)
	assert.Equal(t, apptest.StackTemplateID, view.Templates[0].ID)
}

// st-1 wants rev-2, which the fixture names "network": that is the name the
// stack shows for it.
func TestGetStack_TemplateIsLabelledFromItsDesiredRevision(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(reader, authorization.RelationViewer)

	view, err := w.Service.GetStack(apptest.As(reader), app.GetStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})

	require.NoError(t, err)
	require.Len(t, view.Templates, 1)
	assert.Equal(t, "network", view.Templates[0].DisplayName)
}

// st-y, on stack-1, names rev-x, which only another tenant has, so it is left
// unlabelled rather than named after that tenant's revision.
func TestGetStack_TemplateIsNotLabelledFromAnotherTenantsRevision(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.Store.Revisions["rev-x"] = domain.TemplateRevision{ID: "rev-x", TenantID: otherTenant, TemplateID: apptest.TemplateID, Name: "rival", SourceRef: "main"}
	w.Store.StackTemplates["st-y"] = domain.StackTemplate{ID: "st-y", TenantID: apptest.Tenant, StackID: apptest.StackID, DesiredTemplateRevisionID: "rev-x", Lifecycle: domain.StackTemplateActive}
	w.GrantStack(reader, authorization.RelationViewer)

	view, err := w.Service.GetStack(apptest.As(reader), app.GetStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})

	require.NoError(t, err)
	require.Len(t, view.Templates, 1)
	assert.Empty(t, view.Templates[0].DisplayName)
}

// Run #7 waits for approval, and rev-2, the revision st-1 wants, is gone.
func TestGetStack_TemplateKeepsItsRunWhenItsRevisionIsNotFound(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	delete(w.Store.Revisions, apptest.RevisionID)
	w.GrantStack(reader, authorization.RelationViewer)

	view, err := w.Service.GetStack(apptest.As(reader), app.GetStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})

	require.NoError(t, err)
	require.Len(t, view.Templates, 1)
	require.NotNil(t, view.Templates[0].ActiveRun)
	assert.Equal(t, apptest.RunID, view.Templates[0].ActiveRun.ID)
}

// Olly started run #7.
func TestGetStack_ActiveRunNamesWhoStartedIt(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.SignedIn("olly", "Olly Operator")
	w.GrantStack(reader, authorization.RelationViewer)

	view, err := w.Service.GetStack(apptest.As(reader), app.GetStackCommand{TenantID: apptest.Tenant, StackID: apptest.StackID})

	require.NoError(t, err)
	require.Len(t, view.Templates, 1)
	require.NotNil(t, view.Templates[0].ActiveRun)
	assert.Equal(t, "Olly Operator", view.Templates[0].ActiveRun.TriggerActorDisplayName)
}

func TestListCredentials_StackTemplateScopeLeavesOutAnotherTenantsCredential(t *testing.T) {
	// cred-x is another tenant's, filed under st-1.
	w := apptest.NewWorld(t)
	givenEveryReadTarget(w)
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{ID: "cred-x", TenantID: otherTenant, StackTemplateID: apptest.StackTemplateID, Name: "X", Ciphertext: "x", Sensitive: true})
	w.GrantStack(owner, authorization.RelationOwner)

	listed, err := w.Service.ListCredentials(apptest.As(owner), app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID})

	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, domain.CredentialID("cred-template"), listed[0].ID)
}

// givenAttention is two stacks with something needing a person on each: on
// stack-1, run #7's plan waits (since 11:00) and st-1b's apply failed at
// 09:00; on stack-2, run-2's plan waits (since 10:30) and st-2b's apply failed
// at 09:00. stack-1's st-1c failed a plan at 08:00, but a later run
// completed, which clears it. Another tenant's run-x waits under st-1b's id.
func givenAttention(w *apptest.World) {
	w.GivenPlanWaitingApproval()
	w.GivenStackIn(apptest.Tenant, "stack-2", "Billing", apptest.Now.Add(-24*time.Hour))
	at := func(hour, minute int) time.Time { return time.Date(2026, 11, 29, hour, minute, 0, 0, time.UTC) }
	install := func(id domain.StackTemplateID, stackID domain.StackID) {
		w.Store.StackTemplates[id] = domain.StackTemplate{ID: id, TenantID: apptest.Tenant, StackID: stackID, TemplateID: apptest.TemplateID, DesiredTemplateRevisionID: apptest.RevisionID, Lifecycle: domain.StackTemplateActive}
	}
	// A finished run ends when it starts here, as the store holds every run in
	// a final status to a completion time.
	run := func(id domain.TemplateRunID, stackTemplateID domain.StackTemplateID, operation domain.OperationType, status domain.TemplateRunStatus, createdAt time.Time) {
		var completedAt time.Time
		if status.Terminal() {
			completedAt = createdAt
		}
		w.Store.Runs[id] = domain.TemplateRun{ID: id, TenantID: apptest.Tenant, StackTemplateID: stackTemplateID, Operation: operation, Status: status, CreatedAt: createdAt, CompletedAt: completedAt}
	}
	install("st-1b", apptest.StackID)
	install("st-1c", apptest.StackID)
	install("st-2", "stack-2")
	install("st-2b", "stack-2")
	run("run-1b", "st-1b", domain.OperationApply, domain.TemplateRunFailed, at(9, 0))
	run("run-1c-old", "st-1c", domain.OperationPlan, domain.TemplateRunFailed, at(8, 0))
	run("run-1c-new", "st-1c", domain.OperationPlan, domain.TemplateRunCompleted, at(8, 30))
	run("run-2", "st-2", domain.OperationApply, domain.TemplateRunWaitingApproval, at(10, 30))
	run("run-2b", "st-2b", domain.OperationApply, domain.TemplateRunFailed, at(9, 0))
	w.Store.Runs["run-x"] = domain.TemplateRun{ID: "run-x", TenantID: otherTenant, StackTemplateID: "st-1b", Status: domain.TemplateRunWaitingApproval, CreatedAt: at(11, 30)}
}

// attentionRuns is each item as "kind run".
func attentionRuns(items []app.AttentionItem) []string {
	runs := []string{}
	for _, item := range items {
		runs = append(runs, string(item.Kind)+" "+string(item.Run.ID))
	}
	return runs
}

// Waiting plans first, then failures, each newest first.
// @openspec backend/auth/visibility#stacks-and-what-needs-attention
// @openspec ui/needs-attention#whose-stacks
// @openspec ui/needs-attention#something-failed
// @openspec ui/needs-attention#a-template-that-ran-again
func TestListAttention_ListsOnlyWhatIsOnStacksTheCallerCanView(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAttention(w)
	w.GrantStack(reader, authorization.RelationViewer)

	items, err := w.Service.ListAttention(apptest.As(reader), app.ListAttentionCommand{TenantID: apptest.Tenant})

	require.NoError(t, err)
	assert.Equal(t, []string{"waiting_approval run-7", "run_failed run-1b"}, attentionRuns(items))
}

// run-1b started at 09:00 and failed at 09:45: the failure is when it ended.
// @openspec ui/needs-attention#several-stacks-with-a-failed-apply
// @openspec ui/needs-attention#when-it-failed
func TestListAttention_AFailedRunIsDatedByWhenItEnded(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAttention(w)
	failed := w.Store.Runs["run-1b"]
	failed.CompletedAt = time.Date(2026, 11, 29, 9, 45, 0, 0, time.UTC)
	w.Store.Runs["run-1b"] = failed
	w.GrantStack(reader, authorization.RelationViewer)

	items, err := w.Service.ListAttention(apptest.As(reader), app.ListAttentionCommand{TenantID: apptest.Tenant})

	require.NoError(t, err)
	require.Equal(t, []string{"waiting_approval run-7", "run_failed run-1b"}, attentionRuns(items))
	assert.Equal(t, time.Date(2026, 11, 29, 9, 45, 0, 0, time.UTC), items[1].At)
}

// The failures tie at 09:00, so they go by stack template id.
// @openspec ui/needs-attention#whose-stacks
// @openspec ui/needs-attention#several-things-on-one-stack
// @openspec ui/needs-attention#several-stacks-in-one-group
func TestListAttention_PlatformViewerSeesEveryStacksItems(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAttention(w)
	w.GrantPlatform(reader, authorization.RelationViewer)

	items, err := w.Service.ListAttention(apptest.As(reader), app.ListAttentionCommand{TenantID: apptest.Tenant})

	require.NoError(t, err)
	assert.Equal(t, []string{"waiting_approval run-7", "waiting_approval run-2", "run_failed run-1b", "run_failed run-2b"}, attentionRuns(items))
}

// movingStacks is the store's stacks, with move run once, right after the first
// time any of them are read: what someone else does while a list is being read.
type movingStacks struct {
	app.StackRepository
	move *sync.Once
	how  func()
}

func (stacks movingStacks) ListStacks(ctx context.Context, tenantID domain.TenantID, visible []domain.StackID) ([]domain.Stack, error) {
	defer stacks.move.Do(stacks.how)
	return stacks.StackRepository.ListStacks(ctx, tenantID, visible)
}

func (stacks movingStacks) ListStacksPage(ctx context.Context, tenantID domain.TenantID, visible []domain.StackID, after *app.StackPageCursor, limit int, words []string) ([]app.ListedStack, error) {
	defer stacks.move.Do(stacks.how)
	return stacks.StackRepository.ListStacksPage(ctx, tenantID, visible, after, limit, words)
}

// whileListing has how happen once the service has first read any stacks.
func whileListing(w *apptest.World, how func()) {
	w.Service.Stacks = movingStacks{StackRepository: w.Service.Stacks, move: &sync.Once{}, how: how}
}

// givenManyStacks is n stacks, many-1 the newest, a minute apart.
func givenManyStacks(w *apptest.World, n int) {
	for i := 1; i <= n; i++ {
		id := domain.StackID(fmt.Sprintf("many-%d", i))
		w.GivenStackIn(apptest.Tenant, id, string(id), apptest.Now.Add(-time.Duration(i)*time.Minute))
	}
}

// givenRunOn installs a template on the stack and gives it one run in status.
func givenRunOn(w *apptest.World, stackID domain.StackID, status domain.TemplateRunStatus) domain.TemplateRunID {
	install, id := domain.StackTemplateID("st-"+stackID), domain.TemplateRunID("run-"+stackID)
	w.Store.StackTemplates[install] = domain.StackTemplate{ID: install, TenantID: apptest.Tenant, StackID: stackID, TemplateID: apptest.TemplateID, DesiredTemplateRevisionID: apptest.RevisionID, Lifecycle: domain.StackTemplateActive}
	run := domain.TemplateRun{ID: id, TenantID: apptest.Tenant, StackTemplateID: install, Operation: domain.OperationApply, Status: status, CreatedAt: apptest.Now}
	if status.Terminal() {
		run.CompletedAt = apptest.Now
	}
	w.Store.Runs[id] = run
	return id
}

// A run starts on the last stack right after the stacks were read, which puts
// it ahead of them all. A list read a page at a time would be past it.
func TestListAttention_AStackThatMovesUpMeanwhileIsStillListed(t *testing.T) {
	w := apptest.NewWorld(t)
	givenManyStacks(w, 60)
	failed := givenRunOn(w, "many-60", domain.TemplateRunFailed)
	run := w.Store.Runs[failed]
	run.CreatedAt, run.CompletedAt = apptest.Now.Add(-24*time.Hour), apptest.Now.Add(-24*time.Hour)
	w.Store.Runs[failed] = run
	w.GrantPlatform(reader, authorization.RelationViewer)
	whileListing(w, func() {
		w.Store.StackTemplates["st-second"] = domain.StackTemplate{ID: "st-second", TenantID: apptest.Tenant, StackID: "many-60", TemplateID: apptest.TemplateID, Lifecycle: domain.StackTemplateActive}
		w.Store.Runs["run-second"] = domain.TemplateRun{ID: "run-second", TenantID: apptest.Tenant, StackTemplateID: "st-second", Status: domain.TemplateRunRunning, CreatedAt: apptest.Now}
	})

	items, err := w.Service.ListAttention(apptest.As(reader), app.ListAttentionCommand{TenantID: apptest.Tenant})

	require.NoError(t, err)
	assert.Equal(t, []string{"run_failed run-many-60"}, attentionRuns(items))
}

// @openspec ui/run#who-started-it
// @openspec ui/run#who-approved-it
func TestGetTemplateRun_NamesWhoStartedItAndWhoApprovedIt(t *testing.T) {
	// The fixture's run was started by olly.
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack(owner, authorization.RelationOwner)
	w.SignedIn("olly", "Olly Marsh")
	w.SignedIn(owner, "Olive Park")
	w.Store.Executions[apptest.RunID] = []domain.TemplateRunWorkflowExecution{{Phase: domain.RunPhasePlan, Actor: "olly"}, {Phase: domain.RunPhaseApply, Actor: owner}}

	run, err := w.Service.GetTemplateRun(apptest.As(owner), app.GetTemplateRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, "Olly Marsh", run.TriggerActorDisplayName)
	require.Len(t, run.Executions, 2)
	assert.Equal(t, "Olive Park", run.Executions[1].ActorDisplayName)
}

// @openspec ui/runs#one-run-in-the-list
func TestListTemplateRuns_NamesWhoStartedEach(t *testing.T) {
	// The fixture's run was started by olly.
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GrantStack(reader, authorization.RelationViewer)
	w.SignedIn("olly", "Olly Marsh")

	page, err := w.Service.ListTemplateRuns(apptest.As(reader), app.ListTemplateRunsCommand{TenantID: apptest.Tenant, StackTemplateID: apptest.StackTemplateID, Page: firstPage})

	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "Olly Marsh", page.Items[0].TriggerActorDisplayName)
}
