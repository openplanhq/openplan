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

// @openspec ui/cloud-credentials#someone-connected-it-before-you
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

// @openspec ui/cloud-credentials#someone-cancelled-it-before-you-confirmed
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

// The keys' cascades, for a row removed by hand: openplan removes neither a
// stack's row nor an install's, and deleting a stack erases its connections
// itself. A stack's row with installs can't be removed (0054 restricts it).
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

// @openspec ui/cloud-credentials#runs-in-the-meantime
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

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantsConnectionIsInvisible(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	_, err = f.store.GetAWSConnection(t.Context(), tenantB, domain.CredentialScopeStack, "stack-1")

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestAWaitingConnectionDoesNotMeanTheAccountHasTheProvider(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	has, err := f.store.AWSAccountHasIdentityProvider(t.Context(), tenantA, "111111111111")

	require.NoError(t, err)
	assert.False(t, has, "its CloudFormation stack may never have been created")
}

// @openspec ui/cloud-credentials#an-account-that-was-connected-before
func TestAConfirmedConnectionMeansTheAccountHasTheProvider(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)

	has, err := f.store.AWSAccountHasIdentityProvider(t.Context(), tenantA, "111111111111")

	require.NoError(t, err)
	assert.True(t, has)
}

// The provider is kept in AWS when a connection's stack is deleted
// (DeletionPolicy Retain), so connecting again after a disconnect must not
// try to create it a second time.
// @openspec ui/cloud-credentials#an-account-that-was-connected-before
func TestAnAccountKeepsItsProviderAfterDisconnecting(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)
	require.NoError(t, f.store.DeleteAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1"))

	has, err := f.store.AWSAccountHasIdentityProvider(t.Context(), tenantA, "111111111111")

	require.NoError(t, err)
	assert.True(t, has)
}

func TestATemplateStartReplacesAWaitingConnectionAndIsRefusedBesideAConnectedOne(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-1", "st-web", "111111111111"))
	require.NoError(t, err)
	replaced, err := f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-2", "st-web", "222222222222"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStackTemplate, "st-web", "user-1", connectedAt)
	require.NoError(t, err)

	_, err = f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-3", "st-web", "333333333333"))

	assert.Equal(t, domain.AWSConnectionID("conn-1"), replaced.ID, "a replaced connection keeps its id")
	assert.Equal(t, "222222222222", replaced.AccountID)
	assert.ErrorIs(t, err, app.ErrAWSConnectionExists)
}

func TestStartingForAStackThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestAWaitingRowWithSomeoneWhoConfirmedItIsRefused(t *testing.T) {
	t.Parallel()
	f := installable(t)

	_, err := f.pool.Exec(t.Context(), `
		insert into aws_connections (id, tenant_id, stack_id, account_id, cloudformation_stack, plan_role_name,
			apply_role_name, plan_policy_arns, apply_policy_arns, create_identity_provider, status,
			started_by, started_at, connected_by)
		values ('conn-1', $1, 'stack-1', '111111111111', 's', 'p', 'a', '{x}', '{y}', true, 'waiting', 'user-1', now(), 'user-2')
	`, tenantA)

	assert.ErrorContains(t, err, "aws_connections_connected_by")
}

// Each query filters by tenant on its own; Get's test above doesn't cover
// these, and dropping any one filter would let tenant B act on A's row.

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotConfirmAConnection(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantB, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotDisconnectAConnection(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	err = f.store.DeleteAWSConnection(t.Context(), tenantB, domain.CredentialScopeStack, "stack-1")

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestAnotherTenantsProviderIsNotThisTenants(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)

	has, err := f.store.AWSAccountHasIdentityProvider(t.Context(), tenantB, "111111111111")

	require.NoError(t, err)
	assert.False(t, has)
}

func TestAnotherTenantsRunSeesNoConnection(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)

	stack, template, err := f.store.ConnectedAWSConnectionsForStackTemplate(t.Context(), tenantB, "st-web")

	require.NoError(t, err)
	assert.Nil(t, stack)
	assert.Nil(t, template)
}

// Cancelling drops a start nobody confirmed, and nothing else: a page that
// still shows "waiting" after someone confirmed must not delete what runs
// now sign in with.
func TestCancellingAWaitingConnectionRemovesIt(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	require.NoError(t, f.store.DeleteWaitingAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1"))

	assert.Equal(t, 0, f.connections())
}

// @openspec ui/cloud-credentials#someone-confirmed-it-before-you-cancelled
func TestCancellingAConnectedConnectionIsRefusedAndKeepsIt(t *testing.T) {
	t.Parallel()
	f := installable(t)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1", "user-1", connectedAt)
	require.NoError(t, err)

	err = f.store.DeleteWaitingAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1")

	assert.ErrorIs(t, err, app.ErrAWSConnectionExists)
	assert.Equal(t, 1, f.connections())
}

func TestCancellingWithNothingThereIsNotFound(t *testing.T) {
	t.Parallel()
	f := installable(t)

	err := f.store.DeleteWaitingAWSConnection(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1")

	assert.ErrorIs(t, err, app.ErrNotFound)
}

// installInAnotherStack installs id in stack-2, a second stack of tenant A,
// for what a list of stack-1's must leave out.
func (f fixture) installInAnotherStack(id domain.StackTemplateID) {
	f.t.Helper()
	f.stackTemplate(tenantA, id)
	f.exec(`insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-2', $1, 'api', 'api', 'user-1', now())`, tenantA)
	f.exec(`update stack_templates set stack_id = 'stack-2' where id = $1`, id)
}

// accountsByInstall is each listed connection's install and account, in the
// list's order.
func accountsByInstall(connections []domain.AWSConnection) [][2]string {
	pairs := make([][2]string, 0, len(connections))
	for _, connection := range connections {
		pairs = append(pairs, [2]string{string(connection.StackTemplateID), connection.AccountID})
	}
	return pairs
}

func TestAStacksTemplateConnectionsAreEachInstallsOwnByInstall(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	f.stackTemplate(tenantA, "st-api")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-1", "st-web", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-2", "st-api", "222222222222"))
	require.NoError(t, err)
	_, err = f.store.ConfirmAWSConnection(t.Context(), tenantA, domain.CredentialScopeStackTemplate, "st-api", "user-1", connectedAt)
	require.NoError(t, err)

	connections, err := f.store.ListStackTemplateAWSConnections(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	// st-api sorts before st-web; st-api's is connected and st-web's waiting,
	// and both are listed.
	assert.Equal(t, [][2]string{{"st-api", "222222222222"}, {"st-web", "111111111111"}}, accountsByInstall(connections))
}

func TestAStacksTemplateConnectionsLeaveOutTheStacksOwn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-1", "111111111111"))
	require.NoError(t, err)

	connections, err := f.store.ListStackTemplateAWSConnections(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	assert.Empty(t, connections)
}

func TestAStacksTemplateConnectionsLeaveOutADestroyedInstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-1", "st-web", "111111111111"))
	require.NoError(t, err)
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = 'st-web'`)

	connections, err := f.store.ListStackTemplateAWSConnections(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	assert.Empty(t, connections)
}

func TestAStacksTemplateConnectionsLeaveOutAnotherStacksInstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.installInAnotherStack("st-api")
	_, err := f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-1", "st-api", "111111111111"))
	require.NoError(t, err)

	connections, err := f.store.ListStackTemplateAWSConnections(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	assert.Empty(t, connections)
}
