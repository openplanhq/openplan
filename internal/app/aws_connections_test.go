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

// Connect AWS from openplan's side: a connection is started (waiting), then
// confirmed by someone who created its roles in AWS, or disconnected. Who
// may do each is who may manage the stack's credentials; anyone who can see
// the stack can read it.

const (
	readOnlyPolicy = "arn:aws:iam::aws:policy/ReadOnlyAccess"
	adminPolicy    = "arn:aws:iam::aws:policy/AdministratorAccess"
	stackViewer    = "vic"
)

func connectWorld(t *testing.T) *apptest.World {
	t.Helper()
	w := credentialWorld(t)
	w.SignedIn(owner, "Olive Park")
	return w
}

var stackScope = app.AWSConnectionScope{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID}

func startStack(account string) app.StartAWSConnectionCommand {
	return app.StartAWSConnectionCommand{AWSConnectionScope: stackScope, AccountID: account, PlanPolicyARNs: []string{readOnlyPolicy}, ApplyPolicyARNs: []string{adminPolicy}}
}

func TestStartAWSConnection_AnOwnerStartsAWaitingConnection(t *testing.T) {
	w := connectWorld(t)

	view, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))

	require.NoError(t, err)
	// The fixture stack is "Payments", id stack-1; `printf %s stack-1 |
	// sha256sum` starts 66de313f.
	assert.Equal(t, domain.AWSConnection{
		ID: "new-conn-1", TenantID: apptest.Tenant, StackID: apptest.StackID, AccountID: "123456789012",
		CloudFormationStack: "openplan-payments-66de313f",
		PlanRoleName:        "openplan-payments-66de313f-plan", ApplyRoleName: "openplan-payments-66de313f-apply",
		PlanPolicyARNs: []string{readOnlyPolicy}, ApplyPolicyARNs: []string{adminPolicy}, CreateIdentityProvider: true,
		Status: domain.AWSConnectionWaiting, StartedBy: owner, StartedAt: apptest.Now,
	}, view.Connection)
	assert.Equal(t, "Olive Park", view.StartedByName)
	assert.Equal(t, apptest.StackID, view.StackID)
}

func TestStartAWSConnection_ADashedAccountIDIsAccepted(t *testing.T) {
	w := connectWorld(t)

	view, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("1234-5678-9012"))

	require.NoError(t, err)
	assert.Equal(t, "123456789012", view.Connection.AccountID)
}

// @openspec ui/cloud-credentials#an-account-id-that-is-missing-or-wrong
func TestStartAWSConnection_AnElevenDigitAccountIsAFieldError(t *testing.T) {
	w := connectWorld(t)

	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("12345678901"))

	require.ErrorIs(t, err, app.ErrInvalidCommand)
	require.Len(t, app.FieldErrors(err), 1)
	assert.Equal(t, []string{"account_id"}, app.FieldErrors(err)[0].Path)
	assert.Empty(t, w.Store.AWSConnections)
}

// @openspec ui/cloud-credentials#a-line-that-isnt-a-policy
func TestStartAWSConnection_ARoleARNWhereAPolicyBelongsIsAFieldErrorAtItsPlace(t *testing.T) {
	w := connectWorld(t)
	command := startStack("123456789012")
	command.ApplyPolicyARNs = []string{adminPolicy, "arn:aws:iam::123456789012:role/deploy"}

	_, err := w.Service.StartAWSConnection(apptest.As(owner), command)

	require.ErrorIs(t, err, app.ErrInvalidCommand)
	require.Len(t, app.FieldErrors(err), 1)
	assert.Equal(t, []string{"apply_policy_arns", "1"}, app.FieldErrors(err)[0].Path)
}

func TestStartAWSConnection_ARoleWithoutAPolicyIsAFieldError(t *testing.T) {
	w := connectWorld(t)
	command := startStack("123456789012")
	command.PlanPolicyARNs = nil

	_, err := w.Service.StartAWSConnection(apptest.As(owner), command)

	require.ErrorIs(t, err, app.ErrInvalidCommand)
	require.Len(t, app.FieldErrors(err), 1)
	assert.Equal(t, []string{"plan_policy_arns"}, app.FieldErrors(err)[0].Path)
}

func TestStartAWSConnection_AViewerIsForbiddenAndTheRefusalAudited(t *testing.T) {
	w := connectWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)

	_, err := w.Service.StartAWSConnection(apptest.As(stackViewer), startStack("123456789012"))

	require.ErrorIs(t, err, app.ErrForbidden)
	assert.Empty(t, w.Store.AWSConnections)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, domain.AuditOperationStartAWSConnection, w.Store.Audit[0].Operation)
}

func TestStartAWSConnection_AnAccountThatHasTheProviderReusesIt(t *testing.T) {
	w := connectWorld(t)
	w.Store.IdentityProviders = []string{"tenant-1/123456789012"}

	view, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))

	require.NoError(t, err)
	assert.False(t, view.Connection.CreateIdentityProvider)
}

// @openspec ui/cloud-credentials#saying-that-openplan-isnt-registered
func TestStartAWSConnection_ThePersonsChoiceBeatsTheProviderDefault(t *testing.T) {
	w := connectWorld(t)
	w.Store.IdentityProviders = []string{"tenant-1/123456789012"}
	command := startStack("123456789012")
	create := true
	command.CreateIdentityProvider = &create

	view, err := w.Service.StartAWSConnection(apptest.As(owner), command)

	require.NoError(t, err)
	assert.True(t, view.Connection.CreateIdentityProvider)
}

// @openspec ui/cloud-credentials#connecting-one-template
func TestStartAWSConnection_ATemplateConnectionIsTheTemplatesAlone(t *testing.T) {
	// GivenIdleStackTemplate stores the stack too, so this world starts there.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(owner, authorization.RelationOwner)
	command := startStack("123456789012")
	command.AWSConnectionScope = app.AWSConnectionScope{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID}

	view, err := w.Service.StartAWSConnection(apptest.As(owner), command)

	require.NoError(t, err)
	assert.Equal(t, apptest.StackTemplateID, view.Connection.StackTemplateID)
	assert.Empty(t, view.Connection.StackID, "a connection has exactly one owner")
	assert.Equal(t, apptest.StackID, view.StackID, "the template's stack, whose id its link's subjects carry")
	// `printf %s st-1 | sha256sum` starts 6d1bfe75; the slug is still the
	// stack's name.
	assert.Equal(t, "openplan-payments-6d1bfe75", view.Connection.CloudFormationStack)
}

// @openspec ui/cloud-credentials#someone-connected-it-before-you
func TestStartAWSConnection_BesideAConnectedOneIsAConflict(t *testing.T) {
	w := connectWorld(t)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)
	_, err = w.Service.ConfirmAWSConnection(apptest.As(owner), stackScope)
	require.NoError(t, err)

	_, err = w.Service.StartAWSConnection(apptest.As(owner), startStack("222222222222"))

	assert.ErrorIs(t, err, app.ErrAWSConnectionExists)
}

func TestConfirmAWSConnection_RecordsWhoAndWhen(t *testing.T) {
	w := connectWorld(t)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)

	view, err := w.Service.ConfirmAWSConnection(apptest.As(owner), stackScope)

	require.NoError(t, err)
	assert.Equal(t, domain.AWSConnectionConnected, view.Connection.Status)
	assert.Equal(t, domain.UserID(owner), view.Connection.ConnectedBy)
	assert.Equal(t, apptest.Now, view.Connection.ConnectedAt)
	assert.Equal(t, "Olive Park", view.ConnectedByName)
}

// The names are fixed when the connection starts: a rename mustn't move
// them away from the stack being created in AWS.
func TestGetAWSConnection_RenamingTheStackKeepsTheNames(t *testing.T) {
	w := connectWorld(t)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)
	stack := w.Store.Stacks[apptest.StackID]
	stack.Name = "Billing"
	w.Store.Stacks[apptest.StackID] = stack

	view, err := w.Service.GetAWSConnection(apptest.As(owner), stackScope)

	require.NoError(t, err)
	assert.Equal(t, "openplan-payments-66de313f", view.Connection.CloudFormationStack)
}

// @openspec ui/cloud-credentials#someone-who-may-only-look
func TestGetAWSConnection_AViewerReadsIt(t *testing.T) {
	w := connectWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)

	view, err := w.Service.GetAWSConnection(apptest.As(stackViewer), stackScope)

	require.NoError(t, err)
	assert.Equal(t, "123456789012", view.Connection.AccountID)
}

func TestGetAWSConnection_NoneIsNotFound(t *testing.T) {
	w := connectWorld(t)

	_, err := w.Service.GetAWSConnection(apptest.As(owner), stackScope)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestDisconnectAWS_RemovesTheConnection(t *testing.T) {
	w := connectWorld(t)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)

	require.NoError(t, w.Service.DisconnectAWS(apptest.As(owner), stackScope))

	assert.Empty(t, w.Store.AWSConnections)
}

func TestDisconnectAWS_AViewerIsForbidden(t *testing.T) {
	w := connectWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)

	err = w.Service.DisconnectAWS(apptest.As(stackViewer), stackScope)

	assert.ErrorIs(t, err, app.ErrForbidden)
	assert.Len(t, w.Store.AWSConnections, 1)
}

// templateConnectWorld is the fixture stack with st-1 installed, owned by
// olive, who has started a connection for st-1 alone.
func templateConnectWorld(t *testing.T) (*apptest.World, app.AWSConnectionScope) {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(owner, authorization.RelationOwner)
	scope := app.AWSConnectionScope{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID}
	_, err := w.Service.StartAWSConnection(apptest.As(owner), app.StartAWSConnectionCommand{AWSConnectionScope: scope,
		AccountID: "123456789012", PlanPolicyARNs: []string{readOnlyPolicy}, ApplyPolicyARNs: []string{adminPolicy}})
	require.NoError(t, err)
	return w, scope
}

func TestGetAWSConnection_AViewerReadsATemplatesConnection(t *testing.T) {
	w, scope := templateConnectWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)

	view, err := w.Service.GetAWSConnection(apptest.As(stackViewer), scope)

	require.NoError(t, err)
	assert.Equal(t, apptest.StackTemplateID, view.Connection.StackTemplateID)
	assert.Equal(t, apptest.StackID, view.StackID)
}

// Someone who can't see the template's stack learns nothing about its
// connection, not even that it exists.
func TestGetAWSConnection_ATemplatesConnectionIsNotFoundForSomeoneWhoCantSeeItsStack(t *testing.T) {
	w, scope := templateConnectWorld(t)

	_, err := w.Service.GetAWSConnection(apptest.As("otto"), scope)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestStartAWSConnection_AMissingAccountIsRequired(t *testing.T) {
	w := connectWorld(t)

	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack(""))

	require.Len(t, app.FieldErrors(err), 1)
	assert.Equal(t, app.IssueRequired, app.FieldErrors(err)[0].Issue)
}

func TestCancelAWSConnection_DropsAWaitingOne(t *testing.T) {
	w := connectWorld(t)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)

	require.NoError(t, w.Service.CancelAWSConnection(apptest.As(owner), stackScope))

	assert.Empty(t, w.Store.AWSConnections)
}

// @openspec ui/cloud-credentials#someone-confirmed-it-before-you-cancelled
func TestCancelAWSConnection_LeavesAConnectedOneAlone(t *testing.T) {
	w := connectWorld(t)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)
	_, err = w.Service.ConfirmAWSConnection(apptest.As(owner), stackScope)
	require.NoError(t, err)

	err = w.Service.CancelAWSConnection(apptest.As(owner), stackScope)

	assert.ErrorIs(t, err, app.ErrAWSConnectionExists)
	assert.Len(t, w.Store.AWSConnections, 1)
}

func TestCancelAWSConnection_AViewerIsForbidden(t *testing.T) {
	w := connectWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)
	_, err := w.Service.StartAWSConnection(apptest.As(owner), startStack("123456789012"))
	require.NoError(t, err)

	err = w.Service.CancelAWSConnection(apptest.As(stackViewer), stackScope)

	assert.ErrorIs(t, err, app.ErrForbidden)
	assert.Len(t, w.Store.AWSConnections, 1)
}

// The form asks before it starts, so what it shows is what a start sends.

func TestAWSIdentityProviderRegistered_AnAccountWithAConfirmedConnectionIsRegistered(t *testing.T) {
	w := connectWorld(t)
	w.Store.IdentityProviders = []string{"tenant-1/123456789012"}

	account, registered, err := w.Service.AWSIdentityProviderRegistered(apptest.As(owner), stackScope, "1234-5678-9012")

	require.NoError(t, err)
	assert.Equal(t, "123456789012", account)
	assert.True(t, registered)
}

func TestAWSIdentityProviderRegistered_AnAccountOpenplanDoesntKnowIsNot(t *testing.T) {
	w := connectWorld(t)
	w.Store.IdentityProviders = []string{"tenant-1/123456789012"}

	_, registered, err := w.Service.AWSIdentityProviderRegistered(apptest.As(owner), stackScope, "210987654321")

	require.NoError(t, err)
	assert.False(t, registered)
}

// What another tenant registered is that tenant's: its provider is in an
// account this one may not share.
func TestAWSIdentityProviderRegistered_AnotherTenantsProviderDoesntCount(t *testing.T) {
	w := connectWorld(t)
	w.Store.IdentityProviders = []string{"tenant-2/123456789012"}

	_, registered, err := w.Service.AWSIdentityProviderRegistered(apptest.As(owner), stackScope, "123456789012")

	require.NoError(t, err)
	assert.False(t, registered)
}

// A viewer can't start a connection, so they can't ask what one would make.
func TestAWSIdentityProviderRegistered_AViewerIsForbidden(t *testing.T) {
	w := connectWorld(t)
	w.GrantStack(stackViewer, authorization.RelationViewer)

	_, _, err := w.Service.AWSIdentityProviderRegistered(apptest.As(stackViewer), stackScope, "123456789012")

	assert.ErrorIs(t, err, app.ErrForbidden)
}

func TestAWSIdentityProviderRegistered_AnElevenDigitAccountIsAQueryError(t *testing.T) {
	w := connectWorld(t)

	_, _, err := w.Service.AWSIdentityProviderRegistered(apptest.As(owner), stackScope, "12345678901")

	require.ErrorIs(t, err, app.ErrInvalidQuery)
	require.Len(t, app.FieldErrors(err), 1)
	assert.Equal(t, "account_id", app.FieldErrors(err)[0].Parameter)
}

func TestAWSIdentityProviderRegistered_ATemplateScopeAsksForItsStack(t *testing.T) {
	w, scope := templateConnectWorld(t)
	w.Store.IdentityProviders = []string{"tenant-1/123456789012"}

	_, registered, err := w.Service.AWSIdentityProviderRegistered(apptest.As(owner), scope, "123456789012")

	require.NoError(t, err)
	assert.True(t, registered)
}
