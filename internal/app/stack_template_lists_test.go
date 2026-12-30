package app_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// A stack's Cloud credentials page shows every install's own connection and
// Environment at once, so it reads each in one list for the stack rather than
// once an install (#854). Each list is read by whoever may read one install's.

// startTemplateConnection starts install's own connection in account, as
// olive, who owns the fixture stack.
func startTemplateConnection(t *testing.T, w *apptest.World, install domain.StackTemplateID, account string) app.AWSConnectionScope {
	t.Helper()
	scope := app.AWSConnectionScope{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: install}
	_, err := w.Service.StartAWSConnection(apptest.As(owner), app.StartAWSConnectionCommand{AWSConnectionScope: scope,
		AccountID: account, PlanPolicyARNs: []string{readOnlyPolicy}, ApplyPolicyARNs: []string{adminPolicy}})
	require.NoError(t, err)
	return scope
}

// installsAndAccounts is each listed connection's install and account, in the
// list's order.
func installsAndAccounts(views []app.AWSConnectionView) [][2]string {
	pairs := make([][2]string, 0, len(views))
	for _, view := range views {
		pairs = append(pairs, [2]string{string(view.Connection.StackTemplateID), view.Connection.AccountID})
	}
	return pairs
}

// templateListsWorld is the fixture stack, owned by olive, with st-1 and a
// second install, st-1b, of the same template.
func templateListsWorld(t *testing.T) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	givenSecondInstall(w, "st-1b", apptest.StackID)
	w.GrantStack(owner, authorization.RelationOwner)
	return w
}

func TestListStackTemplateAWSConnections_AViewerReadsEachInstallsConnection(t *testing.T) {
	w := templateListsWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)
	startTemplateConnection(t, w, apptest.StackTemplateID, "111111111111")
	confirmed := startTemplateConnection(t, w, "st-1b", "222222222222")
	_, err := w.Service.ConfirmAWSConnection(apptest.As(owner), confirmed)
	require.NoError(t, err)

	views, err := w.Service.ListStackTemplateAWSConnections(apptest.As(stackViewer), apptest.Tenant, apptest.StackID)

	require.NoError(t, err)
	// st-1's is waiting and st-1b's connected; both are listed, st-1 first.
	assert.Equal(t, [][2]string{{"st-1", "111111111111"}, {"st-1b", "222222222222"}}, installsAndAccounts(views))
}

func TestListStackTemplateAWSConnections_NamesWhoStartedAndConfirmedEach(t *testing.T) {
	w := templateListsWorld(t)
	w.SignedIn(owner, "Olive Park")
	w.SignedIn("cora", "Cora Lin")
	w.GrantStack("cora", authorization.RelationOwner)
	scope := startTemplateConnection(t, w, apptest.StackTemplateID, "111111111111")
	_, err := w.Service.ConfirmAWSConnection(apptest.As("cora"), scope)
	require.NoError(t, err)

	views, err := w.Service.ListStackTemplateAWSConnections(apptest.As(owner), apptest.Tenant, apptest.StackID)

	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, "Olive Park", views[0].StartedByName)
	assert.Equal(t, "Cora Lin", views[0].ConnectedByName)
}

// A template connection's record names only its install; the view carries
// the stack, whose id the link's subjects carry.
func TestListStackTemplateAWSConnections_EachCarriesTheStack(t *testing.T) {
	w := templateListsWorld(t)
	startTemplateConnection(t, w, apptest.StackTemplateID, "111111111111")

	views, err := w.Service.ListStackTemplateAWSConnections(apptest.As(owner), apptest.Tenant, apptest.StackID)

	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, apptest.StackID, views[0].StackID)
}

func TestListStackTemplateAWSConnections_NoneIsAnEmptyList(t *testing.T) {
	w := templateListsWorld(t)

	views, err := w.Service.ListStackTemplateAWSConnections(apptest.As(owner), apptest.Tenant, apptest.StackID)

	require.NoError(t, err)
	assert.Equal(t, []app.AWSConnectionView{}, views)
}

// Someone who can't see the stack learns nothing about its installs'
// connections, not even that the stack exists.
func TestListStackTemplateAWSConnections_IsNotFoundForSomeoneWhoCantSeeTheStack(t *testing.T) {
	w := templateListsWorld(t)
	startTemplateConnection(t, w, apptest.StackTemplateID, "111111111111")

	_, err := w.Service.ListStackTemplateAWSConnections(apptest.As("otto"), apptest.Tenant, apptest.StackID)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

// @openspec backend/environment/handling#a-variable
func TestListStackTemplateCredentials_AManagerReadsEachInstallsWithTheValuesThatAreNotSensitive(t *testing.T) {
	w := templateListsWorld(t)
	w.GivenStackTemplateCredential("cred-region", "TF_VAR_region", "eu-west-1", false)
	w.GivenStackTemplateCredential("cred-token", "TF_VAR_token", "s3cr3t", true)

	listed, err := w.Service.ListStackTemplateCredentials(apptest.As(owner), apptest.Tenant, apptest.StackID)

	require.NoError(t, err)
	// Both belong to st-1 and were added at the fixed clock's now, so they
	// are listed by id; the token is sensitive, so it has no value.
	assert.Equal(t, []app.CredentialMetadata{
		{ID: "cred-region", Name: "TF_VAR_region", Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID,
			Value: "eu-west-1", CreatedAt: apptest.Now},
		{ID: "cred-token", Name: "TF_VAR_token", Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID,
			Sensitive: true, CreatedAt: apptest.Now},
	}, listed)
}

// An install's Environment is read only by who manages the stack's
// credentials, as one install's list is: a viewer is told no.
func TestListStackTemplateCredentials_AViewerIsForbidden(t *testing.T) {
	w := templateListsWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)
	w.GivenStackTemplateCredential("cred-region", "TF_VAR_region", "eu-west-1", false)

	_, err := w.Service.ListStackTemplateCredentials(apptest.As(stackViewer), apptest.Tenant, apptest.StackID)

	assert.ErrorIs(t, err, app.ErrForbidden)
}

func TestListStackTemplateCredentials_IsNotFoundForSomeoneWhoCantSeeTheStack(t *testing.T) {
	w := templateListsWorld(t)

	_, err := w.Service.ListStackTemplateCredentials(apptest.As("otto"), apptest.Tenant, apptest.StackID)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestListStackTemplateCredentials_NoneIsAnEmptyList(t *testing.T) {
	w := templateListsWorld(t)

	listed, err := w.Service.ListStackTemplateCredentials(apptest.As(owner), apptest.Tenant, apptest.StackID)

	require.NoError(t, err)
	assert.Equal(t, []app.CredentialMetadata{}, listed)
}

func TestListStackTemplateCredentials_WithoutTheCredentialStoreIsUnavailable(t *testing.T) {
	w := templateListsWorld(t)
	w.Service.Credentials = nil

	_, err := w.Service.ListStackTemplateCredentials(apptest.As(owner), apptest.Tenant, apptest.StackID)

	assert.ErrorIs(t, err, app.ErrCredentialEncryptionUnavailable)
}
