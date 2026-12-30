package app_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/app/apptest"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
)

// DiscardRun throws away a plan anyone who can operate the stack may throw
// away, whoever started or approved it. So the discard and the record of who
// did it stand or fall together, and nothing else is recorded as a discard.

// discarder is not who started run #7 (olly), so a record that names the wrong
// one of the two shows.
const discarder = "dana"

// discardWorld is run #7 in status, with an operator to discard it.
func discardWorld(t *testing.T, status domain.TemplateRunStatus) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GivenRunStatus(status)
	w.GrantStack(discarder, authorization.RelationOperator)
	return w
}

// @openspec backend/runs/approving#a-plan-someone-else-started
func TestDiscardRun_DiscardIsAudited(t *testing.T) {
	w := discardWorld(t, domain.TemplateRunWaitingApproval)

	err := w.Service.DiscardRun(apptest.As(discarder), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: discarder,
		Action:       domain.AuditActionRunDiscarded,
		TenantID:     apptest.Tenant,
		StackID:      apptest.StackID,
		Outcome:      domain.AuditOutcomeSuccess,
		TargetID:     string(apptest.RunID),
	}}, w.Store.Audit)
}

func TestDiscardRun_DiscardIsAuditedWithTheRequestsID(t *testing.T) {
	w := discardWorld(t, domain.TemplateRunWaitingApproval)

	err := w.Service.DiscardRun(app.WithRequestID(apptest.As(discarder), "req-1"), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	require.Len(t, w.Store.Audit, 1)
	assert.Equal(t, "req-1", w.Store.Audit[0].CorrelationID)
}

// @openspec backend/runs/approving#an-apply-that-has-started
func TestDiscardRun_RunWithNothingLeftToDiscardRecordsNoDiscard(t *testing.T) {
	cases := map[string]domain.TemplateRunStatus{
		"its apply claimed it first":      domain.TemplateRunRunning,
		"someone else discarded it first": domain.TemplateRunCanceled,
	}
	for name, status := range cases {
		t.Run(name, func(t *testing.T) {
			w := discardWorld(t, status)

			err := w.Service.DiscardRun(apptest.As(discarder), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

			require.ErrorIs(t, err, app.ErrRunNotDiscardable)
			assert.Empty(t, w.Store.Audit)
		})
	}
}

func TestDiscardRun_DiscardIsUndoneWhenItCannotBeAudited(t *testing.T) {
	// A canceled run nobody is on record for discarding is the gap the event
	// closes, so the plan stays waiting and the discard can be tried again.
	w := discardWorld(t, domain.TemplateRunWaitingApproval)
	w.Store.RefuseAudit = errors.New("audit insert failed")
	before := w.Store.Clone()

	err := w.Service.DiscardRun(apptest.As(discarder), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.ErrorIs(t, err, w.Store.RefuseAudit)
	assert.Equal(t, before, w.Store.Clone())
}

func TestGetTemplateRun_NamesWhoDiscardedThePlan(t *testing.T) {
	w := discardWorld(t, domain.TemplateRunWaitingApproval)
	w.SignedIn(discarder, "Dana Reed")
	require.NoError(t, w.Service.DiscardRun(apptest.As(discarder), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID}))

	run, err := w.Service.GetTemplateRun(apptest.As(discarder), app.GetTemplateRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, "Dana Reed", run.DiscardedByDisplayName)
}
