package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

var (
	startedAt   = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	connectedAt = time.Date(2026, 12, 11, 9, 5, 0, 0, time.UTC)
)

// stackConnection is a waiting connection of stack-1 to account.
func stackConnection(id domain.AWSConnectionID, account string) domain.AWSConnection {
	return domain.AWSConnection{
		ID: id, TenantID: tenantA, StackID: "stack-1", AccountID: account,
		CloudFormationStack: "openplan-web-1a2b3c4d",
		PlanRoleName:        "openplan-web-1a2b3c4d-plan", ApplyRoleName: "openplan-web-1a2b3c4d-apply",
		PlanPolicyARNs:         []string{"arn:aws:iam::aws:policy/ReadOnlyAccess"},
		ApplyPolicyARNs:        []string{"arn:aws:iam::aws:policy/AdministratorAccess"},
		CreateIdentityProvider: true,
		Status:                 domain.AWSConnectionWaiting, StartedBy: "user-1", StartedAt: startedAt,
	}
}

// templateConnection is a waiting connection of one install alone.
func templateConnection(id domain.AWSConnectionID, install domain.StackTemplateID, account string) domain.AWSConnection {
	connection := stackConnection(id, account)
	connection.StackID = ""
	connection.StackTemplateID = install
	return connection
}

func (f fixture) connections() int {
	f.t.Helper()
	var count int
	require.NoError(f.t, f.pool.QueryRow(f.t.Context(), `select count(*) from aws_connections`).Scan(&count))
	return count
}

func TestAStartReplacesAWaitingConnection(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	_, err = f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-2", "222222222222"))
	require.NoError(t, err)

	got, err := f.store.GetAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1")
	require.NoError(t, err)
	assert.Equal(t, "222222222222", got.AccountID)
	assert.Equal(t, 1, f.connections())
}

func TestAStartBesideAConnectedConnectionIsRefused(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)

	_, err = f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-2", "222222222222"))

	assert.ErrorIs(t, err, app.ErrAWSConnectionExists)
}

func TestConfirmingRecordsWhoAndWhen(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	got, err := f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-2", connectedAt)

	require.NoError(t, err)
	assert.Equal(t, domain.AWSConnectionConnected, got.Status)
	assert.Equal(t, domain.UserID("user-2"), got.ConnectedBy)
	assert.True(t, connectedAt.Equal(got.ConnectedAt), "connected at %v", got.ConnectedAt)
}

func TestConfirmingTwiceKeepsTheFirstConfirmation(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)

	got, err := f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-2", connectedAt.Add(time.Hour))

	require.NoError(t, err)
	assert.Equal(t, domain.UserID("user-1"), got.ConnectedBy)
	assert.True(t, connectedAt.Equal(got.ConnectedAt), "connected at %v", got.ConnectedAt)
}

func TestConfirmingWithNothingStartedIsNotFound(t *testing.T) {
	t.Parallel()
	f := installable(t)

	_, err := f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestDisconnectingRemovesTheConnection(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	require.NoError(t, f.store.DeleteAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1"))

	_, err = f.store.GetAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1")
	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestDisconnectingWithNothingThereIsNotFound(t *testing.T) {
	t.Parallel()
	f := installable(t)

	err := f.store.DeleteAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1")

	assert.ErrorIs(t, err, app.ErrNotFound)
}

// A stack with installs can't be deleted (0054 restricts it), so these are
// the two deletions that can happen: the stack once it has none, and an
// install on its own.
func TestDeletingTheStackDeletesItsConnection(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	f.exec(`delete from stacks where id = 'stack-1'`)

	assert.Equal(t, 0, f.connections())
}

func TestDeletingAnInstallDeletesItsConnection(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-1", "st-web", "111111111111"))
	require.NoError(t, err)

	f.exec(`delete from stack_templates where id = 'st-web'`)

	assert.Equal(t, 0, f.connections())
}

func TestARunSeesOnlyConnectedConnections(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-2", "st-web", "222222222222"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStackTemplate, "st-web", "user-1", connectedAt)
	require.NoError(t, err)

	stack, template, err := f.store.ConnectedAWSConnectionsForStackTemplate(t.Context(), tenantA, "st-web")

	require.NoError(t, err)
	assert.Nil(t, stack, "the stack's connection is still waiting")
	require.NotNil(t, template)
	assert.Equal(t, "222222222222", template.AccountID)
}

func TestARunSeesItsStacksConnection(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)

	stack, template, err := f.store.ConnectedAWSConnectionsForStackTemplate(t.Context(), tenantA, "st-web")

	require.NoError(t, err)
	require.NotNil(t, stack)
	assert.Equal(t, "openplan-web-1a2b3c4d-plan", stack.PlanRoleName)
	assert.Equal(t, []string{"arn:aws:iam::aws:policy/ReadOnlyAccess"}, stack.PlanPolicyARNs)
	assert.Nil(t, template)
}

func TestAnotherTenantsConnectionIsInvisible(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	_, err = f.store.GetAWSConnection(t.Context(), tenantB, domain.CredentialScopeStack, "stack-1")

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestAnAccountIsConnectedOnlyByAConnectedRow(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	waiting, err := f.store.AWSAccountConnected(t.Context(), tenantA, "111111111111")
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)
	connected, err := f.store.AWSAccountConnected(t.Context(), tenantA, "111111111111")
	require.NoError(t, err)

	assert.False(t, waiting, "a waiting connection hasn't made the provider yet")
	assert.True(t, connected)
}
