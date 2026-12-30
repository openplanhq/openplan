package postgres_test

import (
	"testing"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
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

// What a run of st-web is given: its stack's entries and its own, a name both
// have twice, and nothing of st-api beside it or of stack-2.
// @openspec backend/environment/handling#from-the-stack
// @openspec backend/environment/handling#from-the-template
// @openspec backend/environment/handling#the-same-name-in-both
// @openspec backend/environment/handling#someone-elses
func TestARunIsGivenItsStacksCredentialsAndItsOwnTemplatesAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.installInAnotherStack("st-far")
	f.stackTemplate(tenantA, "st-web")
	f.stackTemplate(tenantA, "st-api")
	f.exec(`insert into scoped_credentials (id, tenant_id, stack_id, name, ciphertext, created_at) values
		('cred-1', $1, 'stack-1', 'AWS_REGION', 'sealed', now()), ('cred-2', $1, 'stack-1', 'DD_API_KEY', 'sealed', now()),
		('cred-3', $1, 'stack-2', 'STACK_2', 'sealed', now())`, tenantA)
	f.templateCredential("cred-4", "st-web", "AWS_REGION", 0)
	f.templateCredential("cred-5", "st-web", "TF_VAR_size", 1)
	f.templateCredential("cred-6", "st-api", "ST_API", 2)
	f.templateCredential("cred-7", "st-far", "ST_FAR", 3)

	credentials, err := f.store.ListCredentialsForStackTemplate(t.Context(), tenantA, "st-web")

	require.NoError(t, err)
	assert.ElementsMatch(t, [][2]string{
		{"", "AWS_REGION"}, {"", "DD_API_KEY"},
		{"st-web", "AWS_REGION"}, {"st-web", "TF_VAR_size"},
	}, namesByInstall(credentials))
}

// Deleting one through a stack goes by this list (app.DeleteCredential), so an
// owner of stack-1 can't delete stack-2's.
// @openspec backend/auth/visibility#through-a-run-or-a-stack-they-can-see
func TestAStacksCredentialsLeaveOutAnotherStacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.installInAnotherStack("st-api")
	f.exec(`insert into scoped_credentials (id, tenant_id, stack_id, name, ciphertext, created_at) values
		('cred-1', $1, 'stack-1', 'AWS_REGION', 'sealed', now()), ('cred-2', $1, 'stack-2', 'AWS_REGION', 'sealed', now())`, tenantA)

	credentials, err := f.store.ListCredentials(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1")

	require.NoError(t, err)
	assert.Equal(t, []domain.CredentialID{"cred-1"}, keys(credentials, func(credential domain.Credential) domain.CredentialID { return credential.ID }))
}

// An api started without the key has a store like this one. The service over it
// has to refuse, not keep the value as it came.
// @openspec backend/environment/handling#no-encryption-key
func TestWithoutAnEncryptionKeyNothingIsAdded(t *testing.T) {
	t.Parallel()
	f := installable(t)
	auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)
	subject, err := authorization.SubjectFromOIDCSub("olive")
	require.NoError(t, err)
	stack, err := authorization.ObjectFromID(authorization.TypeStack, "stack-1")
	require.NoError(t, err)
	owner, err := authorization.NewGrant(subject, stack, authorization.RelationOwner)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(t.Context(), owner))
	service := app.NewService(app.Service{Authorization: auth, Stacks: f.store, Credentials: f.store, CredentialCipher: f.store, Audit: f.store})

	for name, sensitive := range map[string]bool{"API_KEY": true, "AWS_REGION": false} {
		_, err := service.CreateCredential(as(t.Context(), "olive"), app.CreateCredentialCommand{
			TenantID: tenantA, Scope: domain.CredentialScopeStack, StackID: "stack-1", Name: name, Value: "eu-west-1", Sensitive: &sensitive,
		})

		require.ErrorIs(t, err, app.ErrCredentialEncryptionUnavailable)
	}
	assert.Equal(t, 0, f.count(`select count(*) from scoped_credentials`))
}

// What an entry is added as is kept with it: every later list, and what a run
// shows, go by that. Nobody says which of the two API_KEY is.
// @openspec backend/environment/handling#a-secret
// @openspec backend/environment/handling#a-variable
// @openspec backend/environment/handling#nobody-says-which-it-is
func TestAnEntryIsKeptAsWhatItWasAddedAs(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	store := postgres.NewStore(a.pool, postgres.WithCredentialCipher(credentialCipher(t)))
	service := a.serviceOver(store)
	service.Credentials, service.CredentialCipher = store, store
	olive := as(t.Context(), "olive")
	for name, sensitive := range map[string]*bool{"API_KEY": nil, "DB_PASSWORD": new(true), "AWS_REGION": new(false)} {
		_, err := service.CreateCredential(olive, app.CreateCredentialCommand{
			TenantID: tenantA, Scope: domain.CredentialScopeStack, StackID: "stack-1", Name: name, Value: "eu-west-1", Sensitive: sensitive,
		})
		require.NoError(t, err)
	}

	listed, err := service.ListCredentials(olive, app.ListCredentialsCommand{TenantID: tenantA, Scope: domain.CredentialScopeStack, StackID: "stack-1"})

	require.NoError(t, err)
	shown := map[string]string{}
	for _, entry := range listed {
		shown[entry.Name] = entry.Value
	}
	assert.Equal(t, map[string]string{"API_KEY": "", "DB_PASSWORD": "", "AWS_REGION": "eu-west-1"}, shown)
}

// A template's variables are kept in the clear, for everyone who can see the
// stack. st-web's size is m until it moves to a revision that marks size
// sensitive. vera only views the stack.
// @openspec backend/auth/visibility#a-variables-value
// @openspec backend/auth/visibility#a-variable-that-becomes-sensitive
func TestAVariableThatBecomesSensitiveKeepsNoValue(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	a.exec(`insert into template_variables (template_revision_id, name, required, has_default, sensitive, has_validation)
		values ($1, 'size', false, false, true, false)`, olderRevision)
	service := a.openplan()
	shown := func() string {
		view, err := service.GetStack(as(t.Context(), "vera"), app.GetStackCommand{TenantID: tenantA, StackID: "stack-1"})
		require.NoError(t, err)
		require.Len(t, view.Templates, 1)
		return string(view.Templates[0].DesiredConfigJSON)
	}
	require.JSONEq(t, `{"size": "m"}`, shown())

	_, err := service.ChangeStackTemplateRevision(as(t.Context(), "olive"), app.ChangeStackTemplateRevisionCommand{
		TenantID: tenantA, StackTemplateID: webTemplate, TargetTemplateRevisionID: olderRevision,
	})

	require.NoError(t, err)
	assert.JSONEq(t, `{}`, shown())
}

// @openspec ui/environment#adding-to-a-template
func TestAStacksOwnCredentialsLeaveOutItsTemplates(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	f.templateCredential("cred-1", "st-web", "DB_PASSWORD", 0)
	f.exec(`insert into scoped_credentials (id, tenant_id, stack_id, name, ciphertext, created_at)
		values ('cred-2', $1, 'stack-1', 'AWS_REGION', 'sealed', now())`, tenantA)

	credentials, err := f.store.ListCredentials(t.Context(), tenantA, domain.CredentialScopeStack, "stack-1")

	require.NoError(t, err)
	assert.Equal(t, [][2]string{{"", "AWS_REGION"}}, namesByInstall(credentials))
}

// @openspec ui/environment#the-order-of-the-list
func TestCredentialsAreInTheOrderAdded(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	// Neither their IDs nor their names are in the order they were added.
	f.templateCredential("cred-3", "st-web", "ZONE", 0)
	f.templateCredential("cred-1", "st-web", "REGION", 1)
	f.templateCredential("cred-2", "st-web", "ACCOUNT", 2)

	credentials, err := f.store.ListCredentials(t.Context(), tenantA, domain.CredentialScopeStackTemplate, "st-web")

	require.NoError(t, err)
	assert.Equal(t, [][2]string{{"st-web", "ZONE"}, {"st-web", "REGION"}, {"st-web", "ACCOUNT"}}, namesByInstall(credentials))
}

// @openspec ui/environment#a-name-that-is-taken
func TestAddingACredentialWithANameTheTemplateHasIsADuplicate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, "st-web")
	f.templateCredential("cred-1", "st-web", "AWS_KEY", 0)

	err := f.store.CreateCredential(t.Context(), domain.Credential{ID: "cred-2", TenantID: tenantA, StackTemplateID: "st-web", Name: "AWS_KEY", Ciphertext: "sealed", CreatedAt: startedAt})

	assert.ErrorIs(t, err, app.ErrDuplicateCredentialName)
}
