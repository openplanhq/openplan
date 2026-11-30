package app_test

import (
	"testing"
	"time"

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

func stackIDs(stacks []domain.Stack) []domain.StackID {
	ids := []domain.StackID{}
	for _, stack := range stacks {
		ids = append(ids, stack.ID)
	}
	return ids
}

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
	w.Store.Runs["run-other"] = domain.TemplateRun{ID: "run-other", TenantID: apptest.Tenant, StackTemplateID: "st-2", Status: domain.TemplateRunCompleted, RunNumber: 3}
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
func TestGetTemplateRunLog_LogOfARunTheCallerCannotViewIsNotFoundThroughOneTheyCan(t *testing.T) {
	w := apptest.NewWorld(t)
	givenAnotherStacksRun(w)
	w.GrantStack(reader, authorization.RelationViewer)

	_, err := w.Service.GetTemplateRunLog(apptest.As(reader), app.GetTemplateRunLogCommand{TenantID: apptest.Tenant, RunID: apptest.RunID, Name: "apply-1"})

	require.ErrorIs(t, err, app.ErrNotFound)
}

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
