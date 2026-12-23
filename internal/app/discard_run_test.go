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

// discardWorld is run #7 in status, with an operator to discard it.
func discardWorld(t *testing.T, status domain.TemplateRunStatus) *apptest.World {
	t.Helper()
	w := apptest.NewWorld(t)
	w.GivenPlanWaitingApproval()
	w.GivenRunStatus(status)
	w.GrantStack(operator, authorization.RelationOperator)
	return w
}

func TestDiscardRun_DiscardIsAudited(t *testing.T) {
	w := discardWorld(t, domain.TemplateRunWaitingApproval)

	err := w.Service.DiscardRun(apptest.As(operator), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, []domain.SecurityAuditEvent{{
		ActorSubject: operator,
		Action:       domain.AuditActionRunDiscarded,
		TenantID:     apptest.Tenant,
		StackID:      apptest.StackID,
		Outcome:      domain.AuditOutcomeSuccess,
		TargetID:     string(apptest.RunID),
	}}, w.Store.Audit)
}

func TestDiscardRun_RunWithNothingLeftToDiscardRecordsNoDiscard(t *testing.T) {
	cases := map[string]domain.TemplateRunStatus{
		"its apply claimed it first":      domain.TemplateRunRunning,
		"someone else discarded it first": domain.TemplateRunCanceled,
	}
	for name, status := range cases {
		t.Run(name, func(t *testing.T) {
			w := discardWorld(t, status)

			err := w.Service.DiscardRun(apptest.As(operator), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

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

	err := w.Service.DiscardRun(apptest.As(operator), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.ErrorIs(t, err, w.Store.RefuseAudit)
	assert.Equal(t, before, w.Store.Clone())
}

func TestGetTemplateRun_NamesWhoDiscardedThePlan(t *testing.T) {
	w := discardWorld(t, domain.TemplateRunWaitingApproval)
	w.SignedIn(operator, "Olly Reed")
	require.NoError(t, w.Service.DiscardRun(apptest.As(operator), app.DiscardRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID}))

	run, err := w.Service.GetTemplateRun(apptest.As(operator), app.GetTemplateRunCommand{TenantID: apptest.Tenant, RunID: apptest.RunID})

	require.NoError(t, err)
	assert.Equal(t, "Olly Reed", run.DiscardedByDisplayName)
}
