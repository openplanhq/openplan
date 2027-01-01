package postgres_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
)

// A stack's read says which run of each template is unfinished. People decide
// from it whether a template is busy, and from the state beside it what is
// applied, so the two have to hold together.

// stackOne is stack-1 as store reads it. Its templates come by id, so st-db is
// before st-web.
func stackOne(t *testing.T, store *postgres.Store) app.StackView {
	t.Helper()
	view, err := store.GetStackWithTemplates(t.Context(), tenantA, "stack-1")
	require.NoError(t, err)
	return view
}

func TestAStacksReadNamesATemplatesRunUntilItIsOver(t *testing.T) {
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
			f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
				status: status, revision: desiredRevision, config: desiredConfig, number: 1})

			view := stackOne(t, f.store)

			require.Len(t, view.Templates, 1)
			require.Contains(t, unfinished, status)
			assert.Equal(t, unfinished[status], view.Templates[0].ActiveRun != nil)
		})
	}
}

func TestAStacksReadPutsARunOnTheTemplateItIsOf(t *testing.T) {
	t.Parallel()
	f := applying(t, desiredRevision, desiredConfig)

	view := stackOne(t, f.store)

	require.Len(t, view.Templates, 2)
	assert.Nil(t, view.Templates[0].ActiveRun)
	require.NotNil(t, view.Templates[1].ActiveRun)
	assert.Equal(t, webRun, view.Templates[1].ActiveRun.ID)
}

// beforeQuery calls do just before the nth query of the pool it traces.
type beforeQuery struct {
	nth, sent int
	do        func()
}

func (b *beforeQuery) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	b.sent++
	if b.sent == b.nth {
		b.do()
	}
	return ctx
}

func (*beforeQuery) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// An apply can end anywhere in the read, which takes more than one query. Were
// its template read before it ended and its run after, the answer would be
// that nothing is going and nothing was ever applied, and whoever stops
// looking once nothing is going would be left with that.
func TestAStacksReadNeverSaysNoRunBesideTheStateBeforeThatRun(t *testing.T) {
	t.Parallel()
	for _, nth := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("the apply ends before query %d", nth), func(t *testing.T) {
			t.Parallel()
			f := applying(t, desiredRevision, desiredConfig)
			queries := &beforeQuery{nth: nth, do: func() {
				require.NoError(t, appliedEvent(f, tenantA, domain.OperationApply))
				require.NoError(t, completeApply(f))
			}}
			config := f.pool.Config()
			config.ConnConfig.Tracer = queries
			traced, err := pgxpool.NewWithConfig(t.Context(), config)
			require.NoError(t, err)
			t.Cleanup(traced.Close)

			view := stackOne(t, postgres.NewStore(traced))

			require.Len(t, view.Templates, 2)
			web := view.Templates[1]
			assert.False(t, web.ActiveRun == nil && web.LiveState() == domain.LiveNever,
				"no run is unfinished, and the one that just applied isn't shown")
			require.LessOrEqual(t, queries.sent, 3, "the read has a query that no case above ends the apply before")
		})
	}
}
