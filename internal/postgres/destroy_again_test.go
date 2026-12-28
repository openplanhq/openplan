package postgres_test

import (
	"context"
	"testing"

	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authentication"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
	"github.com/vishu42/openplan/internal/queue"
)

// A destroy that fails after it began destroying leaves its stack template
// failed, with whatever it didn't reach still up (#576). These drive the
// destroy that follows from start to end: the app service over this store
// starts it and approves its plan, and each test makes the workflow's writes
// as its activities make them. The gate that lets it start is the app's and
// the lifecycle it moves is the store's, so only the two together show that
// the template comes down, and that until it does it stays failed: destroyable
// again, and runnable no other way.
//
// Every scenario starts from st-web, failed by its first destroy, run #1.

// destroyer can operate st-web's stack and approve its plans.
const destroyer = "dana"

type destroyAgain struct {
	fixture
	service *app.Service
}

// afterFailedDestroy arranges st-web as its first destroy left it, and a
// service over the store for destroyer to destroy it again with.
func afterFailedDestroy(t *testing.T) destroyAgain {
	t.Helper()
	pool := postgrestest.MigratedPool(t)
	specs, err := queue.NewSpecRegistry(app.QueueSpecs()...)
	require.NoError(t, err)
	store := postgres.NewStore(pool, postgres.WithQueueSpecs(specs))
	f := fixture{t: t, pool: pool, store: store}
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`update stack_templates set lifecycle = $2 where id = $1`, webTemplate, domain.StackTemplateFailed)
	f.run(run{tenant: tenantA, id: "run-first", stackTemplate: webTemplate, operation: domain.OperationDestroy,
		status: domain.TemplateRunFailed, revision: desiredRevision, config: desiredConfig, number: 1})

	// OpenFGA's tables are not in the test's schema (see unitofwork_test.go),
	// so the engine runs over its in-memory store; no step here writes a tuple.
	auth, err := authorization.NewWithDatastore(t.Context(), memory.New(), "openplan")
	require.NoError(t, err)
	t.Cleanup(auth.Close)
	subject, err := authorization.SubjectFromOIDCSub(destroyer)
	require.NoError(t, err)
	stack, err := authorization.ObjectFromID(authorization.TypeStack, "stack-1")
	require.NoError(t, err)
	grant, err := authorization.NewGrant(subject, stack, authorization.RelationApprover)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(t.Context(), grant))

	service := app.NewService(app.Service{
		Authorization:            auth,
		Work:                     store,
		Stacks:                   store,
		StackOverview:            store,
		StackTemplates:           store,
		TemplateRuns:             store,
		TemplateRevisionMetadata: store,
		TemplateRevisions:        store,
		Audit:                    store,
		Users:                    store,
	})
	return destroyAgain{fixture: f, service: service}
}

func (d destroyAgain) as() context.Context {
	return authentication.ContextWithPrincipal(d.t.Context(), authentication.Principal{Subject: destroyer})
}

func (d destroyAgain) start(operation domain.OperationType) (domain.TemplateRun, error) {
	return d.service.StartTemplateRun(d.as(), app.StartTemplateRunCommand{TenantID: tenantA, StackTemplateID: webTemplate, Operation: operation})
}

// planned starts a destroy and plans it as the plan workflow does: to a plan
// with something left to destroy, which waits for approval, or to one with
// nothing left.
func (d destroyAgain) planned(somethingLeft bool) domain.TemplateRunID {
	d.t.Helper()
	started, err := d.start(domain.OperationDestroy)
	require.NoError(d.t, err)
	d.status(started.ID, domain.TemplateRunRunning, domain.RunPhasePlan)
	_, err = d.store.FinishTemplatePlan(d.t.Context(), domain.FinishPlanActivityInput{
		TenantID: tenantA, RunID: started.ID, StackTemplateID: webTemplate, Operation: domain.OperationDestroy,
		HasChanges: somethingLeft, Summary: domain.PlanSummary{Destroy: 2},
	}, nil)
	require.NoError(d.t, err)
	return started.ID
}

// destroying plans a destroy with something left, approves the plan, and
// begins destroying as the apply workflow does.
func (d destroyAgain) destroying() domain.TemplateRunID {
	d.t.Helper()
	runID := d.planned(true)
	_, err := d.service.ApproveRun(d.as(), app.ApproveRunCommand{TenantID: tenantA, RunID: runID})
	require.NoError(d.t, err)
	claimed, err := d.store.BeginTemplateApply(d.t.Context(), tenantA, runID, false, "workflow-apply")
	require.NoError(d.t, err)
	require.True(d.t, claimed)
	d.event(runID, domain.TemplateRunDestroying)
	return runID
}

func (d destroyAgain) event(runID domain.TemplateRunID, event domain.TemplateRunEvent) {
	d.t.Helper()
	require.NoError(d.t, d.store.RecordTemplateRunEvent(d.t.Context(), domain.TemplateRunEventActivityInput{
		RunID: runID, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationDestroy, Event: event,
	}))
}

func (d destroyAgain) status(runID domain.TemplateRunID, status domain.TemplateRunStatus, phase domain.RunPhase) {
	d.t.Helper()
	require.NoError(d.t, d.store.RecordTemplateRunStatus(d.t.Context(), domain.TemplateRunStatusActivityInput{
		RunID: runID, TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationDestroy,
		Status: status, Phase: phase, WorkflowID: "workflow-" + string(phase),
	}))
}

// templateID is the template st-web is installed from, "" once it let go.
func (d destroyAgain) templateID() string {
	d.t.Helper()
	var id string
	require.NoError(d.t, d.pool.QueryRow(d.t.Context(),
		`select coalesce(template_id, '') from stack_templates where id = $1`, webTemplate).Scan(&id))
	return id
}

// @openspec ui/registered-template#every-stack-destroyed-it
func TestASecondDestroyThatSucceedsLeavesItsStackTemplateAsAFirstDestroyDoes(t *testing.T) {
	t.Parallel()
	// Destroyed, and let go of its template so the template can be deleted.
	d := afterFailedDestroy(t)
	runID := d.destroying()

	d.event(runID, domain.TemplateRunDestroyed)
	d.status(runID, domain.TemplateRunCompleted, domain.RunPhaseApply)

	assert.Equal(t, "destroyed", lifecycle(d.fixture))
	assert.Empty(t, d.templateID())
}

// @openspec ui/template-settings#a-destroy-with-something-to-remove
func TestASecondDestroyThatSucceedsTakesItsStackTemplateOffTheStack(t *testing.T) {
	t.Parallel()
	d := afterFailedDestroy(t)
	runID := d.destroying()

	d.event(runID, domain.TemplateRunDestroyed)
	d.status(runID, domain.TemplateRunCompleted, domain.RunPhaseApply)

	stack, err := d.service.GetStack(d.as(), app.GetStackCommand{TenantID: tenantA, StackID: "stack-1"})
	require.NoError(t, err)
	assert.Empty(t, stack.Templates)
}

// @openspec ui/template-settings#a-destroy-with-nothing-to-remove
func TestASecondDestroyThatFindsNothingLeftLeavesItsStackTemplateDestroyed(t *testing.T) {
	t.Parallel()
	// The first destroy got everything before it failed: the plan is empty,
	// and the plan workflow records the template destroyed itself.
	d := afterFailedDestroy(t)
	runID := d.planned(false)

	d.event(runID, domain.TemplateRunDestroyed)
	d.status(runID, domain.TemplateRunCompleted, domain.RunPhasePlan)

	assert.Equal(t, "destroyed", lifecycle(d.fixture))
}

func TestASecondDestroyThatFailsAfterItBeganDestroyingLeavesItsStackTemplateFailed(t *testing.T) {
	t.Parallel()
	d := afterFailedDestroy(t)
	runID := d.destroying()

	d.status(runID, domain.TemplateRunFailed, domain.RunPhaseApply)

	assert.Equal(t, "failed", lifecycle(d.fixture))
}

func TestASecondDestroyThatFailsBeforeItBeganDestroyingLeavesItsStackTemplateFailed(t *testing.T) {
	t.Parallel()
	// Unlike a first destroy failing this early, which leaves the template
	// active: the first destroy's damage is still there.
	d := afterFailedDestroy(t)
	started, err := d.start(domain.OperationDestroy)
	require.NoError(t, err)
	d.status(started.ID, domain.TemplateRunRunning, domain.RunPhasePlan)

	d.status(started.ID, domain.TemplateRunFailed, domain.RunPhasePlan)

	assert.Equal(t, "failed", lifecycle(d.fixture))
}

func TestAStackTemplateWhoseSecondDestroyFailedCanBeDestroyedAgain(t *testing.T) {
	t.Parallel()
	d := afterFailedDestroy(t)
	d.status(d.destroying(), domain.TemplateRunFailed, domain.RunPhaseApply)

	started, err := d.start(domain.OperationDestroy)

	require.NoError(t, err)
	// Run #1 failed first, #2 failed second.
	assert.Equal(t, 3, started.RunNumber)
}

func TestAStackTemplateWhoseSecondDestroyFailedRunsNothingButADestroy(t *testing.T) {
	t.Parallel()
	for _, operation := range []domain.OperationType{domain.OperationPlan, domain.OperationApply} {
		t.Run(string(operation), func(t *testing.T) {
			t.Parallel()
			d := afterFailedDestroy(t)
			d.status(d.destroying(), domain.TemplateRunFailed, domain.RunPhaseApply)

			_, err := d.start(operation)

			require.ErrorIs(t, err, app.ErrStackTemplateNotRunnable)
			// Only the two destroys.
			assert.Equal(t, 2, d.count(`select count(*) from template_runs where stack_template_id = $1`, webTemplate))
		})
	}
}
