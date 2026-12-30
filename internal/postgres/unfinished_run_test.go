package postgres_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

// Until a template's run is over, no other run of it starts, and what that run
// was started with stays what the template wants. The app decides from the runs
// the store has, so these ask the app service over the real store, as olive,
// who owns the stack.

// asksOfWeb are what st-web refuses while a run of it is unfinished. beingDestroyed
// is the refusal when that run is a destroy, once a destroy has begun to take
// st-web down.
var asksOfWeb = map[string]struct {
	ask            func(context.Context, *app.Service) error
	beingDestroyed error
}{
	"another run": {func(ctx context.Context, service *app.Service) error {
		_, err := service.StartTemplateRun(ctx, app.StartTemplateRunCommand{TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationPlan})
		return err
	}, app.ErrStackTemplateNotRunnable},
	"other variables": {func(ctx context.Context, service *app.Service) error {
		_, err := service.UpdateStackTemplateConfig(ctx, app.UpdateStackTemplateConfigCommand{TenantID: tenantA, StackTemplateID: webTemplate, ConfigJSON: json.RawMessage(`{}`)})
		return err
	}, app.ErrStackTemplateNotEditable},
	"another revision": {func(ctx context.Context, service *app.Service) error {
		_, err := service.ChangeStackTemplateRevision(ctx, app.ChangeStackTemplateRevisionCommand{TenantID: tenantA, StackTemplateID: webTemplate, TargetTemplateRevisionID: olderRevision})
		return err
	}, app.ErrStackTemplateRevisionNotChangeable},
}

// assertWebIsAsItWas is that no run joined withAccess's own run #1 and the
// unfinished run #2, and that st-web wants what it did.
func (a access) assertWebIsAsItWas(t *testing.T) {
	t.Helper()
	assert.Equal(t, 2, a.count(`select count(*) from template_runs`))
	wants := a.seen(tenantA, webTemplate)
	assert.Equal(t, desiredRevision, wants.DesiredTemplateRevisionID)
	assert.JSONEq(t, desiredConfig, string(wants.DesiredConfigJSON))
}

// @openspec backend/runs/approving#a-second-run
// @openspec backend/runs/approving#a-change-during-a-run
// @openspec ui/change-revision#a-run-in-the-way
func TestWhileARunIsUnfinishedNoOtherStartsAndItsSettingsStay(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	service := a.openplan()
	a.run(run{tenant: tenantA, id: "run-unfinished", stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunQueued, revision: desiredRevision, config: desiredConfig, number: 2})
	for _, status := range []domain.TemplateRunStatus{
		domain.TemplateRunQueued, domain.TemplateRunRunning, domain.TemplateRunWaitingApproval, domain.TemplateRunApproved,
	} {
		a.exec(`update template_runs set status = $1 where id = 'run-unfinished'`, status)
		for name, tc := range asksOfWeb {
			t.Run(name+" beside one that is "+string(status), func(t *testing.T) {
				err := tc.ask(as(t.Context(), "olive"), service)

				var inFlight *app.RunInFlightError
				require.ErrorAs(t, err, &inFlight)
				assert.Equal(t, app.RunInFlightError{RunNumber: 2, Status: status}, *inFlight)
				a.assertWebIsAsItWas(t)
			})
		}
	}
}

// A destroy that is taking the template down, or that waits to be approved
// after an earlier one failed, holds the template as any other run does.
// @openspec backend/runs/approving#a-second-run
// @openspec backend/runs/approving#a-change-during-a-run
func TestWhileADestroyTakesATemplateDownNoOtherRunStartsAndItsSettingsStay(t *testing.T) {
	t.Parallel()
	destroys := map[string]struct {
		lifecycle domain.StackTemplateLifecycle
		status    domain.TemplateRunStatus
	}{
		"going":                          {domain.StackTemplateDestroying, domain.TemplateRunRunning},
		"waiting, after one that failed": {domain.StackTemplateFailed, domain.TemplateRunWaitingApproval},
	}
	for state, destroy := range destroys {
		for name, tc := range asksOfWeb {
			t.Run(name+" beside one that is "+state, func(t *testing.T) {
				t.Parallel()
				a := withAccess(t)
				a.exec(`update stack_templates set lifecycle = $2 where id = $1`, webTemplate, destroy.lifecycle)
				a.run(run{tenant: tenantA, id: "run-destroy", stackTemplate: webTemplate, operation: domain.OperationDestroy,
					status: destroy.status, revision: desiredRevision, config: desiredConfig, number: 2})

				err := tc.ask(as(t.Context(), "olive"), a.openplan())

				require.ErrorIs(t, err, tc.beingDestroyed)
				a.assertWebIsAsItWas(t)
			})
		}
	}
}

// The same three asks go through once the run is over, so what refuses them
// above is the run.
// @openspec backend/templates/catalogue#someone-moves-a-stack
// @openspec backend/runs/approving#a-second-run
func TestOnceARunIsOverTheNextStartsAndTheSettingsCanChange(t *testing.T) {
	t.Parallel()
	a := withAccess(t)
	olive, service := as(t.Context(), "olive"), a.openplan()

	_, err := service.UpdateStackTemplateConfig(olive, app.UpdateStackTemplateConfigCommand{TenantID: tenantA, StackTemplateID: webTemplate, ConfigJSON: json.RawMessage(`{}`)})
	require.NoError(t, err)
	_, err = service.ChangeStackTemplateRevision(olive, app.ChangeStackTemplateRevisionCommand{TenantID: tenantA, StackTemplateID: webTemplate, TargetTemplateRevisionID: olderRevision})
	require.NoError(t, err)
	started, err := service.StartTemplateRun(olive, app.StartTemplateRunCommand{TenantID: tenantA, StackTemplateID: webTemplate, Operation: domain.OperationPlan})
	require.NoError(t, err)

	assert.Equal(t, 2, started.RunNumber)
	assert.Equal(t, 1, a.count(`select count(*) from template_runs where id = $1 and template_revision_id = $2`, started.ID, olderRevision))
	assert.Equal(t, olderRevision, a.seen(tenantA, webTemplate).DesiredTemplateRevisionID)
}
