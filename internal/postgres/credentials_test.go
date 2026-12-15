package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

// templateCredential stores a credential of install alone, added at minute
// past 9:00 on the day the connections above start.
func (f fixture) templateCredential(id domain.CredentialID, install domain.StackTemplateID, name string, minute int) {
	f.t.Helper()
	f.exec(`insert into scoped_credentials (id, tenant_id, stack_template_id, name, ciphertext, created_at)
		values ($1, $2, $3, $4, 'sealed', $5::timestamptz + make_interval(mins => $6))`,
		id, tenantA, install, name, startedAt, minute)
}

// namesByInstall is each listed credential's install and name, in the list's
// order.
func namesByInstall(credentials []domain.Credential) [][2]string {
	pairs := make([][2]string, 0, len(credentials))
	for _, credential := range credentials {
		pairs = append(pairs, [2]string{string(credential.StackTemplateID), credential.Name})
	}
	return pairs
}

func TestAStacksTemplateCredentialsAreByInstallThenInTheOrderAdded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	f.stackTemplate(tenantA, "st-api")
	f.templateCredential("cred-1", "st-web", "TF_VAR_region", 0)
	f.templateCredential("cred-2", "st-api", "TF_VAR_size", 1)
	f.templateCredential("cred-3", "st-web", "AWS_ROLE_ARN", 2)

	credentials, err := f.store.ListStackTemplateCredentials(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	// st-api sorts before st-web, and st-web's region was added before its
	// role, whatever their names.
	assert.Equal(t, [][2]string{
		{"st-api", "TF_VAR_size"},
		{"st-web", "TF_VAR_region"},
		{"st-web", "AWS_ROLE_ARN"},
	}, namesByInstall(credentials))
}

func TestAStacksTemplateCredentialsLeaveOutTheStacksOwn(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	f.exec(`insert into scoped_credentials (id, tenant_id, stack_id, name, ciphertext, created_at)
		values ('cred-1', $1, 'stack-1', 'AWS_REGION', 'sealed', now())`, tenantA)

	credentials, err := f.store.ListStackTemplateCredentials(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	assert.Empty(t, credentials)
}

func TestAStacksTemplateCredentialsLeaveOutADestroyedInstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	f.templateCredential("cred-1", "st-web", "TF_VAR_region", 0)
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = 'st-web'`)

	credentials, err := f.store.ListStackTemplateCredentials(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	assert.Empty(t, credentials)
}

func TestAStacksTemplateCredentialsLeaveOutAnotherStacksInstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.installInAnotherStack("st-api")
	f.templateCredential("cred-1", "st-api", "TF_VAR_size", 0)

	credentials, err := f.store.ListStackTemplateCredentials(t.Context(), tenantA, "stack-1")

	require.NoError(t, err)
	assert.Empty(t, credentials)
}
