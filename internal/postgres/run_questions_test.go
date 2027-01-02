package postgres_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
)

// Two questions the app asks about a template's runs without reading its
// history: which run of it is in flight, and which destroy of it failed last
// (#1065). Each is answered from the runs alone, whatever else the template
// has run.

// ran arranges run number n of stackTemplate, of operation, in status, as
// "<stackTemplate>-<n>".
func (f fixture) ran(stackTemplate domain.StackTemplateID, n int, operation domain.OperationType, status domain.TemplateRunStatus) {
	f.t.Helper()
	f.run(run{tenant: tenantA, id: domain.TemplateRunID(fmt.Sprintf("%s-%d", stackTemplate, n)), stackTemplate: stackTemplate,
		operation: operation, status: status, revision: desiredRevision, config: desiredConfig, number: n})
}

// The read spells its statuses out, so every status is tried beside a run
// that is over: one on the wrong side of the list shows.
func TestTheRunInFlightIsTheTemplatesUnfinishedRun(t *testing.T) {
	t.Parallel()
	unfinished := map[domain.TemplateRunStatus]bool{
		domain.TemplateRunQueued:          true,
		domain.TemplateRunRunning:         true,
		domain.TemplateRunWaitingApproval: true,
		domain.TemplateRunApproved:        true,
		domain.TemplateRunCompleted:       false,
		domain.TemplateRunFailed:          false,
		domain.TemplateRunCanceled:        false,
	}
	for _, status := range domain.AllTemplateRunStatuses {
		t.Run(string(status), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.stackTemplate(tenantA, webTemplate)
			f.ran(webTemplate, 1, domain.OperationApply, domain.TemplateRunCompleted)
			f.ran(webTemplate, 2, domain.OperationApply, status)

			inFlight, err := f.store.GetTemplateRunInFlight(t.Context(), tenantA, webTemplate)

			require.Contains(t, unfinished, status)
			if !unfinished[status] {
				require.ErrorIs(t, err, app.ErrNotFound)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 2, inFlight.RunNumber)
			assert.Equal(t, status, inFlight.Status)
		})
	}
}

// @openspec ui/needs-attention#a-destroy-that-is-tried-again
func TestATemplatesLatestFailedDestroyIsItsNewestWhateverRanAfterIt(t *testing.T) {
	t.Parallel()
	// st-web's destroys #1 and #3 failed. Since #3, a plan failed, a destroy
	// asked for again was discarded, and another waits for approval: none of
	// them is a destroy that failed.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.ran(webTemplate, 1, domain.OperationDestroy, domain.TemplateRunFailed)
	f.ran(webTemplate, 2, domain.OperationApply, domain.TemplateRunFailed)
	f.ran(webTemplate, 3, domain.OperationDestroy, domain.TemplateRunFailed)
	f.ran(webTemplate, 4, domain.OperationPlan, domain.TemplateRunFailed)
	f.ran(webTemplate, 5, domain.OperationDestroy, domain.TemplateRunCanceled)
	f.ran(webTemplate, 6, domain.OperationDestroy, domain.TemplateRunWaitingApproval)

	destroys, err := f.store.ListLatestFailedDestroys(t.Context(), tenantA, []domain.StackTemplateID{webTemplate})

	require.NoError(t, err)
	assert.Equal(t, []domain.TemplateRunID{"st-web-3"}, runIDs(destroys))
}

func TestTheFailedDestroysOfSeveralTemplatesAreReadTogether(t *testing.T) {
	t.Parallel()
	// st-web's only run is a destroy that failed; st-api's, in another stack,
	// is its second. st-db was destroyed cleanly, so it has none, and st-other
	// has one nobody asks about.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.ran(webTemplate, 1, domain.OperationDestroy, domain.TemplateRunFailed)
	f.installInAnotherStack("st-api")
	f.ran("st-api", 1, domain.OperationApply, domain.TemplateRunCompleted)
	f.ran("st-api", 2, domain.OperationDestroy, domain.TemplateRunFailed)
	f.stackTemplate(tenantA, dbTemplate)
	f.ran(dbTemplate, 1, domain.OperationDestroy, domain.TemplateRunCompleted)
	f.stackTemplate(tenantA, "st-other")
	f.ran("st-other", 1, domain.OperationDestroy, domain.TemplateRunFailed)

	destroys, err := f.store.ListLatestFailedDestroys(t.Context(), tenantA, []domain.StackTemplateID{webTemplate, "st-api", dbTemplate})

	require.NoError(t, err)
	assert.ElementsMatch(t, []domain.TemplateRunID{"st-web-1", "st-api-2"}, runIDs(destroys))
}
