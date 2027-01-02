package postgres_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/queue"
)

// Every id below belongs to tenant A. Tenant B knows the ids (they show up in
// URLs and logs) and asks for them with its own tenant: it must neither read
// nor change any of them. Each write test also checks the row is unchanged,
// since a write that reported not found after writing would still leak.

const (
	tenantStack      domain.StackID      = "stack-1"
	tenantTemplate   domain.TemplateID   = "tmpl-1"
	tenantCredential domain.CredentialID = "cred-1"
)

// tenantARows arranges one of each of tenant A's main rows: a stack with a
// credential, a template with a revision, and st-web installed in the stack
// with a credential and a waiting AWS connection of its own and a run waiting
// for approval as its pending plan, with a log.
func tenantARows(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	f.exec(`insert into stacks (id, tenant_id, name, slug, created_by, created_at)
		values ($1, $2, 'web', 'web', 'user-1', now())`, tenantStack, tenantA)
	f.exec(`insert into scoped_credentials (id, tenant_id, stack_id, name, ciphertext, created_at)
		values ($1, $2, $3, 'AWS_KEY', 'sealed', now())`, tenantCredential, tenantA, tenantStack)
	f.exec(`insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path)
		values ($1, $2, 'acme', 'infra', 'main', 'web')`, tenantTemplate, tenantA)
	f.exec(`insert into template_revisions (id, tenant_id, template_id, repo_owner, repo_name, source_ref,
			resolved_commit_sha, root_path, name, status)
		values ($1, $2, $3, 'acme', 'infra', 'main', 'abc123', 'web', 'web', 'active')`, desiredRevision, tenantA, tenantTemplate)
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`insert into scoped_credentials (id, tenant_id, stack_template_id, name, ciphertext, created_at)
		values ('cred-2', $1, $2, 'TF_VAR_size', 'sealed', now())`, tenantA, webTemplate)
	f.exec(`insert into aws_connections (id, tenant_id, stack_template_id, account_id, cloudformation_stack,
			plan_role_name, apply_role_name, plan_policy_arns, apply_policy_arns, create_identity_provider,
			status, started_by, started_at)
		values ('conn-1', $1, $2, '111111111111', 'openplan-web-1a2b3c4d', 'openplan-web-1a2b3c4d-plan',
			'openplan-web-1a2b3c4d-apply', '{arn:aws:iam::aws:policy/ReadOnlyAccess}',
			'{arn:aws:iam::aws:policy/AdministratorAccess}', true, 'waiting', 'user-1', now())`, tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunWaitingApproval, revision: desiredRevision, config: desiredConfig, number: 1})
	// A failed destroy too, so the failed-destroys list has a row to leak.
	f.run(run{tenant: tenantA, id: "run-destroy-failed", stackTemplate: webTemplate, operation: domain.OperationDestroy,
		status: domain.TemplateRunFailed, revision: desiredRevision, config: desiredConfig, number: 0})
	f.execution(tenantA, webRun, domain.RunPhasePlan, domain.TemplateRunExecutionSucceeded)
	f.pendingPlan(webTemplate, webRun)
	f.exec(`insert into template_run_logs (tenant_id, run_id, run_phase, seq, command, state)
		values ($1, $2, 'plan', 1, 'plan', 'live')`, tenantA, webRun)
	return f
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotReadATenantsRow(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)
	reads := []struct {
		name string
		read func(context.Context, *postgres.Store) error
	}{
		{"stack", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetStack(ctx, tenantB, tenantStack)
			return err
		}},
		{"stack with its templates", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetStackWithTemplates(ctx, tenantB, tenantStack)
			return err
		}},
		{"stack template", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetStackTemplate(ctx, tenantB, webTemplate)
			return err
		}},
		{"template", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetTemplate(ctx, tenantB, tenantTemplate)
			return err
		}},
		{"template revision", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetTemplateRevision(ctx, tenantB, desiredRevision)
			return err
		}},
		{"template revision variables", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetTemplateRevisionVariables(ctx, tenantB, desiredRevision)
			return err
		}},
		{"run", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetTemplateRun(ctx, tenantB, webRun)
			return err
		}},
		{"run by number", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetTemplateRunByNumber(ctx, tenantB, webTemplate, 1)
			return err
		}},
		{"run in flight", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetTemplateRunInFlight(ctx, tenantB, webTemplate)
			return err
		}},
		{"run log", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.GetTemplateRunLog(ctx, tenantB, webRun, "plan-1")
			return err
		}},
		{"plan key", func(ctx context.Context, store *postgres.Store) error {
			_, err := store.PlanKey(ctx, tenantB, webRun)
			return err
		}},
	}
	for _, tc := range reads {
		t.Run(tc.name, func(t *testing.T) {
			assert.ErrorIs(t, tc.read(t.Context(), f.store), app.ErrNotFound)
		})
	}
}

// @openspec backend/auth/visibility#a-list
func TestAnotherTenantsListsHoldNoneOfATenantsRows(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)
	lists := []struct {
		name string
		list func(context.Context, *postgres.Store) (int, error)
	}{
		{"stacks", func(ctx context.Context, store *postgres.Store) (int, error) {
			stacks, err := store.ListStacks(ctx, tenantB, nil)
			return len(stacks), err
		}},
		{"stack page", func(ctx context.Context, store *postgres.Store) (int, error) {
			stacks, err := store.ListStacksPage(ctx, tenantB, nil, nil, 10, nil)
			return len(stacks), err
		}},
		{"stack templates", func(ctx context.Context, store *postgres.Store) (int, error) {
			stackTemplates, err := store.ListTenantStackTemplates(ctx, tenantB)
			return len(stackTemplates), err
		}},
		{"stack page's templates", func(ctx context.Context, store *postgres.Store) (int, error) {
			stackTemplates, err := store.ListStackTemplatesOn(ctx, tenantB, []domain.StackID{tenantStack})
			return len(stackTemplates), err
		}},
		{"stack page's latest runs", func(ctx context.Context, store *postgres.Store) (int, error) {
			runs, err := store.ListLatestTemplateRunsOn(ctx, tenantB, []domain.StackID{tenantStack})
			return len(runs), err
		}},
		{"stack credentials", func(ctx context.Context, store *postgres.Store) (int, error) {
			credentials, err := store.ListCredentials(ctx, tenantB, domain.CredentialScopeStack, string(tenantStack))
			return len(credentials), err
		}},
		{"template credentials", func(ctx context.Context, store *postgres.Store) (int, error) {
			credentials, err := store.ListStackTemplateCredentials(ctx, tenantB, tenantStack)
			return len(credentials), err
		}},
		{"template aws connections", func(ctx context.Context, store *postgres.Store) (int, error) {
			connections, err := store.ListStackTemplateAWSConnections(ctx, tenantB, tenantStack)
			return len(connections), err
		}},
		{"runtime credentials", func(ctx context.Context, store *postgres.Store) (int, error) {
			credentials, err := store.ListCredentialsForStackTemplate(ctx, tenantB, webTemplate)
			return len(credentials), err
		}},
		{"templates", func(ctx context.Context, store *postgres.Store) (int, error) {
			templates, err := store.ListTemplatesPage(ctx, tenantB, nil, 10)
			return len(templates), err
		}},
		{"template revisions", func(ctx context.Context, store *postgres.Store) (int, error) {
			revisions, err := store.ListTemplateRevisionsByID(ctx, tenantB, []domain.TemplateRevisionID{desiredRevision})
			return len(revisions), err
		}},
		{"template revisions page", func(ctx context.Context, store *postgres.Store) (int, error) {
			revisions, err := store.ListTemplateRevisionsBySourcePage(ctx, tenantB, tenantTemplate, nil, 10)
			return len(revisions), err
		}},
		{"failed destroys", func(ctx context.Context, store *postgres.Store) (int, error) {
			runs, err := store.ListLatestFailedDestroys(ctx, tenantB, []domain.StackTemplateID{webTemplate})
			return len(runs), err
		}},
		{"runs page", func(ctx context.Context, store *postgres.Store) (int, error) {
			runs, err := store.ListTemplateRunsPage(ctx, tenantB, webTemplate, 0, 10)
			return len(runs), err
		}},
		{"run logs", func(ctx context.Context, store *postgres.Store) (int, error) {
			logs, err := store.ListTemplateRunLogs(ctx, tenantB, webRun)
			return len(logs), err
		}},
		{"runs waiting for approval", func(ctx context.Context, store *postgres.Store) (int, error) {
			runs, err := store.ListTemplateRunsByStatus(ctx, tenantB, domain.TemplateRunWaitingApproval)
			return len(runs), err
		}},
		{"latest runs", func(ctx context.Context, store *postgres.Store) (int, error) {
			runs, err := store.ListLatestTemplateRuns(ctx, tenantB)
			return len(runs), err
		}},
	}
	for _, tc := range lists {
		t.Run(tc.name, func(t *testing.T) {
			n, err := tc.list(t.Context(), f.store)
			require.NoError(t, err)
			assert.Zero(t, n)
		})
	}
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotChangeATenantsStackTemplateConfig(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	_, err := f.store.UpdateStackTemplateConfig(t.Context(), tenantB, webTemplate, json.RawMessage(`{"size": "xl"}`))

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from stack_templates where id = $1 and desired_config_json = $2::jsonb`, webTemplate, desiredConfig))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotChangeATenantsStackTemplateRevision(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	_, err := f.store.UpdateStackTemplateDesiredRevision(t.Context(), tenantB, webTemplate, olderRevision, json.RawMessage(olderConfig))

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from stack_templates where id = $1 and desired_template_revision_id = $2`, webTemplate, desiredRevision))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotDeleteATenantsCredential(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	err := f.store.DeleteCredential(t.Context(), tenantB, tenantCredential)

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from scoped_credentials where id = $1`, tenantCredential))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotDeleteATenantsTemplate(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	err := f.store.DeleteTemplate(t.Context(), tenantB, tenantTemplate)

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from templates where id = $1`, tenantTemplate))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotMoveATenantsTemplateToAnotherRef(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	_, err := f.store.ChangeTemplateRef(t.Context(), tenantB, tenantTemplate, "release")

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from templates where id = $1 and source_ref = 'main'`, tenantTemplate))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotInstallIntoATenantsStack(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	err := f.store.CreateStackTemplate(t.Context(), domain.StackTemplate{
		ID: "st-intruder", TenantID: tenantB, StackID: tenantStack, TemplateID: tenantTemplate,
		WorkspaceName: "default", Lifecycle: domain.StackTemplateActive,
	})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 0, f.count(`select count(*) from stack_templates where id = 'st-intruder'`))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotApproveATenantsRun(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	err := f.store.ApproveTemplateRun(t.Context(), domain.TemplateRunApproval{
		RunID: webRun, TenantID: tenantB, ApprovedBy: "intruder", ApprovedAt: time.Now(),
	})

	require.ErrorIs(t, err, app.ErrRunNotApprovable)
	assert.Equal(t, "waiting_approval", f.runStatus(webRun))
	assert.Equal(t, 0, f.count(`select count(*) from template_run_approvals`))
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotDiscardATenantsPlan(t *testing.T) {
	t.Parallel()
	f := tenantARows(t)

	var discarded bool
	err := f.store.InTx(t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		var err error
		discarded, err = repo.DiscardTemplateRun(ctx, domain.TemplateRunDiscard{RunID: webRun, TenantID: tenantB, RequestedBy: "intruder"})
		return err
	})
	require.NoError(t, err)

	assert.False(t, discarded)
	assert.Equal(t, "waiting_approval", f.runStatus(webRun))
	assert.Equal(t, string(webRun), f.snapshots(webTemplate).pendingRunID)
}

// @openspec backend/auth/visibility#something-of-another-tenants
func TestAnotherTenantCannotEndATenantsRun(t *testing.T) {
	t.Parallel()
	// st-web's apply is running and still its pending plan.
	f := awaitingApply(t)

	var ended bool
	err := f.store.InTx(t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		var err error
		ended, err = repo.EndTemplateRun(ctx, domain.TemplateRunEnd{
			RunID: webRun, TenantID: tenantB, EndedBy: "intruder", Summary: "ended", WorkflowID: "workflow-apply",
		})
		return err
	})
	require.NoError(t, err)

	assert.False(t, ended)
	assert.Equal(t, "running", f.runStatus(webRun))
	assert.Equal(t, string(webRun), f.snapshots(webTemplate).pendingRunID)
}

func TestAnotherTenantCannotClaimATenantsApprovedRun(t *testing.T) {
	t.Parallel()
	f := runIn(t, domain.TemplateRunApproved)

	claimed, err := f.store.BeginTemplateApply(t.Context(), tenantB, webRun, false, "workflow-apply")
	require.NoError(t, err)

	assert.False(t, claimed)
	assert.Equal(t, "approved", f.runStatus(webRun))
	assert.Equal(t, 0, f.count(`select count(*) from template_run_workflow_executions where phase = 'apply'`))
}

func TestAnotherTenantCannotRecordATenantsPlan(t *testing.T) {
	t.Parallel()
	f := planning(t, domain.OperationApply, desiredRevision, desiredConfig)

	_, err := f.store.FinishTemplatePlan(t.Context(), domain.FinishPlanActivityInput{
		TenantID: tenantB, RunID: webRun, StackTemplateID: webTemplate,
		Operation: domain.OperationApply, HasChanges: true,
	}, nil)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, "running", f.runStatus(webRun))
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}

func TestAnotherTenantCannotRecordATenantsApply(t *testing.T) {
	t.Parallel()
	f := applying(t, desiredRevision, desiredConfig)

	err := appliedEvent(f, tenantB, domain.OperationApply)

	require.ErrorIs(t, err, postgres.ErrNotFound)
	assert.Equal(t, snapshots{}, f.snapshots(webTemplate))
}
