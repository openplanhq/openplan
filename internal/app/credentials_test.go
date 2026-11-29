package app_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// A credential's value is stored only as the cipher's output, and a
// sensitive one is never shown back: not in the answer to its create, not in
// a list.

// owner manages the fixture stack's credentials.
const owner = "olive"

func credentialWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.givenStack()
	w.grantStack(owner, authorization.RelationOwner)
	return w
}

func notSensitive() *bool {
	sensitive := false
	return &sensitive
}

func TestCreateCredential_StoresOnlyTheCiphertext(t *testing.T) {
	w := credentialWorld(t)

	_, err := w.service.CreateCredential(as(owner), app.CreateCredentialCommand{
		TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t",
	})

	require.NoError(t, err)
	require.Len(t, w.store.Credentials, 1)
	stored := w.store.Credentials[0]
	assert.NotContains(t, stored.Ciphertext, "s3cr3t")
	opened, err := w.cipher.Decrypt(stored.Ciphertext)
	require.NoError(t, err)
	assert.Equal(t, "s3cr3t", opened, "the stored ciphertext is the cipher's sealing of the value")
}

func TestCreateCredential_UnsaidSensitivityStoresItAsSensitive(t *testing.T) {
	// A caller that says nothing gets the safe side (#497).
	w := credentialWorld(t)

	created, err := w.service.CreateCredential(as(owner), app.CreateCredentialCommand{
		TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t",
	})

	require.NoError(t, err)
	assert.True(t, w.store.Credentials[0].Sensitive)
	assert.True(t, created.Sensitive)
	assert.Empty(t, created.Value)
}

func TestCreateCredential_NotSensitiveValueIsAnsweredBack(t *testing.T) {
	w := credentialWorld(t)

	created, err := w.service.CreateCredential(as(owner), app.CreateCredentialCommand{
		TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID, Name: "AWS_REGION", Value: "eu-west-1", Sensitive: notSensitive(),
	})

	require.NoError(t, err)
	assert.Equal(t, "eu-west-1", created.Value)
}

func TestCreateCredential_WithoutACipherStoresNothing(t *testing.T) {
	w := credentialWorld(t)
	w.service.CredentialCipher = nil

	_, err := w.service.CreateCredential(as(owner), app.CreateCredentialCommand{
		TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID, Name: "AWS_SECRET_ACCESS_KEY", Value: "s3cr3t",
	})

	require.ErrorIs(t, err, app.ErrCredentialEncryptionUnavailable)
	assert.Empty(t, w.store.Credentials)
}

func TestCreateCredential_NameThatIsNotAnEnvironmentVariableIsRefused(t *testing.T) {
	w := credentialWorld(t)

	_, err := w.service.CreateCredential(as(owner), app.CreateCredentialCommand{
		TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID, Name: "1PASSWORD", Value: "s3cr3t",
	})

	require.ErrorIs(t, err, app.ErrCredentialNameInvalid)
	assert.Empty(t, w.store.Credentials)
}

func TestListCredentials_SensitiveValueIsNeverInTheAnswer(t *testing.T) {
	// Checked on the encoded answer, which is what reaches a client: the
	// value must be absent, not merely in a field the client ignores.
	w := credentialWorld(t)
	w.givenStackCredential(credentialID, "AWS_SECRET_ACCESS_KEY", "s3cr3t", true)

	listed, err := w.service.ListCredentials(as(owner), app.ListCredentialsCommand{TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID})

	require.NoError(t, err)
	encoded, err := json.Marshal(listed)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "s3cr3t")
	assert.NotContains(t, string(encoded), w.store.Credentials[0].Ciphertext)
}

func TestListCredentials_NotSensitiveValueIsOpened(t *testing.T) {
	w := credentialWorld(t)
	w.givenStackCredential(credentialID, "AWS_REGION", "eu-west-1", false)

	listed, err := w.service.ListCredentials(as(owner), app.ListCredentialsCommand{TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID})

	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "eu-west-1", listed[0].Value)
}

func TestListCredentials_ValueThatWontOpenFailsTheWholeList(t *testing.T) {
	// A wrong or missing key is an operator fault; hiding the row would make
	// the credential look deleted.
	w := credentialWorld(t)
	w.store.Credentials = append(w.store.Credentials, domain.Credential{
		ID: credentialID, TenantID: tenant, StackID: stackID, Name: "AWS_REGION", Ciphertext: "sealed-with-another-key", Sensitive: false,
	})

	_, err := w.service.ListCredentials(as(owner), app.ListCredentialsCommand{TenantID: tenant, Scope: domain.CredentialScopeStack, StackID: stackID})

	require.Error(t, err)
}

func TestDeleteCredential_CredentialOfAnotherScopeIsNotFoundAndKept(t *testing.T) {
	// Managing one stack's credentials must not reach another owner's: the
	// credential has to be found under the scope the caller is authorized on.
	w := credentialWorld(t)
	w.store.Credentials = append(w.store.Credentials, domain.Credential{ID: "cred-elsewhere", TenantID: tenant, StackID: "stack-2", Name: "TOKEN", Ciphertext: "x", Sensitive: true})

	err := w.service.DeleteCredential(as(owner), app.DeleteCredentialCommand{TenantID: tenant, StackID: stackID, CredentialID: "cred-elsewhere"})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Len(t, w.store.Credentials, 1)
}

func TestDeleteCredential_RemovesTheScopesCredential(t *testing.T) {
	w := credentialWorld(t)
	w.givenStackCredential(credentialID, "AWS_SECRET_ACCESS_KEY", "s3cr3t", true)

	err := w.service.DeleteCredential(as(owner), app.DeleteCredentialCommand{TenantID: tenant, StackID: stackID, CredentialID: credentialID})

	require.NoError(t, err)
	assert.Empty(t, w.store.Credentials)
}
