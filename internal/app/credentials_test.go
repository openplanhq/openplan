package app_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// A credential's value is stored only as the cipher's output, and a
// sensitive one is never shown back: not in the answer to its create, not in
// a list.

// owner manages the fixture stack's credentials.
const owner = "olive"

func credentialWorld(t *testing.T) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenStack()
	w.GrantStack(owner, authorization.RelationOwner)
	return w
}

func notSensitive() *bool {
	sensitive := false
	return &sensitive
}

func TestCreateCredential_StoresOnlyTheCiphertext(t *testing.T) {
	w := credentialWorld(t)

	_, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
		TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t",
	})

	require.NoError(t, err)
	require.Len(t, w.Store.Credentials, 1)
	stored := w.Store.Credentials[0]
	assert.NotContains(t, stored.Ciphertext, "s3cr3t")
	opened, err := w.Cipher.Decrypt(stored.Ciphertext)
	require.NoError(t, err)
	assert.Equal(t, "s3cr3t", opened, "the stored ciphertext is the cipher's sealing of the value")
}

func TestCreateCredential_UnsaidSensitivityStoresItAsSensitive(t *testing.T) {
	// A caller that says nothing gets the safe side (#497).
	w := credentialWorld(t)

	created, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
		TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t",
	})

	require.NoError(t, err)
	assert.True(t, w.Store.Credentials[0].Sensitive)
	assert.True(t, created.Sensitive)
	assert.Empty(t, created.Value)
}

func TestCreateCredential_NotSensitiveValueIsAnsweredBack(t *testing.T) {
	w := credentialWorld(t)

	created, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
		TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: "AWS_REGION", Value: "eu-west-1", Sensitive: notSensitive(),
	})

	require.NoError(t, err)
	assert.Equal(t, "eu-west-1", created.Value)
}

func TestCreateCredential_WithoutACipherStoresNothing(t *testing.T) {
	w := credentialWorld(t)
	w.Service.CredentialCipher = nil

	_, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
		TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t",
	})

	require.ErrorIs(t, err, app.ErrCredentialEncryptionUnavailable)
	assert.Empty(t, w.Store.Credentials)
}

// @openspec ui/environment#a-name-openplan-doesnt-take
func TestCreateCredential_NameThatIsNotAnEnvironmentVariableIsRefused(t *testing.T) {
	w := credentialWorld(t)

	_, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
		TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: "1PASSWORD", Value: "s3cr3t",
	})

	require.ErrorIs(t, err, app.ErrCredentialNameInvalid)
	assert.Empty(t, w.Store.Credentials)
}

// A credential only ever supplies a credential. Credentials go last in a
// run's environment, where they win, so a name that turns on Terraform's
// debug log (which writes values redaction can't catch), adds arguments to
// the commands openplan runs, or overrides a variable openplan sets itself is
// refused at its field, naming the rule.
// @openspec ui/environment#a-name-openplan-doesnt-take
func TestCreateCredential_ReservedNameIsRefusedAtItsField(t *testing.T) {
	for _, name := range []string{
		"TF_LOG", "TF_LOG_PROVIDER", "TF_CLI_ARGS", "TF_CLI_ARGS_plan", "TF_CLI_ARGS_apply",
		"TF_IN_AUTOMATION", "TF_WORKSPACE", "PATH", "HOME", "TMPDIR",
		"HTTPS_PROXY", "no_proxy", "SSL_CERT_FILE",
		"AWS_ROLE_ARN", "AWS_ROLE_SESSION_NAME", "AWS_WEB_IDENTITY_TOKEN_FILE",
	} {
		t.Run(name, func(t *testing.T) {
			w := credentialWorld(t)

			_, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
				TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: name, Value: "x",
			})

			require.ErrorIs(t, err, app.ErrCredentialNameInvalid)
			require.Len(t, app.FieldErrors(err), 1)
			assert.Equal(t, []string{"name"}, app.FieldErrors(err)[0].Path)
			assert.Contains(t, app.FieldErrors(err)[0].Message, name+" is reserved")
			assert.Empty(t, w.Store.Credentials)
		})
	}
}

// What a run is meant to take from a credential stays allowed, however close
// to a reserved name: a sensitive variable's TF_VAR_ secret, the state
// backend's -backend-config in TF_CLI_ARGS_init, a registry token, and
// workload identity's own switches.
func TestCreateCredential_NameBesideAReservedOneIsStored(t *testing.T) {
	for _, name := range []string{"TF_VAR_db_password", "TF_CLI_ARGS_init", "TF_TOKEN_app_terraform_io", "OPENPLAN_AWS_PROVIDER_AUTH"} {
		t.Run(name, func(t *testing.T) {
			w := credentialWorld(t)

			_, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
				TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID, Name: name, Value: "x",
			})

			require.NoError(t, err)
			require.Len(t, w.Store.Credentials, 1)
			assert.Equal(t, name, w.Store.Credentials[0].Name)
		})
	}
}

// @openspec ui/environment#a-saved-secret
func TestListCredentials_SensitiveValueIsNeverInTheAnswer(t *testing.T) {
	// Checked on the encoded answer, which is what reaches a client: the
	// value must be absent, not merely in a field the client ignores.
	w := credentialWorld(t)
	w.GivenStackCredential(apptest.CredentialID, "AWS_SECRET_ACCESS_KEY", "s3cr3t", true)

	listed, err := w.Service.ListCredentials(apptest.As(owner), app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID})

	require.NoError(t, err)
	encoded, err := json.Marshal(listed)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "s3cr3t")
	assert.NotContains(t, string(encoded), w.Store.Credentials[0].Ciphertext)
}

func TestListCredentials_NotSensitiveValueIsOpened(t *testing.T) {
	w := credentialWorld(t)
	w.GivenStackCredential(apptest.CredentialID, "AWS_REGION", "eu-west-1", false)

	listed, err := w.Service.ListCredentials(apptest.As(owner), app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID})

	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "eu-west-1", listed[0].Value)
}

func TestListCredentials_ValueThatWontOpenFailsTheWholeList(t *testing.T) {
	// A wrong or missing key is an operator fault; hiding the row would make
	// the credential look deleted.
	w := credentialWorld(t)
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{
		ID: apptest.CredentialID, TenantID: apptest.Tenant, StackID: apptest.StackID, Name: "AWS_REGION", Ciphertext: "sealed-with-another-key", Sensitive: false,
	})

	_, err := w.Service.ListCredentials(apptest.As(owner), app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID})

	require.Error(t, err)
}

// @openspec backend/auth/visibility#through-a-run-or-a-stack-they-can-see
func TestDeleteCredential_CredentialOfAnotherScopeIsNotFoundAndKept(t *testing.T) {
	// Managing one stack's credentials must not reach another owner's: the
	// credential has to be found under the scope the caller is authorized on.
	w := credentialWorld(t)
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{ID: "cred-elsewhere", TenantID: apptest.Tenant, StackID: "stack-2", Name: "TOKEN", Ciphertext: "x", Sensitive: true})

	err := w.Service.DeleteCredential(apptest.As(owner), app.DeleteCredentialCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, CredentialID: "cred-elsewhere"})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Len(t, w.Store.Credentials, 1)
}

func TestDeleteCredential_CommandNamingAStackAndATemplateActsOnlyOnTheStack(t *testing.T) {
	// The stack is what authorizes this delete, so the stack's credentials are
	// all it may reach: olive owns stack-2 and nothing on stack-1, whose
	// template's credential must stay.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GivenStackTemplateCredential("cred-template", "REGION", "eu-west-1", false)
	w.GivenStackIn(apptest.Tenant, "stack-2", "Ledger", apptest.Now)
	w.GrantOn(owner, "stack-2", authorization.RelationOwner)

	err := w.Service.DeleteCredential(apptest.As(owner), app.DeleteCredentialCommand{
		TenantID: apptest.Tenant, StackID: "stack-2", StackTemplateID: apptest.StackTemplateID, CredentialID: "cred-template",
	})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Len(t, w.Store.Credentials, 1)
}

func TestDeleteCredential_RemovesTheScopesCredential(t *testing.T) {
	w := credentialWorld(t)
	w.GivenStackCredential(apptest.CredentialID, "AWS_SECRET_ACCESS_KEY", "s3cr3t", true)

	err := w.Service.DeleteCredential(apptest.As(owner), app.DeleteCredentialCommand{TenantID: apptest.Tenant, StackID: apptest.StackID, CredentialID: apptest.CredentialID})

	require.NoError(t, err)
	assert.Empty(t, w.Store.Credentials)
}

// @openspec backend/environment/handling#a-secret
func TestListCredentials_SensitiveValueIsNeverDecrypted(t *testing.T) {
	// The first of two layers: a sensitive row is not opened at all, so a
	// list needs no key that could open it. The fake cipher refuses ciphertext
	// it didn't seal, so decrypting this row would fail the list.
	w := credentialWorld(t)
	w.Store.Credentials = append(w.Store.Credentials, domain.Credential{
		ID: apptest.CredentialID, TenantID: apptest.Tenant, StackID: apptest.StackID, Name: "AWS_SECRET_ACCESS_KEY", Ciphertext: "sealed-with-another-key", Sensitive: true,
	})

	listed, err := w.Service.ListCredentials(apptest.As(owner), app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStack, StackID: apptest.StackID})

	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Empty(t, listed[0].Value)
}

// @openspec backend/environment/handling#a-variable
// @openspec ui/environment#adding-to-a-template
func TestListCredentials_StackTemplateScopeListsOnlyThatTemplatesCredentials(t *testing.T) {
	// The stack's own credential is a different scope and must not appear.
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(owner, authorization.RelationOwner)
	w.GivenStackCredential(apptest.CredentialID, "AWS_REGION", "us-east-1", false)
	w.GivenStackTemplateCredential("cred-template", "REGION", "eu-west-1", false)

	listed, err := w.Service.ListCredentials(apptest.As(owner), app.ListCredentialsCommand{TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID})

	require.NoError(t, err)
	assert.Equal(t, []app.CredentialMetadata{{
		ID: "cred-template", Name: "REGION", Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID,
		Sensitive: false, Value: "eu-west-1", CreatedAt: apptest.Now,
	}}, listed)
}

// @openspec ui/environment#adding-to-a-template
func TestCreateCredential_OnATemplateIsThatTemplatesAndNotTheStacks(t *testing.T) {
	w := apptest.NewWorld(t)
	w.GivenIdleStackTemplate()
	w.GrantStack(owner, authorization.RelationOwner)

	_, err := w.Service.CreateCredential(apptest.As(owner), app.CreateCredentialCommand{
		TenantID: apptest.Tenant, Scope: domain.CredentialScopeStackTemplate, StackTemplateID: apptest.StackTemplateID, Name: "DB_PASSWORD", Value: "s3cr3t",
	})

	require.NoError(t, err)
	require.Len(t, w.Store.Credentials, 1)
	assert.Equal(t, apptest.StackTemplateID, w.Store.Credentials[0].StackTemplateID)
	assert.Empty(t, w.Store.Credentials[0].StackID)
}
