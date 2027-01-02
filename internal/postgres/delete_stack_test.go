package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/queue"
)

// Deleting a stack must wait until openplan has destroyed what it applied,
// must leave no secret behind, and must keep the history. Every scenario is about
// stack-1, which is where the fixture installs st-web and st-api.

var deletedAt = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

func deleteOf(tenant domain.TenantID) domain.StackDelete {
	return domain.StackDelete{TenantID: tenant, StackID: "stack-1", DeletedBy: "deleter", DeletedAt: deletedAt}
}

// deleteStack deletes tenant A's stack-1 on store, in a transaction of its own.
func deleteStack(ctx context.Context, store *postgres.Store) error {
	return store.InTx(ctx, func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		return repo.DeleteStack(ctx, deleteOf(tenantA))
	})
}

func (f fixture) deleteStack() error {
	f.t.Helper()
	return deleteStack(f.t.Context(), f.store)
}

// blockers is what a refused delete says is in the way.
func blockers(t *testing.T, err error) []domain.StackBlocker {
	t.Helper()
	inUse, ok := errors.AsType[*app.StackInUseError](err)
	require.True(t, ok, "want a StackInUseError, got %v", err)
	return inUse.Blockers
}

// ranOn arranges run #1 of operation on st-web in status, whose workflow
// executions took the steps named, by phase. A phase that failed before its
// first step has none.
func (f fixture) ranOn(operation domain.OperationType, status domain.TemplateRunStatus, steps map[domain.RunPhase][]domain.TemplateRunStep) {
	f.t.Helper()
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: operation,
		status: status, revision: desiredRevision, config: desiredConfig, number: 1})
	for phase, taken := range steps {
		f.execution(tenantA, webRun, phase, domain.TemplateRunExecutionFailed)
		for _, step := range taken {
			f.exec(`
				insert into template_run_step_executions (workflow_execution_id, run_id, tenant_id, step, status, started_at, finished_at)
				select id, run_id, tenant_id, $3, 'failed', now(), now()
				from template_run_workflow_executions
				where run_id = $1 and phase = $2
			`, webRun, phase, step)
		}
	}
}

func TestADeletedStackIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	require.NoError(t, f.deleteStack())

	_, err := f.store.GetStack(t.Context(), tenantA, "stack-1")
	assert.ErrorIs(t, err, app.ErrNotFound)
	_, err = f.store.GetStackWithTemplates(t.Context(), tenantA, "stack-1")
	assert.ErrorIs(t, err, app.ErrNotFound)
}

// @openspec backend/stacks/deleting#the-list-of-stacks
func TestADeletedStackIsInNoList(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	require.NoError(t, f.deleteStack())

	all, err := f.store.ListStacks(t.Context(), tenantA, nil)
	require.NoError(t, err)
	assert.Empty(t, all)
	found, err := f.store.ListStacksPage(t.Context(), tenantA, nil, nil, 10, []string{"web"})
	require.NoError(t, err)
	assert.Empty(t, found)
	installs, err := f.store.ListTenantStackTemplates(t.Context(), tenantA)
	require.NoError(t, err)
	assert.Empty(t, installs)
}

func TestADeletedStacksRowSaysWhoDeletedItAndWhen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	require.NoError(t, f.deleteStack())

	assert.Equal(t, 1, f.count(`select count(*) from stacks where id = 'stack-1' and deleted_by = 'deleter' and deleted_at = $1`, deletedAt))
}

// @openspec backend/stacks/deleting#its-runs-and-their-logs
func TestDeletingAStackKeepsWhatItsRunsDid(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = $1`, webTemplate)
	f.ranOn(domain.OperationDestroy, domain.TemplateRunCompleted, map[domain.RunPhase][]domain.TemplateRunStep{
		domain.RunPhaseApply: {domain.TemplateRunStepApplying},
	})
	require.NoError(t, f.store.RecordTemplateRunLog(t.Context(), domain.TemplateRunLog{
		TenantID: tenantA, RunID: webRun, RunPhase: domain.RunPhaseApply, Seq: 1, Command: "apply", State: domain.TemplateRunLogLive,
	}))

	require.NoError(t, f.deleteStack())

	assert.Equal(t, 1, f.count(`
		select count(*)
		from stacks s
		join stack_templates st on st.stack_id = s.id
		join template_runs r on r.stack_template_id = st.id
		join template_run_step_executions step on step.run_id = r.id
		join template_run_logs log on log.run_id = r.id
		where s.id = 'stack-1' and r.id = $1`, webRun))
}

// @openspec backend/stacks/deleting#secrets-and-aws-connections
func TestDeletingAStackErasesItsSecretsAndItsInstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.stackTemplate(tenantA, "st-api")
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = 'st-api'`)
	require.NoError(t, f.store.CreateCredential(t.Context(), credential("cred-stack", "AWS_SECRET_ACCESS_KEY")))
	f.templateCredential("cred-web", webTemplate, "TF_VAR_password", 0)
	f.templateCredential("cred-api", "st-api", "TF_VAR_password", 0)

	require.NoError(t, f.deleteStack())

	assert.Equal(t, 0, f.count(`select count(*) from scoped_credentials`))
}

// @openspec backend/stacks/deleting#secrets-and-aws-connections
func TestDeletingAStackErasesItsAWSConnectionsAndItsInstalls(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	_, err := f.store.PutWaitingAWSConnection(t.Context(), stackConnection("conn-stack", "111111111111"))
	require.NoError(t, err)
	_, err = f.store.PutWaitingAWSConnection(t.Context(), templateConnection("conn-web", webTemplate, "111111111111"))
	require.NoError(t, err)

	require.NoError(t, f.deleteStack())

	assert.Equal(t, 0, f.connections())
}

// @openspec backend/stacks/deleting#another-stacks
func TestDeletingAStackLeavesAnotherStacksSecretsAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.installInAnotherStack("st-api")
	f.templateCredential("cred-api", "st-api", "TF_VAR_password", 0)

	require.NoError(t, f.deleteStack())

	assert.Equal(t, 1, f.count(`select count(*) from scoped_credentials where id = 'cred-api'`))
	assert.Equal(t, 1, f.count(`select count(*) from stack_templates where id = 'st-api' and lifecycle = 'active'`))
}

func TestANewStackCanTakeADeletedOnesSlug(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, f.store.CreateStack(t.Context(), stack(tenantA, "stack-1", "web")))
	require.NoError(t, f.deleteStack())

	err := f.store.CreateStack(t.Context(), stack(tenantA, "stack-2", "web"))

	assert.NoError(t, err)
}

func TestTwoDeletedStacksMayHaveHadOneSlug(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	require.NoError(t, f.store.CreateStack(t.Context(), stack(tenantA, "stack-2", "web")))
	f.exec(`update stacks set deleted_at = now(), deleted_by = 'user-1' where id = 'stack-2'`)
	require.NoError(t, f.store.CreateStack(t.Context(), stack(tenantA, "stack-1", "web")))

	assert.NoError(t, f.deleteStack())
}

// @openspec backend/templates/catalogue#its-stack-was-deleted
func TestATemplateOnlyADeletedStackHadInstalledCanBeDeleted(t *testing.T) {
	t.Parallel()
	// st-web was never applied, so it goes with its stack. If it kept hold of
	// its template, the template would be in use by a stack nobody can open.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	require.NoError(t, f.deleteStack())

	err := f.store.DeleteTemplate(t.Context(), tenantA, "tmpl-1")

	assert.NoError(t, err)
}

// @openspec backend/stacks/deleting#a-template-that-was-never-applied
func TestAnInstallNothingWasEverAppliedOnIsNotInTheWay(t *testing.T) {
	t.Parallel()
	cases := map[string]func(fixture){
		"never run": func(fixture) {},
		"only planned": func(f fixture) {
			f.ranOn(domain.OperationPlan, domain.TemplateRunCompleted, map[domain.RunPhase][]domain.TemplateRunStep{
				domain.RunPhasePlan: {domain.TemplateRunStepInitializing, domain.TemplateRunStepPlanning},
			})
		},
		"its plan was discarded": func(f fixture) {
			f.ranOn(domain.OperationApply, domain.TemplateRunCanceled, map[domain.RunPhase][]domain.TemplateRunStep{
				domain.RunPhasePlan: {domain.TemplateRunStepPlanning, domain.TemplateRunStepSavingPlan},
			})
		},
		"its apply failed before applying": func(f fixture) {
			f.ranOn(domain.OperationApply, domain.TemplateRunFailed, map[domain.RunPhase][]domain.TemplateRunStep{
				domain.RunPhaseApply: {domain.TemplateRunStepInitializing},
			})
		},
	}
	for name, arrange := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			arrange(f)

			assert.NoError(t, f.deleteStack())
		})
	}
}

// @openspec backend/stacks/deleting#a-template-that-was-applied
// @openspec backend/stacks/deleting#an-apply-with-no-record-of-how-far-it-got
// @openspec ui/stack-settings#a-template-in-the-way
func TestAnInstallThatMayHaveSomethingRunningIsInTheWay(t *testing.T) {
	t.Parallel()
	applied := map[domain.RunPhase][]domain.TemplateRunStep{domain.RunPhaseApply: {domain.TemplateRunStepApplying}}
	cases := map[string]struct {
		arrange func(fixture)
		want    domain.StackBlockReason
	}{
		// Its last apply is a plan that found nothing to change, so no apply
		// of openplan's put up what is there, but it is there.
		"applied": {want: domain.StackBlockedByInfrastructure, arrange: func(f fixture) {
			f.ranOn(domain.OperationPlan, domain.TemplateRunCompleted, map[domain.RunPhase][]domain.TemplateRunStep{
				domain.RunPhasePlan: {domain.TemplateRunStepPlanning},
			})
			f.exec(`update stack_templates set last_applied_run_id = $2, last_applied_at = now() where id = $1`, webTemplate, webRun)
		}},
		// It has no last apply, so it reads as never applied everywhere else.
		"its first apply failed part way": {want: domain.StackBlockedByInfrastructure, arrange: func(f fixture) {
			f.ranOn(domain.OperationApply, domain.TemplateRunFailed, applied)
		}},
		// From before runs recorded their executions and steps.
		"nothing says what its run did": {want: domain.StackBlockedByInfrastructure, arrange: func(f fixture) {
			f.ranOn(domain.OperationApply, domain.TemplateRunFailed, nil)
		}},
		// The same, ended since: ending a run records an execution, not steps.
		"nothing says what its run did before it was ended": {want: domain.StackBlockedByInfrastructure, arrange: func(f fixture) {
			f.ranOn(domain.OperationApply, domain.TemplateRunFailed, map[domain.RunPhase][]domain.TemplateRunStep{domain.RunPhaseApply: {}})
		}},
		"its destroy failed": {want: domain.StackBlockedByFailedDestroy, arrange: func(f fixture) {
			f.ranOn(domain.OperationDestroy, domain.TemplateRunFailed, applied)
			f.exec(`update stack_templates set lifecycle = 'failed' where id = $1`, webTemplate)
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			tc.arrange(f)

			err := f.deleteStack()

			assert.Equal(t, []domain.StackBlocker{{StackTemplateID: webTemplate, Key: "st-web", Reason: tc.want}}, blockers(t, err))
		})
	}
}

// @openspec backend/stacks/deleting#a-template-that-was-applied
// @openspec backend/stacks/deleting#a-template-that-was-destroyed
func TestAStackWhoseAppliedTemplateWasDestroyedCanBeDeleted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.ranOn(domain.OperationApply, domain.TemplateRunCompleted, map[domain.RunPhase][]domain.TemplateRunStep{
		domain.RunPhaseApply: {domain.TemplateRunStepApplying},
	})
	f.exec(`update stack_templates set last_applied_run_id = $2, last_applied_at = now() where id = $1`, webTemplate, webRun)
	require.ErrorIs(t, f.deleteStack(), app.ErrStackInUse)
	f.run(run{tenant: tenantA, id: "run-destroy", stackTemplate: webTemplate, operation: domain.OperationDestroy,
		status: domain.TemplateRunRunning, revision: desiredRevision, config: desiredConfig, number: 2})
	f.execution(tenantA, "run-destroy", domain.RunPhaseApply, domain.TemplateRunExecutionRunning)
	for _, event := range []domain.TemplateRunEvent{domain.TemplateRunDestroying, domain.TemplateRunDestroyed} {
		require.NoError(t, f.store.RecordTemplateRunEvent(t.Context(), domain.TemplateRunEventActivityInput{
			TenantID: tenantA, RunID: "run-destroy", StackTemplateID: webTemplate, Operation: domain.OperationDestroy, Event: event,
		}))
	}
	require.NoError(t, f.store.RecordTemplateRunStatus(t.Context(), domain.TemplateRunStatusActivityInput{
		TenantID: tenantA, RunID: "run-destroy", StackTemplateID: webTemplate, Operation: domain.OperationDestroy,
		Status: domain.TemplateRunCompleted, Phase: domain.RunPhaseApply, WorkflowID: "workflow-apply",
	}))

	assert.NoError(t, f.deleteStack())
}

// @openspec backend/stacks/deleting#a-destroy-with-nothing-to-remove
func TestADestroyThatFoundNothingToRemoveCountsAsDestroyed(t *testing.T) {
	t.Parallel()
	// The template may have lost its state (#573), so what the apply made can
	// still be up. That risk is accepted (docs/operations.md, "What a delete
	// can leave running"); a destroy that removed nothing is also what an
	// install someone already cleaned up by hand needs.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.ranOn(domain.OperationApply, domain.TemplateRunCompleted, map[domain.RunPhase][]domain.TemplateRunStep{
		domain.RunPhaseApply: {domain.TemplateRunStepApplying},
	})
	f.exec(`update stack_templates set last_applied_run_id = $2, last_applied_at = now() where id = $1`, webTemplate, webRun)
	f.run(run{tenant: tenantA, id: "run-destroy", stackTemplate: webTemplate, operation: domain.OperationDestroy,
		status: domain.TemplateRunRunning, revision: desiredRevision, config: desiredConfig, number: 2})
	f.execution(tenantA, "run-destroy", domain.RunPhasePlan, domain.TemplateRunExecutionRunning)
	outcome, err := f.store.FinishTemplatePlan(t.Context(), domain.FinishPlanActivityInput{
		TenantID: tenantA, RunID: "run-destroy", StackTemplateID: webTemplate, Operation: domain.OperationDestroy, HasChanges: false,
	}, nil)
	require.NoError(t, err)
	require.Equal(t, domain.PlanOutcomeNoChanges, outcome)
	require.NoError(t, f.store.RecordTemplateRunEvent(t.Context(), domain.TemplateRunEventActivityInput{
		TenantID: tenantA, RunID: "run-destroy", StackTemplateID: webTemplate, Operation: domain.OperationDestroy, Event: domain.TemplateRunDestroyed,
	}))
	require.NoError(t, f.store.RecordTemplateRunStatus(t.Context(), domain.TemplateRunStatusActivityInput{
		TenantID: tenantA, RunID: "run-destroy", StackTemplateID: webTemplate, Operation: domain.OperationDestroy,
		Status: domain.TemplateRunCompleted, Phase: domain.RunPhasePlan, WorkflowID: "workflow-plan",
	}))

	assert.NoError(t, f.deleteStack())
}

// @openspec backend/stacks/deleting#an-unfinished-run
// @openspec ui/stack-settings#a-template-in-the-way
func TestAnUnfinishedRunIsInTheWay(t *testing.T) {
	t.Parallel()
	for _, status := range []domain.TemplateRunStatus{
		domain.TemplateRunQueued, domain.TemplateRunRunning, domain.TemplateRunWaitingApproval, domain.TemplateRunApproved,
	} {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			f.ranOn(domain.OperationPlan, status, nil)

			err := f.deleteStack()

			assert.Equal(t, []domain.StackBlocker{{
				StackTemplateID: webTemplate, Key: "st-web", Reason: domain.StackBlockedByRun, RunNumber: 1, RunStatus: status,
			}}, blockers(t, err))
		})
	}
}

// @openspec backend/stacks/deleting#what-is-in-the-way
// @openspec ui/stack-settings#several-templates-in-the-way
func TestARefusedDeleteNamesEveryInstallInTheWayByKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, id := range []domain.StackTemplateID{webTemplate, "st-api", "st-done", "st-new"} {
		f.stackTemplate(tenantA, id)
	}
	f.exec(`update stack_templates set lifecycle = 'failed' where id in ('st-web', 'st-api')`)
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = 'st-done'`)

	err := f.deleteStack()

	assert.Equal(t, []domain.StackBlocker{
		{StackTemplateID: "st-api", Key: "st-api", Reason: domain.StackBlockedByFailedDestroy},
		{StackTemplateID: webTemplate, Key: "st-web", Reason: domain.StackBlockedByFailedDestroy},
	}, blockers(t, err))
}

// @openspec backend/stacks/deleting#a-template-that-was-applied
// @openspec ui/stack-settings#a-template-in-the-way
func TestARefusedDeleteLeavesTheStackAsItWas(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.stackTemplate(tenantA, "st-api")
	f.exec(`update stack_templates set lifecycle = 'failed' where id = 'st-api'`)
	f.templateCredential("cred-web", webTemplate, "TF_VAR_password", 0)

	require.ErrorIs(t, f.deleteStack(), app.ErrStackInUse)

	assert.Equal(t, 1, f.count(`select count(*) from stacks where deleted_at is null`))
	assert.Equal(t, 1, f.count(`select count(*) from scoped_credentials`))
	assert.Equal(t, domain.StackTemplateActive, f.seen(tenantA, webTemplate).Lifecycle)
}

func TestDeletingAnotherTenantsStackIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)

	err := f.store.InTx(t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		return repo.DeleteStack(ctx, deleteOf(tenantB))
	})

	require.ErrorIs(t, err, app.ErrNotFound)
	assert.Equal(t, 1, f.count(`select count(*) from stacks where deleted_at is null`))
}

// The races. One side's transaction is held open at its last step while the
// other, on connections of its own, runs into its lock.

// holdOpen runs write in a transaction on f's store and returns once write has
// returned, with the commit, which reports what the unit of work did.
func (f fixture) holdOpen(write func(context.Context, app.TxRepo) error) (commit func() error) {
	f.t.Helper()
	written, release := make(chan struct{}), make(chan struct{})
	var err error
	var wg sync.WaitGroup
	wg.Go(func() {
		err = f.store.InTx(f.t.Context(), func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
			if err := write(ctx, repo); err != nil {
				close(written)
				return err
			}
			close(written)
			<-release
			return nil
		})
	})
	let := sync.OnceFunc(func() { close(release) })
	// A failed wait must not leave the transaction holding the schema.
	f.t.Cleanup(func() { let(); wg.Wait() })
	<-written
	return func() error {
		let()
		wg.Wait()
		return err
	}
}

// @openspec backend/stacks/deleting#a-change-at-the-same-moment
func TestNothingChangesInAStackBeingDeleted(t *testing.T) {
	t.Parallel()
	writes := map[string]func(context.Context, *postgres.Store) error{
		"an edit of an install's config": func(ctx context.Context, store *postgres.Store) error {
			_, err := store.UpdateStackTemplateConfig(ctx, tenantA, webTemplate, []byte(`{"size": "xl"}`))
			return err
		},
		"a change of an install's revision": func(ctx context.Context, store *postgres.Store) error {
			_, err := store.UpdateStackTemplateDesiredRevision(ctx, tenantA, webTemplate, olderRevision, []byte(olderConfig))
			return err
		},
		"an install": func(ctx context.Context, store *postgres.Store) error {
			return store.CreateStackTemplate(ctx, install("st-new", "new"))
		},
		"a run": func(ctx context.Context, store *postgres.Store) error {
			_, err := store.CreateTemplateRun(ctx, queuedRun("run-new"))
			return err
		},
		"the stack's secret": func(ctx context.Context, store *postgres.Store) error {
			return store.CreateCredential(ctx, credential("cred-new", "TOKEN"))
		},
		"an install's secret": func(ctx context.Context, store *postgres.Store) error {
			secret := credential("cred-new", "TOKEN")
			secret.StackID, secret.StackTemplateID = "", webTemplate
			return store.CreateCredential(ctx, secret)
		},
		"the stack's aws connection": func(ctx context.Context, store *postgres.Store) error {
			_, err := store.PutWaitingAWSConnection(ctx, stackConnection("conn-new", "111111111111"))
			return err
		},
		"an install's aws connection": func(ctx context.Context, store *postgres.Store) error {
			_, err := store.PutWaitingAWSConnection(ctx, templateConnection("conn-new", webTemplate, "111111111111"))
			return err
		},
		"a role": func(ctx context.Context, store *postgres.Store) error {
			return store.InTx(ctx, func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
				return repo.HoldStack(ctx, tenantA, "stack-1")
			})
		},
		"a second delete": deleteStack,
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			commit := f.holdOpen(func(ctx context.Context, repo app.TxRepo) error { return repo.DeleteStack(ctx, deleteOf(tenantA)) })
			outcome := f.racing(write)

			require.NoError(t, commit())

			require.ErrorIs(t, outcome(), app.ErrNotFound)
			assert.Equal(t, 1, f.count(`select count(*) from stack_templates where desired_config_json = $1::jsonb`, desiredConfig))
			assert.Equal(t, 0, f.count(`select count(*) from template_runs`))
			assert.Equal(t, 0, f.count(`select count(*) from scoped_credentials`))
			assert.Equal(t, 0, f.connections())
		})
	}
}

// @openspec backend/stacks/deleting#a-change-at-the-same-moment
func TestADeleteWaitsForARunBeingStartedAndIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	commit := f.holdOpen(func(ctx context.Context, repo app.TxRepo) error {
		_, err := repo.CreateTemplateRun(ctx, queuedRun("run-new"))
		return err
	})
	outcome := f.racing(deleteStack)

	require.NoError(t, commit())

	assert.Equal(t, []domain.StackBlocker{{
		StackTemplateID: webTemplate, Key: "st-web", Reason: domain.StackBlockedByRun, RunNumber: 1, RunStatus: domain.TemplateRunQueued,
	}}, blockers(t, outcome()))
}

// @openspec backend/stacks/deleting#a-change-at-the-same-moment
func TestADeleteWaitsForASecretBeingAddedAndErasesIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	// The store commits a credential by itself, so the insert is held open
	// with the same lock it takes.
	tx := f.begin()
	f.execIn(tx, `select 1 from stacks where id = 'stack-1' for key share`)
	f.execIn(tx, `insert into scoped_credentials (id, tenant_id, stack_id, name, ciphertext, created_at)
		values ('cred-new', $1, 'stack-1', 'TOKEN', 'sealed', now())`, tenantA)
	outcome := f.racing(deleteStack)

	require.NoError(t, tx.Commit(t.Context()))

	require.NoError(t, outcome())
	assert.Equal(t, 0, f.count(`select count(*) from scoped_credentials`))
}
