package postgres_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/domain"
)

// Every reference between the app's rows is a foreign key (#48), so a row can
// never name another that doesn't exist. What the store reads back for a
// reference that names nothing is "", as it always was.

func TestAReferenceToARowThatDoesNotExistIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunWaitingApproval, revision: desiredRevision, config: desiredConfig, number: 1})
	f.sync("sync-1", "tmpl-1", "main", domain.TemplateSyncStateCompleted)
	references := []struct{ table, column, row string }{
		{"stack_templates", "stack_id", string(webTemplate)},
		{"stack_templates", "desired_template_revision_id", string(webTemplate)},
		{"stack_templates", "last_applied_template_revision_id", string(webTemplate)},
		{"stack_templates", "pending_plan_template_revision_id", string(webTemplate)},
		{"stack_templates", "last_applied_run_id", string(webTemplate)},
		{"stack_templates", "pending_plan_run_id", string(webTemplate)},
		{"template_runs", "stack_template_id", string(webRun)},
		{"template_runs", "template_revision_id", string(webRun)},
		{"template_runs", "template_id", string(webRun)},
		{"templates", "latest_template_revision_id", "tmpl-1"},
		{"template_syncs", "template_revision_id", "sync-1"},
	}
	for _, reference := range references {
		t.Run(reference.table+"."+reference.column, func(t *testing.T) {
			_, err := f.pool.Exec(t.Context(),
				fmt.Sprintf(`update %s set %s = 'gone' where id = $1`, reference.table, reference.column), reference.row)

			// 23503 is foreign_key_violation.
			var pgErr *pgconn.PgError
			require.True(t, errors.As(err, &pgErr), "want a foreign key violation, got %v", err)
			assert.Equal(t, "23503", pgErr.Code)
		})
	}
}

func TestDeletingATemplateOnlyDestroyedInstallsUsedLeavesTheirRunsWithoutItsRevision(t *testing.T) {
	t.Parallel()
	// A destroyed install lets go of its template (0048), so the template can
	// be deleted, taking its revisions with it. The install's runs stay, as
	// history, naming no revision rather than one that is gone.
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`update templates set latest_template_revision_id = $1 where id = 'tmpl-1'`, desiredRevision)
	f.run(run{tenant: tenantA, id: webRun, stackTemplate: webTemplate, operation: domain.OperationApply,
		status: domain.TemplateRunCompleted, revision: desiredRevision, config: desiredConfig, number: 1})
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = $1`, webTemplate)

	require.NoError(t, f.store.DeleteTemplate(t.Context(), tenantA, "tmpl-1"))

	got, err := f.store.GetTemplateRun(t.Context(), tenantA, webRun)
	require.NoError(t, err)
	assert.Equal(t, domain.TemplateRevisionID(""), got.TemplateRevisionID)
}

func TestDeletingATemplateOnlyDestroyedInstallsUsedLeavesThoseInstallsWithoutItsRevision(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.stackTemplate(tenantA, webTemplate)
	f.exec(`update stack_templates set lifecycle = 'destroyed', template_id = null where id = $1`, webTemplate)

	require.NoError(t, f.store.DeleteTemplate(t.Context(), tenantA, "tmpl-1"))

	assert.Equal(t, domain.TemplateRevisionID(""), f.seen(tenantA, webTemplate).DesiredTemplateRevisionID)
}

func TestEveryForeignKeyHoldsForRowsWrittenBeforeIt(t *testing.T) {
	t.Parallel()
	// A key added not valid binds only the writes after it; a validated one
	// vouches for every row.
	f := newFixture(t)

	assert.Equal(t, 0, f.count(`select count(*) from pg_constraint
		where contype = 'f' and not convalidated and connamespace = current_schema()::regnamespace`))
}
