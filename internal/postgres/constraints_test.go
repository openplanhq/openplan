package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

// The store turns the database's unique and foreign keys into the app's
// errors, which the API turns into 409s and 404s. Each mapping matches one
// constraint by name, so a renamed index would silently surface as a 500.

func stack(tenant domain.TenantID, id domain.StackID, slug string) domain.Stack {
	return domain.Stack{ID: id, TenantID: tenant, Name: slug, Slug: slug, CreatedBy: "user-1", CreatedAt: time.Now()}
}

// @openspec ui/create-stack#a-name-too-close-to-another-stacks
func TestCreatingAStackWithASlugTheTenantUsesIsADuplicate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, f.store.CreateStack(t.Context(), stack(tenantA, "stack-1", "web")))

	err := f.store.CreateStack(t.Context(), stack(tenantA, "stack-2", "web"))

	assert.ErrorIs(t, err, app.ErrDuplicateStackSlug)
}

func TestCreatingAStackWithASlugAnotherTenantUsesSucceeds(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, f.store.CreateStack(t.Context(), stack(tenantA, "stack-1", "web")))

	err := f.store.CreateStack(t.Context(), stack(tenantB, "stack-2", "web"))

	assert.NoError(t, err)
}

// installable arranges stack-1 and template tmpl-1 in tenant A.
func installable(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	f.exec(`insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ('stack-1', $1, 'web', 'web', 'user-1', now())`, tenantA)
	f.exec(`insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ('tmpl-1', $1, 'acme', 'infra', 'main', 'web')`, tenantA)
	return f
}

func install(id domain.StackTemplateID, key string) domain.StackTemplate {
	return domain.StackTemplate{
		ID: id, TenantID: tenantA, StackID: "stack-1", Key: key, TemplateID: "tmpl-1",
		WorkspaceName: "default", Lifecycle: domain.StackTemplateActive,
	}
}

func TestInstallingWithAKeyAnActiveInstallInTheStackHasIsADuplicate(t *testing.T) {
	t.Parallel()
	f := installable(t)
	require.NoError(t, f.store.CreateStackTemplate(t.Context(), install("st-1", "network")))

	err := f.store.CreateStackTemplate(t.Context(), install("st-2", "network"))

	assert.ErrorIs(t, err, app.ErrDuplicateStackTemplateKey)
}

func TestInstallingWithTheKeyOfADestroyedInstallSucceeds(t *testing.T) {
	t.Parallel()
	// Only active installs hold their key, so a destroyed one frees it.
	f := installable(t)
	require.NoError(t, f.store.CreateStackTemplate(t.Context(), install("st-1", "network")))
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = 'st-1'`)

	err := f.store.CreateStackTemplate(t.Context(), install("st-2", "network"))

	assert.NoError(t, err)
}

func TestInstallingIntoAStackThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()
	f := installable(t)
	missing := install("st-1", "network")
	missing.StackID = "stack-gone"

	err := f.store.CreateStackTemplate(t.Context(), missing)

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 0, f.count(`select count(*) from stack_templates`))
}

func TestInstallingATemplateThatWasDeletedIsNotFound(t *testing.T) {
	t.Parallel()
	f := installable(t)
	missing := install("st-1", "network")
	missing.TemplateID = "tmpl-gone"

	err := f.store.CreateStackTemplate(t.Context(), missing)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func TestInstallingARevisionThatWasDeletedIsNotFound(t *testing.T) {
	t.Parallel()
	// The revision went between the caller reading it and the install.
	f := installable(t)
	missing := install("st-1", "network")
	missing.DesiredTemplateRevisionID = "rev-gone"

	err := f.store.CreateStackTemplate(t.Context(), missing)

	assert.ErrorIs(t, err, app.ErrNotFound)
}

// @openspec backend/templates/catalogue#on-a-stack
// @openspec ui/registered-template#a-stack-still-has-it
func TestDeletingATemplateAStackStillHasInstalledIsRefused(t *testing.T) {
	t.Parallel()
	f := installable(t)
	require.NoError(t, f.store.CreateStackTemplate(t.Context(), install("st-1", "network")))

	err := f.store.DeleteTemplate(t.Context(), tenantA, "tmpl-1")

	require.ErrorIs(t, err, app.ErrTemplateInUse)
	assert.Equal(t, 1, f.count(`select count(*) from templates`))
}

func TestDeletingATemplateThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	err := f.store.DeleteTemplate(t.Context(), tenantA, "tmpl-gone")

	assert.ErrorIs(t, err, app.ErrNotFound)
}

func source(id domain.TemplateID, ref string) domain.Template {
	return domain.Template{ID: id, TenantID: tenantA, RepoOwner: "acme", RepoName: "infra", SourceRef: ref, RootPath: "web"}
}

// @openspec ui/register-template#the-same-module-again
func TestRegisteringASourceAgainReturnsTheTemplateAlreadyRegistered(t *testing.T) {
	t.Parallel()
	// The source, not the minted id, is what makes two registrations one.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)

	again, err := f.store.CreateTemplate(t.Context(), source("tmpl-2", "main"))
	require.NoError(t, err)

	assert.Equal(t, domain.TemplateID("tmpl-1"), again.ID)
	assert.Equal(t, 1, f.count(`select count(*) from templates`))
}

// @openspec ui/register-template#another-branch-or-tag-of-it
func TestRegisteringAnotherRefOfARegisteredPathReturnsThatTemplate(t *testing.T) {
	t.Parallel()
	// A template is its repository and root path (#747): another ref of the
	// same path finds it, keeping the ref it follows.
	// main's first sync is still running, so main stays the template's ref.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStatePending)

	again, err := f.store.CreateTemplate(t.Context(), source("tmpl-2", "feat/x"))
	require.NoError(t, err)

	assert.Equal(t, domain.TemplateID("tmpl-1"), again.ID)
	assert.Equal(t, "main", again.SourceRef)
	assert.Equal(t, 1, f.count(`select count(*) from templates`))
}

// @openspec backend/templates/catalogue#another-branch-or-tag
// @openspec ui/register-template#another-branch-or-tag-of-it
func TestRegisteringAnotherRefOfATemplateWithALatestKeepsItsRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "main"))
	require.NoError(t, err)
	f.exec(`insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref,
			resolved_commit_sha, root_path, name, status)
		values ('rev-1', $1, 'tmpl-1', 'acme', 'infra', 'main', 'aaa', 'web', 'web', 'active')`, tenantA)
	f.exec(`update templates set latest_template_revision_id = 'rev-1' where id = 'tmpl-1'`)

	again, err := f.store.CreateTemplate(t.Context(), source("tmpl-2", "feat/x"))
	require.NoError(t, err)

	assert.Equal(t, "main", again.SourceRef)
}

func TestRegisteringAnotherRefOfATemplateThatNeverSyncedFollowsThatRef(t *testing.T) {
	t.Parallel()
	// A register on a mistyped ref whose sync failed: registering again with
	// the right ref is the retry the UI asks for, so it takes that ref.
	f := newFixture(t)
	_, err := f.store.CreateTemplate(t.Context(), source("tmpl-1", "mian"))
	require.NoError(t, err)
	f.sync("sync-1", "tmpl-1", "mian", domain.TemplateSyncStateFailed)

	again, err := f.store.CreateTemplate(t.Context(), source("tmpl-2", "main"))
	require.NoError(t, err)

	assert.Equal(t, domain.TemplateID("tmpl-1"), again.ID)
	assert.Equal(t, "main", again.SourceRef)
}

func credential(id domain.CredentialID, name string) domain.Credential {
	return domain.Credential{ID: id, TenantID: tenantA, StackID: "stack-1", Name: name, Ciphertext: "sealed", CreatedAt: time.Now()}
}

// @openspec ui/environment#a-name-that-is-taken
func TestAddingACredentialWithANameTheStackHasIsADuplicate(t *testing.T) {
	t.Parallel()
	f := installable(t)
	require.NoError(t, f.store.CreateCredential(t.Context(), credential("cred-1", "AWS_KEY")))

	err := f.store.CreateCredential(t.Context(), credential("cred-2", "AWS_KEY"))

	assert.ErrorIs(t, err, app.ErrDuplicateCredentialName)
}

// running arranges st-web with run-web running on it.
func running(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunRunning, revision: desiredRevision, config: desiredConfig, number: 1})
	return f
}

func TestARunInAFinalStatusWithoutACompletionTimeIsRefused(t *testing.T) {
	t.Parallel()
	f := running(t)

	_, err := f.pool.Exec(t.Context(), `update template_runs set status = 'completed' where id = $1`, webRun)

	requireRefused(t, err, "23514")
}

func TestARunStillInFlightWithACompletionTimeIsRefused(t *testing.T) {
	t.Parallel()
	f := running(t)

	_, err := f.pool.Exec(t.Context(), `update template_runs set completed_at = now() where id = $1`, webRun)

	requireRefused(t, err, "23514")
}

func TestARunWithoutACreationTimeIsRefused(t *testing.T) {
	t.Parallel()
	f := running(t)

	_, err := f.pool.Exec(t.Context(), `update template_runs set created_at = null where id = $1`, webRun)

	requireRefused(t, err, "23502")
}

func TestRecordingALogOfARunThatDoesNotExistIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	err := f.store.RecordTemplateRunLog(t.Context(), domain.TemplateRunLog{
		TenantID: tenantA, RunID: "run-gone", RunPhase: domain.RunPhasePlan, Seq: 1,
		Command: "plan", State: domain.TemplateRunLogLive,
	})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 0, f.count(`select count(*) from template_run_logs`))
}
