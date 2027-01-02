package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

func createTemplateSync(ctx context.Context, exec pgxExecutor, templateSync domain.TemplateSync) error {
	_, err := exec.Exec(ctx, `
		insert into template_syncs (
			id,
			tenant_id,
			repo_owner,
			repo_name,
			source_ref,
			root_path,
			status,
			template_revision_id,
			resolved_commit_sha,
			requested_by,
			requested_at,
			completed_at,
			error_summary,
			template_id
		) values (
			$1, $2, $3, $4, $5, $6, $7,
			nullif($8, ''), $9, $10, $11, $12, $13, nullif($14, '')
		)
	`,
		templateSync.ID,
		templateSync.TenantID,
		templateSync.RepoOwner,
		templateSync.RepoName,
		templateSync.SourceRef,
		templateSync.RootPath,
		templateSync.Status,
		templateSync.TemplateRevisionID,
		templateSync.ResolvedCommitSHA,
		templateSync.RequestedBy,
		templateSync.RequestedAt,
		nullTime(templateSync.CompletedAt),
		templateSync.ErrorSummary,
		templateSync.TemplateID,
	)
	// The template was deleted between the caller reading it and this
	// insert: a Sync of a template that no longer exists.
	if foreignKeyViolation(err, "template_syncs_template_id_fkey") {
		return app.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("create template sync: %w", err)
	}
	return nil
}

// CreateCredential stores one already-encrypted credential under exactly one
// scope owner. It is ErrNotFound when the owner's stack is gone, so no secret
// is stored in a deleted one.
func (store *Store) CreateCredential(ctx context.Context, credential domain.Credential) error {
	return store.withTx(ctx, "create credential", func(tx pgx.Tx) error {
		if err := holdOwnerStack(ctx, tx, credential.TenantID, credential.StackID, credential.StackTemplateID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			insert into scoped_credentials (id, tenant_id, stack_id, stack_template_id, name, ciphertext, sensitive, created_at)
			values ($1, $2, nullif($3, ''), nullif($4, ''), $5, $6, $7, $8)
		`, credential.ID, credential.TenantID, credential.StackID, credential.StackTemplateID, credential.Name, credential.Ciphertext, credential.Sensitive, credential.CreatedAt)
		if duplicateConstraint(err, "scoped_credentials_stack_name_idx") || duplicateConstraint(err, "scoped_credentials_template_name_idx") {
			return app.ErrDuplicateCredentialName
		}
		if err != nil {
			return fmt.Errorf("create credential: %w", err)
		}
		return nil
	})
}

// ListCredentials returns encrypted credential records owned directly by one
// scope owner, oldest first: the order they were added in, so a new one lands
// at the end of the list rather than somewhere in the middle (#570).
func (store *Store) ListCredentials(ctx context.Context, tenantID domain.TenantID, scope domain.CredentialScope, ownerID string) ([]domain.Credential, error) {
	column, err := scopeColumn(scope)
	if err != nil {
		return nil, err
	}
	return queryRows(ctx, store.pool, "list credentials", scanCredential, fmt.Sprintf(`
		select id, tenant_id, stack_id, stack_template_id, name, ciphertext, sensitive, created_at
		from scoped_credentials
		where tenant_id = $1 and %s = $2
		order by created_at, id
	`, column), tenantID, ownerID)
}

// scopeColumn is the owner column a scope reads: every table owned by a
// stack or by one install keeps the owner in stack_id or stack_template_id.
// It is only ever spliced into SQL from this fixed pair, never from input.
func scopeColumn(scope domain.CredentialScope) (string, error) {
	switch scope {
	case domain.CredentialScopeStack:
		return "stack_id", nil
	case domain.CredentialScopeStackTemplate:
		return "stack_template_id", nil
	default:
		return "", app.ErrInvalidCommand
	}
}

// DeleteCredential removes one tenant-owned credential record by ID.
func (store *Store) DeleteCredential(ctx context.Context, tenantID domain.TenantID, id domain.CredentialID) error {
	result, err := store.pool.Exec(ctx, `delete from scoped_credentials where tenant_id = $1 and id = $2`, tenantID, id)
	if err != nil {
		return fmt.Errorf("delete credential: %w", err)
	}
	if result.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

// ListCredentialsForStackTemplate returns stack credentials plus template credentials for runtime inheritance.
func (store *Store) ListCredentialsForStackTemplate(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) ([]domain.Credential, error) {
	return queryRows(ctx, store.pool, "list runtime credentials", scanCredential, `
		select c.id, c.tenant_id, c.stack_id, c.stack_template_id, c.name, c.ciphertext, c.sensitive, c.created_at
		from scoped_credentials c
		join stack_templates st on st.id = $2
		where c.tenant_id = $1 and (c.stack_id = st.stack_id or c.stack_template_id = st.id)
		order by c.stack_id is not null desc, c.name
	`, tenantID, stackTemplateID)
}

// ListStackTemplateCredentials returns the encrypted credentials of every
// install in the stack, by install and, within one, in the order they were
// added, as ListCredentials orders one install's. A destroyed install's are
// left out, as the stack's page no longer shows the install.
func (store *Store) ListStackTemplateCredentials(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) ([]domain.Credential, error) {
	return queryRows(ctx, store.pool, "list a stack's template credentials", scanCredential, `
		select id, tenant_id, stack_id, stack_template_id, name, ciphertext, sensitive, created_at
		from scoped_credentials
		where tenant_id = $1 and stack_template_id in (
			select id from stack_templates where tenant_id = $1 and stack_id = $2 and lifecycle != $3
		)
		order by stack_template_id, created_at, id
	`, tenantID, stackID, domain.StackTemplateDestroyed)
}

// scanCredential converts nullable scope-owner columns into a credential.
func scanCredential(row pgx.Row) (domain.Credential, error) {
	var credential domain.Credential
	var stackID sql.NullString
	var stackTemplateID sql.NullString
	if err := row.Scan(&credential.ID, &credential.TenantID, &stackID, &stackTemplateID, &credential.Name, &credential.Ciphertext, &credential.Sensitive, &credential.CreatedAt); err != nil {
		return domain.Credential{}, fmt.Errorf("scan credential: %w", err)
	}
	credential.StackID = domain.StackID(stackID.String)
	credential.StackTemplateID = domain.StackTemplateID(stackTemplateID.String)
	return credential, nil
}

// queryRows runs a list query and scans every row it returns, wrapping any
// failure in label. No rows is an empty slice rather than nil, which the API
// would serve as null.
func queryRows[T any](ctx context.Context, exec pgxExecutor, label string, scan func(pgx.Row) (T, error), sql string, args ...any) ([]T, error) {
	rows, err := exec.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) { return scan(row) })
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	return items, nil
}

// RecordTemplateSyncStep records the step a running sync has started.
// Only a running sync has a step to start, so any other sync is not found.
func (store *Store) RecordTemplateSyncStep(ctx context.Context, input domain.TemplateSyncStepActivityInput) error {
	if !input.Step.Valid() {
		return fmt.Errorf("record template sync step: unknown step %q", input.Step)
	}
	commandTag, err := store.pool.Exec(ctx, `
		update template_syncs
		set step = $1
		where tenant_id = $2
			and id = $3
			and status = $4
	`, input.Step, input.TenantID, input.SyncID, domain.TemplateSyncStateRunning)
	if err != nil {
		return fmt.Errorf("record template sync step: %w", err)
	}
	if commandTag.RowsAffected() == 1 {
		return nil
	}
	gone, err := templateSyncGone(ctx, store.pool, input.TenantID, input.SyncID)
	if err != nil {
		return fmt.Errorf("record template sync step: %w", err)
	}
	if gone {
		return nil
	}
	return ErrNotFound
}

// templateSyncGone reports whether the sync no longer exists. Deleting a
// template cascades to its syncs while they may
// still be running; those syncs record into nothing and end, rather than
// failing and being retried for their whole retry policy.
func templateSyncGone(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, id domain.TemplateSyncID) (bool, error) {
	var exists bool
	if err := exec.QueryRow(ctx, `
		select exists (
			select 1
			from template_syncs
			where tenant_id = $1
				and id = $2
		)
	`, tenantID, id).Scan(&exists); err != nil {
		return false, err
	}
	return !exists, nil
}

// RecordTemplateSyncStatus records a status transition of a sync that has not
// finished. A finished sync keeps its record and the write changes nothing:
// a sync activity retried after its first attempt completed the sync can
// still fail, and a status write that timed out can still commit, and neither
// may overwrite what the sync found (#618). A sync that is gone, deleted with
// its template, has nothing left to record and succeeds too; see
// templateSyncGone.
func (store *Store) RecordTemplateSyncStatus(ctx context.Context, input domain.TemplateSyncStatusActivityInput) error {
	// Only a terminal status completes the sync. A write naming no commit
	// keeps the one the sync was queued with: the template poll reads it to
	// know it already tried that commit.
	_, err := store.pool.Exec(ctx, `
		update template_syncs
		set
			status = $1,
			template_revision_id = nullif($2, ''),
			resolved_commit_sha = coalesce(nullif($3, ''), resolved_commit_sha),
			error_summary = $4,
			error_code = $8,
			completed_at = case when $7 then coalesce(completed_at, now()) else completed_at end
		where tenant_id = $5
			and id = $6
			and status in ('pending', 'running')
	`,
		input.Status,
		input.TemplateRevisionID,
		input.ResolvedCommitSHA,
		input.ErrorSummary,
		input.TenantID,
		input.SyncID,
		terminalTemplateSyncState(input.Status),
		input.ErrorCode,
	)
	if err != nil {
		return fmt.Errorf("record template sync status: %w", err)
	}
	return nil
}

// RecordSyncedTemplateRevision records what a sync found, in one
// transaction: the revision at the commit it read (a new one with an ID
// assigned here, or the one already recorded for that template and commit),
// the template's latest revision when the sync's ref is still the template's,
// and the sync itself, completed and marked up to date when its revision was
// already recorded.
//
// A commit that leaves the template as its latest revision has it makes no
// revision (#1043): the sync ends up to date on the latest one, and that is
// what the call returns. The sync keeps the commit it read all the same. The
// template poll compares the branch with it, and would sync the template again
// at every look if it held the revision's.
//
// revision.ID must be empty: a revision's ID is the store's to assign. A sync
// is recorded once. A retried call for a sync already completed writes nothing
// and returns the revision the sync recorded, so a retry can neither re-read
// a new revision as up to date nor record a commit the ref moved to since.
// The call fails wrapping os.ErrNotExist when the template no longer exists.
func (store *Store) RecordSyncedTemplateRevision(ctx context.Context, syncID domain.TemplateSyncID, revision domain.TemplateRevision, variables []domain.TemplateVariable) (domain.TemplateRevision, error) {
	if revision.ID != "" {
		return domain.TemplateRevision{}, fmt.Errorf("record synced template revision: revision ID %q is the store's to assign", revision.ID)
	}
	if revision.TemplateID == "" {
		return domain.TemplateRevision{}, errors.New("record synced template revision: template ID is required")
	}
	tagsJSON, err := encodeJSONArray(revision.Tags)
	if err != nil {
		return domain.TemplateRevision{}, fmt.Errorf("marshal template revision tags: %w", err)
	}
	revision.ID = domain.RandomID[domain.TemplateRevisionID]("template_revision")

	var stored domain.TemplateRevision
	err = store.withTx(ctx, "record synced template revision", func(tx pgx.Tx) error {
		// Every sync of a template takes its row before it reads or writes
		// anything of it, so two at once take turns: the second compares with
		// the latest the first left, and neither holds what the other waits for.
		if err := lockTemplate(ctx, tx, revision.TenantID, revision.TemplateID); err != nil {
			return err
		}
		var upToDate bool
		var err error
		stored, upToDate, err = latestWithSameContent(ctx, tx, revision)
		if err != nil {
			return err
		}
		if !upToDate {
			if stored, upToDate, err = recordTemplateRevision(ctx, tx, revision, tagsJSON, variables); err != nil {
				return err
			}
		}
		// The sync is written last, and only while it is unfinished. A second
		// attempt of the same sync running alongside the first waits for the
		// template until the first commits, then finds the sync completed here
		// and rolls back, so the first attempt's record stands.
		completed, err := tx.Exec(ctx, `
			update template_syncs
			set
				status = $1,
				template_revision_id = $2,
				resolved_commit_sha = $3,
				error_summary = '',
				up_to_date = $4,
				completed_at = coalesce(completed_at, now())
			where tenant_id = $5
				and id = $6
				and status in ('pending', 'running')
		`,
			domain.TemplateSyncStateCompleted,
			stored.ID,
			revision.ResolvedCommitSHA,
			upToDate,
			revision.TenantID,
			syncID,
		)
		if err != nil {
			return fmt.Errorf("record template sync %s: %w", syncID, err)
		}
		if completed.RowsAffected() == 0 {
			return errSyncRecorded
		}
		return nil
	})
	if errors.Is(err, errSyncRecorded) {
		return store.recordedSyncRevision(ctx, revision, syncID)
	}
	if err != nil {
		return domain.TemplateRevision{}, err
	}
	return stored, nil
}

// lockTemplate takes the template's row until the transaction ends. It is the
// lock an update of the row takes, no more: a new revision's or an install's
// foreign key only shares the row, and a full for update would wait on them.
func lockTemplate(ctx context.Context, tx pgx.Tx, tenantID domain.TenantID, id domain.TemplateID) error {
	locked, err := tx.Exec(ctx, `
		select 1
		from templates
		where tenant_id = $1
			and id = $2
		for no key update
	`, tenantID, id)
	if err != nil {
		return fmt.Errorf("lock template %s: %w", id, err)
	}
	if locked.RowsAffected() == 0 {
		return templateGone(id)
	}
	return nil
}

// latestWithSameContent is the template's latest revision when the template is
// the same there as in read, which a sync of read.SourceRef read, and whether
// it is. Only for a sync of the ref the template follows, and only while latest
// came from that ref too: after a change of ref the template needs a revision
// of the new one, or a stack on latest would never hear of the new one's
// updates. An empty hash is never the same as any other.
func latestWithSameContent(ctx context.Context, tx pgx.Tx, read domain.TemplateRevision) (domain.TemplateRevision, bool, error) {
	latest, err := scanTemplateRevision(tx.QueryRow(ctx, `
		select`+templateRevisionColumns+`
		from template_revisions
		where id = (
			select latest_template_revision_id
			from templates
			where tenant_id = $1
				and id = $2
				and source_ref = $3
		)
			and source_ref = $3
			and content_hash = $4
			and content_hash <> ''
	`, read.TenantID, read.TemplateID, read.SourceRef, read.ContentHash))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TemplateRevision{}, false, nil
	}
	if err != nil {
		return domain.TemplateRevision{}, false, fmt.Errorf("compare with the latest template revision: %w", err)
	}
	return latest, true, nil
}

// recordTemplateRevision stores the revision a sync read, or finds the one
// already stored at its commit, and makes it latest when the template follows
// the sync's ref. It returns the stored revision, and whether nothing was new.
func recordTemplateRevision(ctx context.Context, tx pgx.Tx, revision domain.TemplateRevision, tagsJSON []byte, variables []domain.TemplateVariable) (domain.TemplateRevision, bool, error) {
	stored, insertedNew, err := insertTemplateRevision(ctx, tx, revision, tagsJSON)
	if err != nil {
		return domain.TemplateRevision{}, false, err
	}
	latestMoved, err := recordLatestTemplateRevision(ctx, tx, stored, revision.SourceRef)
	if err != nil {
		return domain.TemplateRevision{}, false, err
	}
	if latestMoved {
		// Every answer was about the commit that was latest.
		if _, err := tx.Exec(ctx, `
			update template_revisions
			set in_latest_history = null
			where tenant_id = $1
				and template_id = $2
				and in_latest_history is not null
		`, revision.TenantID, revision.TemplateID); err != nil {
			return domain.TemplateRevision{}, false, fmt.Errorf("forget the last latest's history: %w", err)
		}
	}
	if insertedNew {
		if err := insertTemplateVariables(ctx, tx, stored.ID, variables); err != nil {
			return domain.TemplateRevision{}, false, err
		}
	}
	return stored, !insertedNew && !latestMoved, nil
}

// lastReadCommitSQL is the commit a template's branch was last read at, for a
// template t and its latest revision latest: what the newest completed sync
// that ended on latest read, or latest's own commit, or nothing without a
// latest. Latest stays where it is while commits leave the template alone, so
// its own commit can be far behind.
//
// Only syncs of the branch latest came from count. A tag registered at latest's
// commit ends on latest too, and says nothing of how far the branch was read;
// and the ref the template follows now can be another one, not synced yet, or
// synced once long ago.
const lastReadCommitSQL = `
	coalesce((
		select nullif(s.resolved_commit_sha, '')
		from template_syncs s
		where s.tenant_id = t.tenant_id
			and s.template_id = t.id
			and s.template_revision_id = latest.id
			and s.source_ref = latest.source_ref
			and s.status = 'completed'
		order by s.requested_at desc, s.id desc
		limit 1
	), latest.resolved_commit_sha, '')
`

// RevisionsFromOtherRefs is the commit a template's branch was last read at
// (lastReadCommitSQL), and the commits of its revisions first synced from
// another ref than its own: the ones whose place in that commit's history has
// to be asked (RecordInLatestHistory). read is empty while the template has no
// latest revision.
func (store *Store) RevisionsFromOtherRefs(ctx context.Context, tenantID domain.TenantID, templateID domain.TemplateID) (read string, commits []string, err error) {
	err = store.pool.QueryRow(ctx, `
		select
			`+lastReadCommitSQL+`,
			array(
				select r.resolved_commit_sha
				from template_revisions r
				where r.tenant_id = t.tenant_id
					and r.template_id = t.id
					and r.source_ref <> t.source_ref
			)
		from templates t
		left join template_revisions latest on latest.id = t.latest_template_revision_id
		where t.tenant_id = $1
			and t.id = $2
	`, tenantID, templateID).Scan(&read, &commits)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, templateGone(templateID)
	}
	if err != nil {
		return "", nil, fmt.Errorf("list revisions from other refs: %w", err)
	}
	return read, commits, nil
}

// RecordInLatestHistory records which of a template's commits are in the
// history of read, the commit RevisionsFromOtherRefs gave. answers holds each
// commit asked about; a revision it leaves out keeps what it has. Answers about
// a commit the branch has moved past are dropped: another sync read it while
// this one read the history, and will answer itself.
//
// The template is locked first, as every sync locks it, and read is checked in
// a statement of its own. In one statement with the lock, the check would pass
// on old data: after waiting for a sync, Postgres reads the locked row again,
// and not the syncs beside it.
func (store *Store) RecordInLatestHistory(ctx context.Context, tenantID domain.TenantID, templateID domain.TemplateID, read string, answers map[string]bool) error {
	commits := make([]string, 0, len(answers))
	contained := make([]bool, 0, len(answers))
	for commit, in := range answers {
		commits, contained = append(commits, commit), append(contained, in)
	}
	return store.withTx(ctx, "record which revisions are in the latest's history", func(tx pgx.Tx) error {
		if err := lockTemplate(ctx, tx, tenantID, templateID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			update template_revisions r
			set in_latest_history = answer.contained
			from templates t
			join template_revisions latest on latest.id = t.latest_template_revision_id,
				unnest($4::text[], $5::boolean[]) as answer (commit_sha, contained)
			where t.tenant_id = $1
				and t.id = $2
				and `+lastReadCommitSQL+` = $3
				and r.tenant_id = t.tenant_id
				and r.template_id = t.id
				and r.resolved_commit_sha = answer.commit_sha
		`, tenantID, templateID, read, commits, contained); err != nil {
			return fmt.Errorf("write the answers: %w", err)
		}
		return nil
	})
}

// errSyncRecorded rolls back a sync's writes when the sync was already
// recorded, so the recorded revision is read after the rollback.
var errSyncRecorded = errors.New("template sync already recorded")

// recordedSyncRevision is what a sync that can no longer be recorded already
// holds: the revision a completed sync recorded. A sync that is gone went
// with its template.
func (store *Store) recordedSyncRevision(ctx context.Context, revision domain.TemplateRevision, syncID domain.TemplateSyncID) (domain.TemplateRevision, error) {
	var status domain.TemplateSyncState
	var revisionID domain.TemplateRevisionID
	err := store.pool.QueryRow(ctx, `
		select status, coalesce(template_revision_id, '')
		from template_syncs
		where tenant_id = $1
			and id = $2
	`, revision.TenantID, syncID).Scan(&status, &revisionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TemplateRevision{}, templateGone(revision.TemplateID)
	}
	if err != nil {
		return domain.TemplateRevision{}, fmt.Errorf("read template sync %s: %w", syncID, err)
	}
	if status != domain.TemplateSyncStateCompleted {
		return domain.TemplateRevision{}, fmt.Errorf("record template sync %s: it is already %s", syncID, status)
	}
	return store.GetTemplateRevision(ctx, revision.TenantID, revisionID)
}

func (store *Store) GetTemplateRevisionVariables(ctx context.Context, tenantID domain.TenantID, templateRevisionID domain.TemplateRevisionID) ([]domain.TemplateVariable, error) {
	var exists bool
	if err := store.pool.QueryRow(ctx, `
		select exists (
			select 1
			from template_revisions
			where tenant_id = $1
				and id = $2
		)
	`, tenantID, templateRevisionID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check template revision existence: %w", err)
	}
	if !exists {
		return nil, app.ErrNotFound
	}

	return queryRows(ctx, store.pool, "get template revision variables", scanTemplateVariable, `
		select `+strings.Join(templateVariableColumns, ", ")+`
		from template_variables
		where template_revision_id = $1
		order by name
	`, templateRevisionID)
}

func scanTemplateVariable(row pgx.Row) (domain.TemplateVariable, error) {
	var variable domain.TemplateVariable
	err := row.Scan(
		&variable.TemplateRevisionID,
		&variable.Name,
		&variable.TypeExpression,
		&variable.Description,
		&variable.Required,
		&variable.HasDefault,
		&variable.Sensitive,
		&variable.HasValidation,
	)
	return variable, err
}

// ListTemplateRevisionsByID returns the tenant's revisions among ids, in no
// particular order. An id the tenant has no revision for is left out.
func (store *Store) ListTemplateRevisionsByID(ctx context.Context, tenantID domain.TenantID, ids []domain.TemplateRevisionID) ([]domain.TemplateRevision, error) {
	return queryRows(ctx, store.pool, "list template revisions by id", scanTemplateRevision, `
		select`+templateRevisionColumns+`
		from template_revisions
		where tenant_id = $1
			and id = any($2)
	`, tenantID, ids)
}

// CreateTemplate stores the template unless its repository and root path
// already have one, and returns the stored template.
func (store *Store) CreateTemplate(ctx context.Context, template domain.Template) (domain.Template, error) {
	return createTemplate(ctx, store.pool, template)
}

// createTemplate inserts, or finds, the template by its repository and root
// path rather than its id: ids are minted, not derived from the source, so the
// path is what makes two registrations one template, whatever ref each names.
// The template found keeps the ref it follows, unless it has no revision yet
// and no sync under way: then its ref never synced (a mistyped branch, say),
// and registering it again on another ref is the retry, so it takes that ref.
// A concurrent register of the same path waits on this insert's unique index
// entry, then finds the row once it commits.
func createTemplate(ctx context.Context, exec pgxExecutor, template domain.Template) (domain.Template, error) {
	if template.ID == "" {
		return domain.Template{}, errors.New("create template: id is required")
	}
	if _, err := exec.Exec(ctx, `
		insert into templates (id, tenant_id, repo_owner, repo_name, source_ref, root_path, created_at, updated_at)
		values ($1, $2, $3, $4, $5, $6, coalesce($7::timestamptz, now()), coalesce($7::timestamptz, now()))
		on conflict (tenant_id, repo_owner, repo_name, root_path) do update
		set source_ref = excluded.source_ref, updated_at = now()
		where templates.latest_template_revision_id is null
			and not exists (
				select 1 from template_syncs s
				where s.tenant_id = templates.tenant_id
					and s.template_id = templates.id
					and s.status in ('pending', 'running')
			)
	`,
		template.ID,
		template.TenantID,
		template.RepoOwner,
		template.RepoName,
		template.SourceRef,
		template.RootPath,
		nullTime(template.CreatedAt),
	); err != nil {
		return domain.Template{}, fmt.Errorf("create template: %w", err)
	}

	stored, err := scanTemplate(exec.QueryRow(ctx, selectTemplatesSQL+`
		where st.tenant_id = $1
			and st.repo_owner = $2
			and st.repo_name = $3
			and st.root_path = $4
	`, template.TenantID, template.RepoOwner, template.RepoName, template.RootPath))
	if err != nil {
		return domain.Template{}, fmt.Errorf("read created template: %w", err)
	}
	return stored, nil
}

// ChangeTemplateRef points the template at another ref of its repository.
func (store *Store) ChangeTemplateRef(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID, sourceRef string) (domain.Template, error) {
	return changeTemplateRef(ctx, store.pool, tenantID, id, sourceRef)
}

// changeTemplateRef moves only the ref: the template keeps its id, its
// revisions and every stack that installed it. No other template can follow
// the new ref: a repository and path is one template.
func changeTemplateRef(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, id domain.TemplateID, sourceRef string) (domain.Template, error) {
	result, err := exec.Exec(ctx, `
		update templates
		set source_ref = $3, updated_at = now()
		where tenant_id = $1 and id = $2
	`, tenantID, id, sourceRef)
	if err != nil {
		return domain.Template{}, fmt.Errorf("change template ref: %w", err)
	}
	if result.RowsAffected() == 0 {
		return domain.Template{}, app.ErrNotFound
	}
	changed, err := selectTemplate(ctx, exec, tenantID, id)
	if err != nil {
		return domain.Template{}, fmt.Errorf("read changed template: %w", err)
	}
	return changed, nil
}

func (store *Store) GetTemplate(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID) (domain.Template, error) {
	template, err := selectTemplate(ctx, store.pool, tenantID, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Template{}, app.ErrNotFound
	}
	if err != nil {
		return domain.Template{}, fmt.Errorf("get template: %w", err)
	}
	return template, nil
}

func selectTemplate(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, id domain.TemplateID) (domain.Template, error) {
	return scanTemplate(exec.QueryRow(ctx, selectTemplatesSQL+`
		where st.tenant_id = $1
			and st.id = $2
	`, tenantID, id))
}

// DeleteTemplate deletes the tenant's template; its revisions, their
// variables and its syncs cascade with it. The stack templates' key refuses
// the delete while any install that isn't destroyed names the template (a
// destroyed install releases it, see recordStackTemplateLifecycle). Because
// the key's check locks and sees concurrent commits, an install racing this
// delete either lands first and refuses it, or finds the template gone.
func (store *Store) DeleteTemplate(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID) error {
	result, err := store.pool.Exec(ctx, `delete from templates where tenant_id = $1 and id = $2`, tenantID, id)
	if foreignKeyViolation(err, "stack_templates_template_id_fkey") {
		return app.ErrTemplateInUse
	}
	if err != nil {
		return fmt.Errorf("delete template: %w", err)
	}
	if result.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

// ListTemplatesPage returns up to limit templates after the cursor,
// newest first.
func (store *Store) ListTemplatesPage(ctx context.Context, tenantID domain.TenantID, after *app.TemplateCursor, limit int) ([]domain.Template, error) {
	afterCreatedAt, afterID, err := keysetAfter("template", after, limit)
	if err != nil {
		return nil, err
	}
	return queryRows(ctx, store.pool, "list templates", scanTemplate, selectTemplatesSQL+`
		where st.tenant_id = $1
			and ($2::timestamptz is null or (st.created_at, st.id) < ($2, $3))
		order by st.created_at desc, st.id desc
		limit $4
	`, tenantID, afterCreatedAt, afterID, limit)
}

// ListAllTemplates reads every tenant's templates, one repository's together,
// for the template poll, which asks each repository once.
func (store *Store) ListAllTemplates(ctx context.Context) ([]domain.Template, error) {
	return queryRows(ctx, store.pool, "list all templates", scanTemplate, selectTemplatesSQL+`
		order by st.repo_owner, st.repo_name, st.id
	`)
}

// keysetAfter unpacks a newest-first page's cursor into the (created_at, id)
// its query reads below. No cursor is a null created_at, which the queries
// read as starting from the newest.
func keysetAfter[ID ~string](label string, after *app.NewestFirstCursor[ID], limit int) (any, ID, error) {
	if limit <= 0 {
		return nil, "", fmt.Errorf("%s page limit must be positive", label)
	}
	if after == nil {
		return nil, "", nil
	}
	return after.CreatedAt, after.ID, nil
}

// selectTemplatesSQL reads templates with their latest revision's name,
// description, tags, commit and subject, and their newest sync. The left
// joins keep a template no sync has produced a revision for, or been
// requested for, yet. The newest sync is one probe of the template_syncs
// index per template.
const selectTemplatesSQL = `
	select
		st.id,
		st.tenant_id,
		st.repo_owner,
		st.repo_name,
		st.source_ref,
		st.root_path,
		tr.name,
		coalesce(tr.description, ''),
		coalesce(tr.tags_json, '[]'::jsonb),
		coalesce(st.latest_template_revision_id, ''),
		coalesce(tr.resolved_commit_sha, ''),
		coalesce(tr.commit_subject, ''),
		st.created_at,
		st.updated_at,
		ls.status,
		ls.source_ref,
		ls.error_summary,
		ls.error_code,
		ls.resolved_commit_sha,
		ls.requested_at,
		ls.completed_at,
		ls.up_to_date
	from templates st
	left join template_revisions tr
		on tr.tenant_id = st.tenant_id
		and tr.id = st.latest_template_revision_id
	left join lateral (
		select
			r.status,
			r.source_ref,
			r.error_summary,
			r.error_code,
			r.resolved_commit_sha,
			r.requested_at,
			r.completed_at,
			r.up_to_date
		from template_syncs r
		where r.template_id = st.id
			and r.tenant_id = st.tenant_id
		order by r.requested_at desc, r.id desc
		limit 1
	) ls on true
`

func scanTemplate(row pgx.Row) (domain.Template, error) {
	var template domain.Template
	var name sql.NullString
	var tagsJSON []byte
	var sync latestTemplateSyncColumns
	if err := row.Scan(
		&template.ID,
		&template.TenantID,
		&template.RepoOwner,
		&template.RepoName,
		&template.SourceRef,
		&template.RootPath,
		&name,
		&template.Description,
		&tagsJSON,
		&template.LatestTemplateRevisionID,
		&template.LatestCommitSHA,
		&template.LatestCommitSubject,
		&template.CreatedAt,
		&template.UpdatedAt,
		&sync.status,
		&sync.sourceRef,
		&sync.errorSummary,
		&sync.errorCode,
		&sync.resolvedCommitSHA,
		&sync.requestedAt,
		&sync.completedAt,
		&sync.upToDate,
	); err != nil {
		return domain.Template{}, err
	}
	template.LatestSync = sync.latestSync()
	template.Name = name.String
	if !name.Valid {
		template.Name = domain.FallbackTemplateName(template.RepoName, template.RootPath)
	}
	tags, err := decodeJSONArray[string](tagsJSON)
	if err != nil {
		return domain.Template{}, fmt.Errorf("unmarshal template tags: %w", err)
	}
	template.Tags = tags
	return template, nil
}

// latestTemplateSyncColumns holds a template's newest-sync columns, every one
// null when no sync has been requested for it.
type latestTemplateSyncColumns struct {
	status            sql.NullString
	sourceRef         sql.NullString
	errorSummary      sql.NullString
	errorCode         sql.NullString
	resolvedCommitSHA sql.NullString
	requestedAt       sql.NullTime
	completedAt       sql.NullTime
	upToDate          sql.NullBool
}

func (columns latestTemplateSyncColumns) latestSync() *domain.LatestTemplateSync {
	if !columns.status.Valid {
		return nil
	}
	return &domain.LatestTemplateSync{
		Status:            domain.TemplateSyncState(columns.status.String),
		SourceRef:         columns.sourceRef.String,
		ErrorSummary:      columns.errorSummary.String,
		ErrorCode:         domain.TemplateSyncErrorCode(columns.errorCode.String),
		ResolvedCommitSHA: columns.resolvedCommitSHA.String,
		RequestedAt:       columns.requestedAt.Time,
		CompletedAt:       columns.completedAt.Time,
		UpToDate:          columns.upToDate.Bool,
	}
}

// ListTemplateRevisionsBySourcePage returns up to limit of one template's
// revisions after the cursor, newest first.
func (store *Store) ListTemplateRevisionsBySourcePage(ctx context.Context, tenantID domain.TenantID, templateID domain.TemplateID, after *app.TemplateRevisionCursor, limit int) ([]domain.TemplateRevision, error) {
	afterCreatedAt, afterID, err := keysetAfter("template revision", after, limit)
	if err != nil {
		return nil, err
	}
	return queryRows(ctx, store.pool, "list template revisions by source", scanTemplateRevision, `
		select`+templateRevisionColumns+`
		from template_revisions
		where tenant_id = $1
			and template_id = $2
			and ($3::timestamptz is null or (created_at, id) < ($3, $4))
		order by created_at desc, id desc
		limit $5
	`, tenantID, templateID, afterCreatedAt, afterID, limit)
}

// CreateStack, CreateTemplateRun and ApproveTemplateRun each make their write
// in a unit of work of its own. The service makes these writes through
// InTx's repository, alongside the writes they commit with; these serve the
// repository ports' other callers.
func (store *Store) CreateStack(ctx context.Context, stack domain.Stack) error {
	return store.InTx(ctx, func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		return repo.CreateStack(ctx, stack)
	})
}

func insertStack(ctx context.Context, tx pgx.Tx, stack domain.Stack) error {
	tagsJSON, err := encodeJSONObject(stack.Tags)
	if err != nil {
		return fmt.Errorf("marshal stack tags: %w", err)
	}

	// A caller that sets no status gets ready, the only one there is.
	status := stack.Status
	if status == "" {
		status = domain.StackStatusReady
	}

	_, err = tx.Exec(ctx, `
		insert into stacks (
			id,
			tenant_id,
			name,
			slug,
			status,
			tags_json,
			created_by,
			created_at
		) values ($1, $2, $3, $4, $5, $6::jsonb, $7, $8)
	`,
		stack.ID,
		stack.TenantID,
		stack.Name,
		stack.Slug,
		string(status),
		tagsJSON,
		stack.CreatedBy,
		stack.CreatedAt,
	)
	if duplicateConstraint(err, "stacks_tenant_id_slug_idx") {
		return app.ErrDuplicateStackSlug
	}
	if err != nil {
		return fmt.Errorf("create stack: %w", err)
	}
	return nil
}

// updateStack reads the stack once it holds it, so change sees every write the
// lock waited for. The lock lets through what only refers to the stack, such as
// a run or an install (holdStack).
func updateStack(ctx context.Context, tx pgx.Tx, tenantID domain.TenantID, stackID domain.StackID, change func(domain.Stack) (domain.Stack, error)) (domain.Stack, error) {
	stack, err := scanStack(tx.QueryRow(ctx, `
		select`+stackColumns+`
		from stacks
		where tenant_id = $1 and id = $2 and deleted_at is null
		for no key update
	`, tenantID, stackID))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Stack{}, app.ErrNotFound
	}
	if err != nil {
		return domain.Stack{}, fmt.Errorf("hold stack: %w", err)
	}
	if stack, err = change(stack); err != nil {
		return domain.Stack{}, err
	}
	tagsJSON, err := encodeJSONObject(stack.Tags)
	if err != nil {
		return domain.Stack{}, fmt.Errorf("marshal stack tags: %w", err)
	}
	_, err = tx.Exec(ctx, `
		update stacks
		set name = $3, slug = $4, tags_json = $5::jsonb
		where tenant_id = $1 and id = $2
	`, tenantID, stackID, stack.Name, stack.Slug, tagsJSON)
	if duplicateConstraint(err, "stacks_tenant_id_slug_idx") {
		return domain.Stack{}, app.ErrDuplicateStackSlug
	}
	if err != nil {
		return domain.Stack{}, fmt.Errorf("write stack: %w", err)
	}
	return stack, nil
}

func (store *Store) GetStack(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) (domain.Stack, error) {
	row := store.pool.QueryRow(ctx, `
		select`+stackColumns+`
		from stacks
		where tenant_id = $1
			and id = $2
			and deleted_at is null
	`, tenantID, stackID)
	stack, err := scanStack(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Stack{}, app.ErrNotFound
	}
	if err != nil {
		return domain.Stack{}, fmt.Errorf("get stack: %w", err)
	}
	return stack, nil
}

// ListStacks is the tenant's stacks, newest first, or with visible only those
// among them. The two lists below take the same visible: nil is every stack,
// and a non-nil set only its stacks, so an empty one is none.
func (store *Store) ListStacks(ctx context.Context, tenantID domain.TenantID, visible []domain.StackID) ([]domain.Stack, error) {
	only, args := visibleOnly("id", visible, []any{tenantID})
	return queryRows(ctx, store.pool, "list stacks", scanStack, `
		select`+stackColumns+`
		from stacks
		where tenant_id = $1
			and deleted_at is null`+only+`
		order by created_at desc, id desc
	`, args...)
}

// visibleLookupLimit is the size of a visible set up to which visibleOnly
// reads the stacks by their ids, and above which it walks the tenant's stacks
// with the set as a hash table. Reading by id costs one index probe per id,
// whatever the tenant's size; the walk costs the rows it passes over, which
// grows with the tenant and shrinks with the set, plus building the hash
// table, and it stops at the page's last row. Measured on 100,000 stacks
// under a generic plan, for a first page of 20 with the visible stacks spread
// evenly: by id 1.2 ms for 50 ids, 2.6 for 200, 8.3 for 1,000, 36 for 10,000
// and 275 for 100,000; the walk 5.6, 1.9, 0.9, 2.0 and 15. The walk's worst
// case is a set of the tenant's oldest stacks, which makes it pass over every
// other row: 13 ms at that size whatever the set, which reading by id costs
// at about 2,000 ids. The tenant-wide list (ListStacks) crosses later, at
// about 5,000: it reads every visible stack, so the walk is a scan of the
// whole tenant, 10 ms at that size, against 4.7 by id for 1,000 ids. At
// 1,000 the two reads together cost the same either way, and the page, the
// one a person waits for, is nine times faster walked (#1077).
const visibleLookupLimit = 1000

// visibleOnly is the condition on column, a stack id, that keeps the stacks
// visible names (ListStacks says what visible means), and the statement's
// arguments with what it reads: with a set, the column in it, as one more
// argument; with nil, no condition and no argument, since pgx refuses one the
// statement doesn't read.
//
// The condition has two shapes, by the set's size (visibleLookupLimit). Up to
// the limit, "column = any($n)": the planner reads each id by the primary
// key. Above it the set goes through a subquery inside coalesce, which the
// planner cannot turn into a join: it builds one hash table of the set and
// tests each row of the tenant's stacks against it, in the order the list
// wants, so a page stops at its last row. Written as "column in (select
// unnest($n))" alone, the subquery becomes a join, and the generic plan,
// made without looking at the values, probes once per id and sorts, which
// for 100,000 ids costs 300 ms; as "$n is null or column = any($n)", the old
// one condition for both cases, it is a walk with the set compared one id at
// a time, which for 10,000 of the tenant's oldest stacks took six seconds.
func visibleOnly(column string, visible []domain.StackID, args []any) (string, []any) {
	if visible == nil {
		return "", args
	}
	set := "$" + strconv.Itoa(len(args)+1)
	args = append(args, visible)
	if len(visible) <= visibleLookupLimit {
		return " and " + column + " = any(" + set + ")", args
	}
	return " and coalesce(" + column + " in (select unnest(" + set + "::text[])), false)", args
}

// stackHasWords keeps the stacks s that have every word of $7, each a LIKE
// pattern, anywhere in the name, the slug or a tag.
const stackHasWords = `
				not exists (
					select 1
					from unnest($7::text[]) as word (pattern)
					where not (
						s.name ilike pattern escape '\'
						or s.slug ilike pattern escape '\'
						or exists (
							select 1
							from jsonb_each_text(s.tags_json) as tag
							where tag.key || ':' || tag.value ilike pattern escape '\'
						)
					)
				)`

// ListStacksPage reads the two parts of the list, the stacks that are running
// and then the others, each from where after puts it, among the stacks
// visible names (see ListStacks). One statement reads both, so no stack moves
// from one to the other in between. The filter sits in each part, before its
// limit, so a page is limit visible stacks, not what is visible of limit.
//
// Which stacks are running is read from the runs, by their status: few are in
// progress among all there are. How the statuses are written decides whether
// Postgres knows that. As a parameter it can't, and as the statuses that don't
// count it guesses a tenth of all runs whenever its statistics hold no
// unfinished one. Either way it then reads every stack, which with a million
// of them makes the page a hundred times slower.
func (store *Store) ListStacksPage(ctx context.Context, tenantID domain.TenantID, visible []domain.StackID, after *app.StackPageCursor, limit int, words []string) ([]app.ListedStack, error) {
	query, args, err := stacksPageQuery(tenantID, visible, after, limit, words)
	if err != nil {
		return nil, err
	}
	return queryRows(ctx, store.pool, "list stack page", scanListedStack, query, args...)
}

// stacksPageQuery is the statement ListStacksPage runs, with its arguments.
func stacksPageQuery(tenantID domain.TenantID, visible []domain.StackID, after *app.StackPageCursor, limit int, words []string) (string, []any, error) {
	if limit <= 0 {
		return "", nil, fmt.Errorf("stack page limit must be positive")
	}
	start := pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true}
	end := pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}
	runningAfter, othersAfter := start, start
	var runningAfterID, othersAfterID domain.StackID
	switch {
	case after == nil:
	case after.Running:
		runningAfter, runningAfterID = pgtype.Timestamptz{Time: after.LastActivityAt, Valid: true}, after.ID
	default:
		runningAfter = end
		othersAfter, othersAfterID = pgtype.Timestamptz{Time: after.LastActivityAt, Valid: true}, after.ID
	}
	patterns := make([]string, 0, len(words))
	for _, word := range words {
		patterns = append(patterns, "%"+escapeLikePattern(word)+"%")
	}
	only, args := visibleOnly("a.stack_id", visible, []any{tenantID, runningAfter, runningAfterID, othersAfter, othersAfterID, limit, patterns})
	return `
		with running as materialized (
			select distinct st.stack_id
			from template_runs r
			join stack_templates st on st.id = r.stack_template_id
			where r.tenant_id = $1
				and r.status in ('queued', 'running', 'approved')
		), page as (
			(
				select a.stack_id, true as is_running, a.last_activity, a.last_activity_at
				from running
				join stack_activity a on a.stack_id = running.stack_id
				join stacks s on s.id = a.stack_id
				where s.deleted_at is null
					and (a.last_activity_at, a.stack_id) < ($2, $3)` + only + `
					and` + stackHasWords + `
				order by a.last_activity_at desc, a.stack_id desc
				limit $6
			)
			union all
			(
				select a.stack_id, false, a.last_activity, a.last_activity_at
				from stack_activity a
				join stacks s on s.id = a.stack_id
				where a.tenant_id = $1
					and s.deleted_at is null
					and (a.last_activity_at, a.stack_id) < ($4, $5)
					and a.stack_id not in (select stack_id from running)` + only + `
					and` + stackHasWords + `
				order by a.last_activity_at desc, a.stack_id desc
				limit $6
			)
			order by is_running desc, last_activity_at desc, stack_id desc
			limit $6
		)
		select` + stackColumns + `, is_running, last_activity, last_activity_at
		from stacks
		join (select stack_id, is_running, last_activity, last_activity_at from page) listed on listed.stack_id = stacks.id
		order by is_running desc, last_activity_at desc, id desc
	`, args, nil
}

func (store *Store) GetStackWithTemplates(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) (app.StackView, error) {
	stack, err := store.GetStack(ctx, tenantID, stackID)
	if err != nil {
		return app.StackView{}, err
	}

	// The runs are read before the templates. What a run did to its template
	// is stored before the run ends, or with it, so a template read after its
	// run was found over shows what that run did. The other way round, a run
	// that ended in between would leave neither itself nor its result.
	latest, err := store.ListLatestTemplateRunsOn(ctx, tenantID, []domain.StackID{stackID})
	if err != nil {
		return app.StackView{}, err
	}
	// An unfinished run is its template's newest: no other starts until it ends.
	active := map[domain.StackTemplateID]*domain.TemplateRun{}
	for i := range latest {
		if !latest[i].Status.Terminal() {
			active[latest[i].StackTemplateID] = &latest[i]
		}
	}

	// The repository returns views with their label fields unset; resolving
	// those needs revision metadata, which is the service's job, not storage's.
	templates, err := queryRows(ctx, store.pool, "get stack templates", func(row pgx.Row) (app.StackTemplateView, error) {
		stackTemplate, err := scanStackTemplate(row)
		return app.StackTemplateView{StackTemplate: stackTemplate, ActiveRun: active[stackTemplate.ID]}, err
	}, `
		select`+stackTemplateColumns+`
		from stack_templates
		where tenant_id = $1
			and stack_id = $2
			and lifecycle != $3
		order by id
	`, tenantID, stackID, domain.StackTemplateDestroyed)
	if err != nil {
		return app.StackView{}, err
	}
	return app.StackView{Stack: stack, Templates: templates}, nil
}

// ListTenantStackTemplates returns every installed template in the tenant that
// is not destroyed, across all of its stacks.
func (store *Store) ListTenantStackTemplates(ctx context.Context, tenantID domain.TenantID) ([]domain.StackTemplate, error) {
	return queryRows(ctx, store.pool, "list tenant stack templates", scanStackTemplate, `
		select`+stackTemplateColumns+`
		from stack_templates
		where tenant_id = $1
			and lifecycle != $2
		order by stack_id, id
	`, tenantID, domain.StackTemplateDestroyed)
}

// ListStackTemplatesOn returns every installed template on the stacks named that
// is not destroyed.
func (store *Store) ListStackTemplatesOn(ctx context.Context, tenantID domain.TenantID, stackIDs []domain.StackID) ([]domain.StackTemplate, error) {
	return queryRows(ctx, store.pool, "list templates on stacks", scanStackTemplate, `
		select`+stackTemplateColumns+`
		from stack_templates
		where tenant_id = $1
			and stack_id = any($2)
			and lifecycle != $3
		order by stack_id, id
	`, tenantID, stackIDs, domain.StackTemplateDestroyed)
}

// ListTemplateRunsByStatus returns the tenant's runs in one status, across all
// of its stack templates, most recent first.
func (store *Store) ListTemplateRunsByStatus(ctx context.Context, tenantID domain.TenantID, status domain.TemplateRunStatus) ([]domain.TemplateRun, error) {
	return queryRows(ctx, store.pool, "list template runs by status", scanTemplateRun, templateRunSelect+`
		where r.tenant_id = $1 and r.status = $2
		order by r.created_at desc, r.id desc
	`, tenantID, status)
}

// newestTemplateRunsSQL reads the newest run of each of tenant $1's stack
// templates among the runs that pass runs, a further condition on n, the run,
// with its leading "and", or none for any run; what follows says which
// templates, st. A template's newest such run is its highest run number, so
// each template is one probe of the run-number index rather than a read and
// sort of every run the tenant has had. A template with no such run finds none.
func newestTemplateRunsSQL(runs string) string {
	return templateRunSelect + `
		where r.tenant_id = $1
			and r.id in (
				select newest.id
				from stack_templates st
				cross join lateral (
					select n.id
					from template_runs n
					where n.tenant_id = st.tenant_id
						and n.stack_template_id = st.id
						` + runs + `
					order by n.run_number desc
					limit 1
				) newest`
}

// ListLatestTemplateRuns returns each stack template's newest run in the
// tenant, one per template that has run at all, whatever the template's
// lifecycle. The attention list reads it to tell a failed plan or apply that
// is still the template's last word from one a later run has superseded.
func (store *Store) ListLatestTemplateRuns(ctx context.Context, tenantID domain.TenantID) ([]domain.TemplateRun, error) {
	return queryRows(ctx, store.pool, "list latest template runs", scanTemplateRun, newestTemplateRunsSQL("")+`
				where st.tenant_id = $1
			)
		order by r.stack_template_id
	`, tenantID)
}

// ListLatestTemplateRunsOn returns each stack template's newest run on the
// stacks named, one per template that has run at all.
func (store *Store) ListLatestTemplateRunsOn(ctx context.Context, tenantID domain.TenantID, stackIDs []domain.StackID) ([]domain.TemplateRun, error) {
	return queryRows(ctx, store.pool, "list latest template runs on stacks", scanTemplateRun, newestTemplateRunsSQL("")+`
				where st.tenant_id = $1 and st.stack_id = any($2)
			)
		order by r.stack_template_id
	`, tenantID, stackIDs)
}

// ListLatestFailedDestroys returns each named stack template's newest destroy
// that failed, one per template that has one. Not its newest destroy: a
// template whose destroy failed can be destroyed again (#576), and while that
// destroy is in flight, or once it is discarded, the failure is still the one
// before it.
func (store *Store) ListLatestFailedDestroys(ctx context.Context, tenantID domain.TenantID, stackTemplateIDs []domain.StackTemplateID) ([]domain.TemplateRun, error) {
	return queryRows(ctx, store.pool, "list latest failed destroys", scanTemplateRun, newestTemplateRunsSQL("and n.operation = $3 and n.status = $4")+`
				where st.tenant_id = $1 and st.id = any($2)
			)
		order by r.stack_template_id
	`, tenantID, stackTemplateIDs, domain.OperationDestroy, domain.TemplateRunFailed)
}

func (store *Store) CreateStackTemplate(ctx context.Context, stackTemplate domain.StackTemplate) error {
	configJSON := domain.ConfigOrEmpty(stackTemplate.InstalledConfigJSON)
	desiredConfigJSON := stackTemplate.DesiredConfigJSON
	if len(desiredConfigJSON) == 0 {
		desiredConfigJSON = configJSON
	}
	key := strings.TrimSpace(stackTemplate.Key)
	if key == "" {
		key = string(stackTemplate.ID)
	}
	desiredTemplateRevisionID := stackTemplate.DesiredTemplateRevisionID

	return store.withTx(ctx, "create stack template", func(tx pgx.Tx) error {
		if err := holdStack(ctx, tx, stackTemplate.TenantID, stackTemplate.StackID); err != nil {
			return err
		}
		// A new install has no pending plan and no last apply: both point at its
		// runs, which come after it.
		_, err := tx.Exec(ctx, `
			insert into stack_templates (
				id,
				tenant_id,
				stack_id,
				key,
				template_id,
				desired_template_revision_id,
				workspace_name,
				installed_config_json,
				desired_config_json,
				created_by,
				lifecycle
			) values ($1, $2, $3, $4, $5, nullif($6, ''), $7, $8::jsonb, $9::jsonb, $10, $11)
		`,
			stackTemplate.ID,
			stackTemplate.TenantID,
			stackTemplate.StackID,
			key,
			stackTemplate.TemplateID,
			desiredTemplateRevisionID,
			stackTemplate.WorkspaceName,
			configJSON,
			desiredConfigJSON,
			stackTemplate.CreatedBy,
			stackTemplate.Lifecycle,
		)
		if duplicateConstraint(err, "stack_templates_active_key_idx") {
			return app.ErrDuplicateStackTemplateKey
		}
		// The template was deleted between the caller reading it and this
		// insert, taking its revisions: the template's key or the desired
		// revision's, whichever Postgres checks first, refuses the install
		// rather than orphan it.
		if foreignKeyViolation(err, "stack_templates_template_id_fkey") ||
			foreignKeyViolation(err, "stack_templates_desired_template_revision_id_fkey") {
			return app.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("create stack template: %w", err)
		}
		return nil
	})
}

func (store *Store) GetTemplateRevision(ctx context.Context, tenantID domain.TenantID, templateRevisionID domain.TemplateRevisionID) (domain.TemplateRevision, error) {
	row := store.pool.QueryRow(ctx, `
		select`+templateRevisionColumns+`
		from template_revisions
		where tenant_id = $1
			and id = $2
	`, tenantID, templateRevisionID)
	templateRevision, err := scanTemplateRevision(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TemplateRevision{}, app.ErrNotFound
	}
	if err != nil {
		return domain.TemplateRevision{}, fmt.Errorf("get template revision: %w", err)
	}
	return templateRevision, nil
}

func (store *Store) GetStackTemplate(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID) (domain.StackTemplate, error) {
	row := store.pool.QueryRow(ctx, `
		select`+stackTemplateColumns+`
		from stack_templates
		where tenant_id = $1
			and id = $2
	`, tenantID, id)
	stackTemplate, scanErr := scanStackTemplate(row)
	if errors.Is(scanErr, pgx.ErrNoRows) {
		return domain.StackTemplate{}, app.ErrNotFound
	}
	if scanErr != nil {
		return domain.StackTemplate{}, fmt.Errorf("get stack template: %w", scanErr)
	}
	return stackTemplate, nil
}

func (store *Store) UpdateStackTemplateConfig(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, configJSON json.RawMessage) (domain.StackTemplate, error) {
	return store.updateStackTemplate(ctx, "update stack template config", tenantID, id, `
		desired_config_json = $3::jsonb
	`, domain.ConfigOrEmpty(configJSON))
}

func (store *Store) UpdateStackTemplateDesiredRevision(ctx context.Context, tenantID domain.TenantID, id domain.StackTemplateID, templateRevisionID domain.TemplateRevisionID, configJSON json.RawMessage) (domain.StackTemplate, error) {
	return store.updateStackTemplate(ctx, "update stack template desired revision", tenantID, id, `
		desired_template_revision_id = $3,
		desired_config_json = $4::jsonb
	`, templateRevisionID, domain.ConfigOrEmpty(configJSON))
}

// updateStackTemplate writes set, a set clause of the caller's whose values
// start at $3, to an install, and returns the install as stored. It is
// ErrNotFound when the tenant has no such install, or its stack is gone.
func (store *Store) updateStackTemplate(ctx context.Context, label string, tenantID domain.TenantID, id domain.StackTemplateID, set string, values ...any) (domain.StackTemplate, error) {
	var stackTemplate domain.StackTemplate
	err := store.withTx(ctx, label, func(tx pgx.Tx) error {
		if err := holdStackOf(ctx, tx, tenantID, id); err != nil {
			return err
		}
		var err error
		stackTemplate, err = scanStackTemplate(tx.QueryRow(ctx, `
			update stack_templates
			set `+set+`
			where tenant_id = $1 and id = $2
			returning`+stackTemplateColumns, append([]any{tenantID, id}, values...)...))
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		return nil
	})
	return stackTemplate, err
}

func (store *Store) CreateTemplateRun(ctx context.Context, run domain.TemplateRun) (int, error) {
	var runNumber int
	err := store.InTx(ctx, func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		var err error
		runNumber, err = repo.CreateTemplateRun(ctx, run)
		return err
	})
	return runNumber, err
}

// createTemplateRun inserts run and returns the run number it was assigned. The
// number is max + 1 within the stack template, computed by the insert itself;
// see migration 0022 for why that needs no counter. A new run has not
// finished, so it is stored without a completion time, and one with no
// creation time is given the time it is stored. It is refused when the stack
// template or its stack is gone, while another run is in flight, and when the
// stack template's lifecycle, as of the commit, doesn't let the run's
// operation start.
func createTemplateRun(ctx context.Context, exec pgxExecutor, run domain.TemplateRun) (int, error) {
	if err := holdStackOf(ctx, exec, run.TenantID, run.StackTemplateID); err != nil {
		return 0, err
	}
	var runNumber int
	err := exec.QueryRow(ctx, `
		insert into template_runs (
			id,
			tenant_id,
			stack_template_id,
			template_revision_id,
			template_id,
			operation,
			source_ref,
			resolved_commit_sha,
			workspace_name,
			config_json,
			backend_type,
			backend_config_hash,
			status,
			trigger_actor,
			created_at,
			auto_approve,
			run_number
		) values (
			$1, $2, $3, nullif($4, ''), nullif($5, ''), $6, $7, $8,
			$9, $10::jsonb, $11, $12, $13, $14, coalesce($15::timestamptz, now()), $16,
			(
				select coalesce(max(run_number), 0) + 1
				from template_runs
				where tenant_id = $2
					and stack_template_id = $3
			)
		)
		returning run_number
	`,
		run.ID,
		run.TenantID,
		run.StackTemplateID,
		run.TemplateRevisionID,
		run.TemplateID,
		run.Operation,
		run.SourceRef,
		run.ResolvedCommitSHA,
		run.WorkspaceName,
		domain.ConfigOrEmpty(run.ConfigJSON),
		run.BackendType,
		run.BackendConfigHash,
		run.Status,
		run.TriggerActor,
		nullTime(run.CreatedAt),
		run.AutoApprove,
	).Scan(&runNumber)
	// The gate against concurrent runs on one stack template: the insert is the
	// check, so there is no window between deciding and writing. See migration
	// 0021 for why it lives here rather than in StartTemplateRun.
	//
	// A losing concurrent insert computed the same run number as the winner, so
	// it can trip the run number index before the in-flight one; which index
	// Postgres checks first is not something to rely on. Either means another
	// run got there first.
	if duplicateConstraint(err, "template_runs_in_flight_idx") || duplicateConstraint(err, "template_runs_run_number_idx") {
		return 0, app.ErrTemplateRunInFlight
	}
	if err != nil {
		return 0, fmt.Errorf("create template run: %w", err)
	}

	// The gate on the stack template's lifecycle, which StartTemplateRun
	// checked on a read a destroy can end after (#904). Read after the
	// insert, which waits out the run before, it sees any destroy that has
	// ended. The row is locked too, the lock an update takes, so a lifecycle
	// write still in flight is waited for and none lands before this run
	// commits: today's writers move the lifecycle only while their own run
	// is in flight, which keeps this one out anyway, but the gate doesn't
	// lean on that.
	//
	// It comes after the insert, not in it: the insert can wait on the run
	// before, whose end then writes this row, so holding the row while
	// waiting would deadlock with that end. A refusal leaves the run
	// inserted for the caller's rollback to take back.
	var lifecycle domain.StackTemplateLifecycle
	err = exec.QueryRow(ctx, `
		select lifecycle
		from stack_templates
		where tenant_id = $1
			and id = $2
		for no key update
	`, run.TenantID, run.StackTemplateID).Scan(&lifecycle)
	if err != nil {
		return 0, fmt.Errorf("read stack template lifecycle: %w", err)
	}
	if !lifecycle.CanRun(run.Operation) {
		return 0, fmt.Errorf("%w: lifecycle is %q", app.ErrStackTemplateNotRunnable, lifecycle)
	}
	return runNumber, nil
}

// templateRunSelect reads a run as domain.TemplateRun has it. A run's step,
// error and counts are its workflow executions', so they are derived here:
//
//   - step is the latest step of the execution that started last, or none if
//     that execution has not started one: an apply between its claim and its
//     first step reads no step, not the plan's last;
//   - the error, and the command it came from, are the latest failed
//     execution's;
//   - the counts are the plan execution's if the run has one, and otherwise
//     the apply's, which an auto-approved run has instead.
//
// Each is a lateral lookup on an indexed key, so a list of runs is still one
// query. Callers append the where clause, and the order for a list.
//
// Who discarded a run is read only from a canceled one: endTemplateRun writes
// the operator who ended a run to the same columns, and that run fails.
const templateRunSelect = `
	select
		r.id,
		r.tenant_id,
		r.stack_template_id,
		coalesce(r.template_revision_id, ''),
		coalesce(r.template_id, ''),
		r.operation,
		r.source_ref,
		r.resolved_commit_sha,
		r.workspace_name,
		r.config_json,
		r.backend_type,
		r.backend_config_hash,
		r.status,
		coalesce(latest_step.step, ''),
		r.trigger_actor,
		r.created_at,
		r.completed_at,
		case when r.status = 'canceled' then r.cancellation_requested_by else '' end,
		coalesce(failed.error_summary, ''),
		coalesce(failed.command_error, ''),
		coalesce(failed.failed_command, ''),
		r.run_number,
		r.auto_approve,
		counts.resource_add,
		counts.resource_change,
		counts.resource_destroy,
		r.plan_changes_state,
		r.plan_changes_total
	from template_runs r
	left join lateral (
		select s.step
		from template_run_workflow_executions e
		left join template_run_step_executions s on s.workflow_execution_id = e.id
		where e.tenant_id = r.tenant_id and e.run_id = r.id
		order by e.id desc, s.id desc nulls last
		limit 1
	) latest_step on true
	left join lateral (
		select e.error_summary, e.command_error, e.failed_command
		from template_run_workflow_executions e
		where e.tenant_id = r.tenant_id and e.run_id = r.id and e.status = 'failed'
		order by e.id desc
		limit 1
	) failed on true
	left join lateral (
		select e.resource_add, e.resource_change, e.resource_destroy
		from template_run_workflow_executions e
		where e.tenant_id = r.tenant_id and e.run_id = r.id
		order by e.phase = 'plan' desc, e.id
		limit 1
	) counts on true
`

// scanTemplateRun scans one row of templateRunSelect.
func scanTemplateRun(row pgx.Row) (domain.TemplateRun, error) {
	var run domain.TemplateRun
	var completedAt sql.NullTime
	var add, change, destroy *int
	var planChangesState *string
	if err := row.Scan(
		&run.ID,
		&run.TenantID,
		&run.StackTemplateID,
		&run.TemplateRevisionID,
		&run.TemplateID,
		&run.Operation,
		&run.SourceRef,
		&run.ResolvedCommitSHA,
		&run.WorkspaceName,
		&run.ConfigJSON,
		&run.BackendType,
		&run.BackendConfigHash,
		&run.Status,
		&run.Step,
		&run.TriggerActor,
		&run.CreatedAt,
		&completedAt,
		&run.DiscardedBy,
		&run.ErrorSummary,
		&run.CommandError,
		&run.FailedCommand,
		&run.RunNumber,
		&run.AutoApprove,
		&add,
		&change,
		&destroy,
		&planChangesState,
		&run.PlanChangesTotal,
	); err != nil {
		return domain.TemplateRun{}, err
	}
	if planChangesState != nil {
		run.PlanChangesState = domain.PlanChangesState(*planChangesState)
	}
	if completedAt.Valid {
		run.CompletedAt = completedAt.Time
	}
	run.PlanSummary = planSummary(add, change, destroy)
	return run, nil
}

// getTemplateRun reads the one run the where clause on r names, wrapping a
// failure in label; no such run is app.ErrNotFound.
func (store *Store) getTemplateRun(ctx context.Context, label, where string, args ...any) (domain.TemplateRun, error) {
	run, err := scanTemplateRun(store.pool.QueryRow(ctx, templateRunSelect+where, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TemplateRun{}, app.ErrNotFound
	}
	if err != nil {
		return domain.TemplateRun{}, fmt.Errorf("%s: %w", label, err)
	}
	return run, nil
}

func (store *Store) GetTemplateRun(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) (domain.TemplateRun, error) {
	return store.getTemplateRun(ctx, "get template run", `
		where r.tenant_id = $1 and r.id = $2
	`, tenantID, runID)
}

// GetTemplateRunInFlight reads the stack template's unfinished run, or
// app.ErrNotFound when every run of it is over. There is at most one:
// template_runs_in_flight_idx (0021) refuses a second. The statuses are
// spelled out, not bound, so the planner can prove that index answers the
// query; they must stay the index predicate's, and so equal to
// domain.TemplateRunStatus.Terminal(), which a test walks.
func (store *Store) GetTemplateRunInFlight(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) (domain.TemplateRun, error) {
	return store.getTemplateRun(ctx, "get template run in flight", `
		where r.tenant_id = $1 and r.stack_template_id = $2
			and r.status not in ('completed', 'failed', 'canceled')
	`, tenantID, stackTemplateID)
}

// planSummary reassembles an execution's counts, which are written together:
// either all three are set or none is.
func planSummary(add, change, destroy *int) *domain.PlanSummary {
	if add == nil || change == nil || destroy == nil {
		return nil
	}
	return &domain.PlanSummary{Add: *add, Change: *change, Destroy: *destroy}
}

// GetTemplateRunByNumber reads a run by the number people see, which is
// unique within its stack template.
func (store *Store) GetTemplateRunByNumber(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID, runNumber int) (domain.TemplateRun, error) {
	return store.getTemplateRun(ctx, "get template run by number", `
		where r.tenant_id = $1 and r.stack_template_id = $2 and r.run_number = $3
	`, tenantID, stackTemplateID, runNumber)
}

// ListTemplateRunsPage returns up to limit runs numbered below
// beforeRunNumber, newest first; 0 starts from the newest. run_number is the
// key because it is unique per stack template (template_runs_run_number_idx)
// and assigned in creation order, so it is that order with an index behind it.
func (store *Store) ListTemplateRunsPage(ctx context.Context, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID, beforeRunNumber, limit int) ([]domain.TemplateRun, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("template run page limit must be positive")
	}
	return queryRows(ctx, store.pool, "list template run page", scanTemplateRun, templateRunSelect+`
		where r.tenant_id = $1 and r.stack_template_id = $2
			and ($3::integer = 0 or r.run_number < $3)
		order by r.run_number desc
		limit $4
	`, tenantID, stackTemplateID, beforeRunNumber, limit)
}

// RecordTemplateRunLog upserts one log's metadata, keyed by its run phase and
// number. The database derives its name, phase, from those two. The same row
// moves from live to complete or lost as the command's output is uploaded or
// given up on.
func (store *Store) RecordTemplateRunLog(ctx context.Context, log domain.TemplateRunLog) error {
	// The object columns are null until the output is in the object store,
	// and lost_reason is null unless the log is lost: the table's checks
	// refuse a row whose state and columns disagree, so a zero value must
	// not be written as though it were real.
	var objectKey, contentType, lostReason *string
	var sizeBytes *int64
	var uploadedAt *time.Time
	if log.State == domain.TemplateRunLogComplete {
		objectKey, contentType = &log.ObjectKey, &log.ContentType
		sizeBytes, uploadedAt = &log.SizeBytes, &log.UploadedAt
	}
	if log.LostReason != "" {
		reason := string(log.LostReason)
		lostReason = &reason
	}
	result, err := store.pool.Exec(ctx, `
		insert into template_run_logs (
			tenant_id,
			run_id,
			run_phase,
			seq,
			command,
			state,
			lost_reason,
			object_key,
			content_type,
			size_bytes,
			uploaded_at
		)
		select $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
		where exists (
			select 1
			from template_runs
			where tenant_id = $1
				and id = $2
		)
		on conflict (tenant_id, run_id, run_phase, seq) do update set
			command = excluded.command,
			state = excluded.state,
			lost_reason = excluded.lost_reason,
			object_key = excluded.object_key,
			content_type = excluded.content_type,
			size_bytes = excluded.size_bytes,
			uploaded_at = excluded.uploaded_at
	`,
		log.TenantID,
		log.RunID,
		log.RunPhase,
		log.Seq,
		log.Command,
		log.State,
		lostReason,
		objectKey,
		contentType,
		sizeBytes,
		uploadedAt,
	)
	if err != nil {
		return fmt.Errorf("record template run log: %w", err)
	}
	if result.RowsAffected() == 0 {
		return app.ErrNotFound
	}
	return nil
}

func (store *Store) GetTemplateRunLog(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID, name string) (domain.TemplateRunLog, error) {
	log, err := scanTemplateRunLog(store.pool.QueryRow(ctx, `
		select`+templateRunLogColumns+`
		from template_run_logs
		where tenant_id = $1
			and run_id = $2
			and name = $3
	`, tenantID, runID, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TemplateRunLog{}, app.ErrNotFound
	}
	if err != nil {
		return domain.TemplateRunLog{}, fmt.Errorf("get template run log: %w", err)
	}
	return log, nil
}

func (store *Store) ListTemplateRunLogs(ctx context.Context, tenantID domain.TenantID, runID domain.TemplateRunID) ([]domain.TemplateRunLog, error) {
	return queryRows(ctx, store.pool, "list template run logs", scanTemplateRunLog, `
		select`+templateRunLogColumns+`
		from template_run_logs
		where tenant_id = $1
			and run_id = $2
		order by case run_phase when 'plan' then 0 else 1 end, seq
	`, tenantID, runID)
}

// scanTemplateRunLog reads one row of templateRunLogColumns. The nullable
// columns come back as the domain's zero values, so a log that is not
// complete carries no object fields and one that is not lost no reason.
func scanTemplateRunLog(row pgx.Row) (domain.TemplateRunLog, error) {
	var log domain.TemplateRunLog
	var objectKey, contentType, lostReason *string
	var sizeBytes *int64
	var uploadedAt *time.Time
	if err := row.Scan(
		&log.TenantID,
		&log.RunID,
		&log.Name,
		&log.RunPhase,
		&log.Seq,
		&log.Command,
		&log.State,
		&lostReason,
		&objectKey,
		&contentType,
		&sizeBytes,
		&uploadedAt,
	); err != nil {
		return domain.TemplateRunLog{}, err
	}
	if lostReason != nil {
		log.LostReason = domain.TemplateRunLogLostReason(*lostReason)
	}
	if objectKey != nil {
		log.ObjectKey = *objectKey
	}
	if contentType != nil {
		log.ContentType = *contentType
	}
	if sizeBytes != nil {
		log.SizeBytes = *sizeBytes
	}
	if uploadedAt != nil {
		log.UploadedAt = *uploadedAt
	}
	return log, nil
}

func (store *Store) ApproveTemplateRun(ctx context.Context, approval domain.TemplateRunApproval) error {
	return store.InTx(ctx, func(ctx context.Context, repo app.TxRepo, _ queue.Enqueuer) error {
		return repo.ApproveTemplateRun(ctx, approval)
	})
}

func approveTemplateRun(ctx context.Context, exec pgxExecutor, approval domain.TemplateRunApproval) error {
	commandTag, err := exec.Exec(ctx, `
		update template_runs
		set status = $1
		where tenant_id = $2
			and id = $3
			and status = $4
	`,
		domain.TemplateRunApproved,
		approval.TenantID,
		approval.RunID,
		domain.TemplateRunWaitingApproval,
	)
	if err != nil {
		return fmt.Errorf("approve template run status: %w", err)
	}
	if commandTag.RowsAffected() == 0 {
		return app.ErrRunNotApprovable
	}

	if _, err := exec.Exec(ctx, `
		insert into template_run_approvals (
			run_id,
			tenant_id,
			approved_by,
			approved_at
		) values ($1, $2, $3, $4)
	`,
		approval.RunID,
		approval.TenantID,
		approval.ApprovedBy,
		approval.ApprovedAt,
	); err != nil {
		return fmt.Errorf("insert template run approval: %w", err)
	}

	return nil
}

func (store *Store) AppendAuditEvent(ctx context.Context, event domain.SecurityAuditEvent) error {
	return appendAuditEvent(ctx, store.pool, event)
}

// appendAuditEvent holds the insert so both the standalone method and the
// transaction-scoped repository share one copy of the SQL.
func appendAuditEvent(ctx context.Context, exec pgxExecutor, event domain.SecurityAuditEvent) error {
	_, err := exec.Exec(ctx,
		`INSERT INTO security_audit_log
			(actor_subject, action, target_user, tenant_id, stack_id, old_role, new_role, outcome, correlation_id, operation, reason, target_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		event.ActorSubject, event.Action, event.TargetUser,
		event.TenantID, event.StackID, event.OldRole, event.NewRole,
		event.Outcome, event.CorrelationID,
		event.Operation, event.Reason, event.TargetID,
	)
	return err
}

// ErrTemplateRunTransition is a status write the run's current state does not
// allow.
var ErrTemplateRunTransition = errors.New("postgres: template run cannot make that transition")

// workflowStatusSources is every status the workflow records, with the
// statuses a run may be in when it does. Waiting, approved and canceled are
// written by the approval flow, never here.
var workflowStatusSources = map[domain.TemplateRunStatus][]domain.TemplateRunStatus{
	domain.TemplateRunRunning:   {domain.TemplateRunQueued},
	domain.TemplateRunCompleted: {domain.TemplateRunRunning},
	domain.TemplateRunFailed: {
		domain.TemplateRunQueued,
		domain.TemplateRunRunning,
		domain.TemplateRunWaitingApproval,
		domain.TemplateRunApproved,
	},
}

// RecordTemplateRunStatus moves a run along its lifecycle, with the run row
// locked. A run already in the status is this write retried after its
// acknowledgement was lost, so it succeeds and changes nothing.
//
// Becoming terminal sets completed_at, drops the run's saved plan, and, for a
// destroy that failed after it began destroying, leaves the stack template
// failed.
//
// The run's workflow execution moves with it: running starts the plan's,
// and becoming terminal ends the input phase's and the step it was on (see
// endWorkflowExecution). A failed run still reads the step it failed on. A
// terminal write from a workflow that no longer carries the run, such as a
// plan failing after its lost FinishPlan acknowledgement, changes nothing.
func (store *Store) RecordTemplateRunStatus(ctx context.Context, input domain.TemplateRunStatusActivityInput) error {
	sources, ok := workflowStatusSources[input.Status]
	if !ok {
		return fmt.Errorf("record template run status: the workflow does not record %q", input.Status)
	}

	return store.withTx(ctx, "record template run status", func(tx pgx.Tx) error {
		var current domain.TemplateRunStatus
		err := tx.QueryRow(ctx, `
			select status
			from template_runs
			where tenant_id = $1
				and id = $2
				and stack_template_id = $3
				and operation = $4
			for update
		`, input.TenantID, input.RunID, input.StackTemplateID, input.Operation).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read template run status: %w", err)
		}
		if current == input.Status {
			return nil
		}
		if !slices.Contains(sources, current) {
			return fmt.Errorf("%w: %q cannot become %q", ErrTemplateRunTransition, current, input.Status)
		}
		if !input.Phase.Valid() {
			return fmt.Errorf("record template run status: unknown phase %q", input.Phase)
		}

		if !input.Status.Terminal() {
			if _, err := tx.Exec(ctx, `
				update template_runs set status = $1 where tenant_id = $2 and id = $3
			`, input.Status, input.TenantID, input.RunID); err != nil {
				return fmt.Errorf("record template run status: %w", err)
			}
			// Running is the only status recorded here, and only the plan
			// workflow records it: an apply claims its run with
			// BeginTemplateApply. The plan's execution starts with it.
			_, err := insertWorkflowExecution(ctx, tx, input.TenantID, input.RunID, input.Phase, input.WorkflowID, domain.TemplateRunExecutionRunning, executionFailure{})
			return err
		}

		carried, err := endWorkflowExecution(ctx, tx, input)
		if err != nil {
			return err
		}
		if !carried {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			update template_runs
			set status = $1, completed_at = coalesce(completed_at, now())
			where tenant_id = $2 and id = $3
		`, input.Status, input.TenantID, input.RunID); err != nil {
			return fmt.Errorf("record template run status: %w", err)
		}
		if input.Status == domain.TemplateRunFailed && input.Operation == domain.OperationDestroy {
			if err := recordInterruptedDestroyLifecycle(ctx, tx, input.TenantID, input.StackTemplateID); err != nil {
				return err
			}
		}
		return releaseRunPlan(ctx, tx, input.TenantID, input.RunID)
	})
}

// releaseRunPlan is what a run becoming terminal does to its saved plan. Its
// key is dropped, so the plan file left in the artifact store can never be
// opened again, whoever holds the file; and the plan stops being the stack
// template's pending plan, so a discarded or failed plan no longer counts as
// reviewed. Every path that makes a run terminal calls it in the same
// transaction.
func releaseRunPlan(ctx context.Context, exec pgxExecutor, tenantID domain.TenantID, runID domain.TemplateRunID) error {
	if _, err := exec.Exec(ctx, `
		update template_runs
		set plan_artifact_dek = null
		where tenant_id = $1 and id = $2
	`, tenantID, runID); err != nil {
		return fmt.Errorf("drop plan key: %w", err)
	}
	if _, err := exec.Exec(ctx, `
		update stack_templates
		set
			pending_plan_run_id = null,
			pending_plan_at = null
		where tenant_id = $1 and pending_plan_run_id = $2
	`, tenantID, runID); err != nil {
		return fmt.Errorf("clear pending plan: %w", err)
	}
	return nil
}

type stackTemplateLastAppliedWriter interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

type stackTemplateLifecycleWriter interface {
	stackTemplateLastAppliedWriter
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// setLastApplied is the set clause that makes template_runs the stack
// template's last apply. Recording the same run again is a write retried
// after its acknowledgement was lost, so it keeps when the run went live.
const setLastApplied = `
	last_applied_run_id = template_runs.id,
	last_applied_at = case when stack_templates.last_applied_run_id = template_runs.id
		then stack_templates.last_applied_at else now() end`

// recordStackTemplateLastApplied makes the run the stack template's live
// state. runStatus is the status the run must be in, so a run that has
// already moved on cannot become live.
func recordStackTemplateLastApplied(ctx context.Context, writer stackTemplateLastAppliedWriter, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID, runID domain.TemplateRunID, runStatus domain.TemplateRunStatus) error {
	commandTag, err := writer.Exec(ctx, `
		update stack_templates
		set `+setLastApplied+`
		from template_runs
		where stack_templates.tenant_id = $1
			and stack_templates.id = $2
			and template_runs.tenant_id = stack_templates.tenant_id
			and template_runs.id = $3
			and template_runs.stack_template_id = stack_templates.id
			and template_runs.operation = $4
			and template_runs.status = $5
	`, tenantID, stackTemplateID, runID, domain.OperationApply, runStatus)
	if err != nil {
		return fmt.Errorf("record stack template last applied: %w", err)
	}
	if commandTag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// recordStackTemplateLifecycle moves an install to lifecycle. A destroyed
// install lets go of its template, so the template can be deleted.
func recordStackTemplateLifecycle(ctx context.Context, writer stackTemplateLastAppliedWriter, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID, lifecycle domain.StackTemplateLifecycle) error {
	commandTag, err := writer.Exec(ctx, `
		update stack_templates
		set lifecycle = $1,
			template_id = case when $1 = $4 then null else template_id end
		where tenant_id = $2
			and id = $3
	`, lifecycle, tenantID, stackTemplateID, domain.StackTemplateDestroyed)
	if err != nil {
		return fmt.Errorf("record stack template lifecycle: %w", err)
	}
	if commandTag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// recordInterruptedDestroyLifecycle leaves an install failed when its destroy
// run ends failed after it began destroying. One that fails before leaves the
// lifecycle as it was: active for a first destroy, which destroyed nothing,
// and failed for a destroy after a failed one, whose damage is still there.
func recordInterruptedDestroyLifecycle(ctx context.Context, writer stackTemplateLifecycleWriter, tenantID domain.TenantID, stackTemplateID domain.StackTemplateID) error {
	var lifecycle domain.StackTemplateLifecycle
	err := writer.QueryRow(ctx, `
		select lifecycle
		from stack_templates
		where tenant_id = $1 and id = $2
		for update
	`, tenantID, stackTemplateID).Scan(&lifecycle)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read interrupted destroy stack template lifecycle: %w", err)
	}
	if lifecycle != domain.StackTemplateDestroying {
		return nil
	}
	return recordStackTemplateLifecycle(ctx, writer, tenantID, stackTemplateID, domain.StackTemplateFailed)
}

// stackTemplateColumns are a stack_templates row's columns in the order
// scanStackTemplate scans them, for a select list or a returning clause. The
// revision and config of the last apply and of the pending plan are their
// runs', read by primary key; with no run they are null, which scans as no
// revision and a nil config.
const stackTemplateColumns = `
	id,
	tenant_id,
	stack_id,
	key,
	coalesce(template_id, '') as template_id,
	coalesce(desired_template_revision_id, '') as desired_template_revision_id,
	coalesce((select r.template_revision_id from template_runs r where r.id = stack_templates.last_applied_run_id), '') as last_applied_template_revision_id,
	workspace_name,
	installed_config_json,
	desired_config_json,
	coalesce(last_applied_run_id, '') as last_applied_run_id,
	(select r.config_json from template_runs r where r.id = stack_templates.last_applied_run_id) as last_applied_config_json,
	last_applied_at,
	coalesce(pending_plan_run_id, '') as pending_plan_run_id,
	coalesce((select r.template_revision_id from template_runs r where r.id = stack_templates.pending_plan_run_id), '') as pending_plan_template_revision_id,
	(select r.config_json from template_runs r where r.id = stack_templates.pending_plan_run_id) as pending_plan_config_json,
	pending_plan_at,
	created_by,
	lifecycle
`

// stackColumns are a stacks row's columns in the order scanStack scans them.
const stackColumns = `
	id,
	tenant_id,
	name,
	slug,
	status,
	tags_json,
	created_by,
	created_at
`

// templateRunLogColumns are a template_run_logs row's columns in the order
// scanTemplateRunLog scans them.
const templateRunLogColumns = `
	tenant_id,
	run_id,
	name,
	run_phase,
	seq,
	command,
	state,
	lost_reason,
	object_key,
	content_type,
	size_bytes,
	uploaded_at
`

// templateVariableColumns are a template_variables row's columns in the
// order scanTemplateVariable scans them and insertTemplateVariables writes
// them.
var templateVariableColumns = []string{
	"template_revision_id",
	"name",
	"type_expression",
	"description",
	"required",
	"has_default",
	"sensitive",
	"has_validation",
}

// templateRevisionColumns are a template_revisions row's columns in the order
// scanTemplateRevision scans them, for a select list or a returning clause.
const templateRevisionColumns = `
	id,
	tenant_id,
	template_id,
	repo_owner,
	repo_name,
	source_ref,
	resolved_commit_sha,
	commit_subject,
	content_hash,
	root_path,
	name,
	description,
	tags_json,
	status,
	created_at,
	in_latest_history
`

func scanStackTemplate(row pgx.Row) (domain.StackTemplate, error) {
	var stackTemplate domain.StackTemplate
	var configJSON []byte
	var desiredConfigJSON []byte
	var lastAppliedConfigJSON []byte
	var lastPlannedConfigJSON []byte
	var lastAppliedAt sql.NullTime
	var lastPlannedAt sql.NullTime

	if err := row.Scan(
		&stackTemplate.ID,
		&stackTemplate.TenantID,
		&stackTemplate.StackID,
		&stackTemplate.Key,
		&stackTemplate.TemplateID,
		&stackTemplate.DesiredTemplateRevisionID,
		&stackTemplate.LastAppliedTemplateRevisionID,
		&stackTemplate.WorkspaceName,
		&configJSON,
		&desiredConfigJSON,
		&stackTemplate.LastAppliedRunID,
		&lastAppliedConfigJSON,
		&lastAppliedAt,
		&stackTemplate.PendingPlanRunID,
		&stackTemplate.PendingPlanTemplateRevisionID,
		&lastPlannedConfigJSON,
		&lastPlannedAt,
		&stackTemplate.CreatedBy,
		&stackTemplate.Lifecycle,
	); err != nil {
		return domain.StackTemplate{}, fmt.Errorf("scan stack template: %w", err)
	}
	stackTemplate.InstalledConfigJSON = configJSON
	stackTemplate.DesiredConfigJSON = desiredConfigJSON
	// A nil scan target stays nil rather than becoming an empty RawMessage, so
	// the state comparisons can tell "never recorded" from "recorded as '{}'".
	if lastAppliedConfigJSON != nil {
		stackTemplate.LastAppliedConfigJSON = lastAppliedConfigJSON
	}
	if lastPlannedConfigJSON != nil {
		stackTemplate.PendingPlanConfigJSON = lastPlannedConfigJSON
	}
	if lastAppliedAt.Valid {
		stackTemplate.LastAppliedAt = lastAppliedAt.Time
	}
	if lastPlannedAt.Valid {
		stackTemplate.PendingPlanAt = lastPlannedAt.Time
	}
	return stackTemplate, nil
}

func scanTemplateRevision(row pgx.Row) (domain.TemplateRevision, error) {
	var templateRevision domain.TemplateRevision
	var tagsJSON []byte

	if err := row.Scan(
		&templateRevision.ID,
		&templateRevision.TenantID,
		&templateRevision.TemplateID,
		&templateRevision.RepoOwner,
		&templateRevision.RepoName,
		&templateRevision.SourceRef,
		&templateRevision.ResolvedCommitSHA,
		&templateRevision.CommitSubject,
		&templateRevision.ContentHash,
		&templateRevision.RootPath,
		&templateRevision.Name,
		&templateRevision.Description,
		&tagsJSON,
		&templateRevision.Status,
		&templateRevision.CreatedAt,
		&templateRevision.InLatestHistory,
	); err != nil {
		return domain.TemplateRevision{}, err
	}
	tags, err := decodeJSONArray[string](tagsJSON)
	if err != nil {
		return domain.TemplateRevision{}, fmt.Errorf("unmarshal template revision tags: %w", err)
	}
	templateRevision.Tags = tags
	return templateRevision, nil
}

// json.Marshal writes a nil slice or map as null, and the API serves these
// columns as it reads them, so no tags are stored as an empty array or
// object. Rows stored as null before that are read as empty.

// encodeJSONArray is a list as stored: [] for none.
func encodeJSONArray[Item any](items []Item) ([]byte, error) {
	if items == nil {
		items = []Item{}
	}
	return json.Marshal(items)
}

// decodeJSONArray reads a stored list, an empty slice for none.
func decodeJSONArray[Item any](stored []byte) ([]Item, error) {
	var items []Item
	if err := json.Unmarshal(stored, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = []Item{}
	}
	return items, nil
}

// encodeJSONObject is a map as stored: {} for none.
func encodeJSONObject[Value any](values map[string]Value) ([]byte, error) {
	if values == nil {
		values = map[string]Value{}
	}
	return json.Marshal(values)
}

// decodeJSONObject reads a stored map, an empty map for none.
func decodeJSONObject[Value any](stored []byte) (map[string]Value, error) {
	var values map[string]Value
	if err := json.Unmarshal(stored, &values); err != nil {
		return nil, err
	}
	if values == nil {
		values = map[string]Value{}
	}
	return values, nil
}

func scanStack(row pgx.Row) (domain.Stack, error) {
	return scanStackAnd(row)
}

func scanListedStack(row pgx.Row) (app.ListedStack, error) {
	var listed app.ListedStack
	var running bool
	stack, err := scanStackAnd(row, &running, &listed.Activity.Kind, &listed.Activity.At)
	listed.Stack = stack
	if running {
		listed.Activity.Kind = domain.StackRunning
	}
	return listed, err
}

// scanStackAnd scans stackColumns, and whatever a query selects after them into
// more.
func scanStackAnd(row pgx.Row, more ...any) (domain.Stack, error) {
	var stack domain.Stack
	var tagsJSON []byte
	var status string

	if err := row.Scan(append([]any{
		&stack.ID,
		&stack.TenantID,
		&stack.Name,
		&stack.Slug,
		&status,
		&tagsJSON,
		&stack.CreatedBy,
		&stack.CreatedAt,
	}, more...)...); err != nil {
		return domain.Stack{}, err
	}
	stack.Status = domain.StackStatus(status)
	tags, err := decodeJSONObject[string](tagsJSON)
	if err != nil {
		return domain.Stack{}, fmt.Errorf("unmarshal stack tags: %w", err)
	}
	stack.Tags = tags
	return stack, nil
}

func duplicateConstraint(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

func foreignKeyViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == constraint
}

// recordLatestTemplateRevision makes the revision the template's latest,
// unless the template's ref changed after the sync that found it started:
// that sync's revision stays as history, and the ref the template follows now
// decides what is latest. syncRef is the ref the sync ran with, not the
// revision's stored one, since a ref that fast-forwarded onto a commit the
// template already has reuses a revision recorded under the old ref.
//
// It reports whether latest moved: a sync of a commit already recorded still
// found something new when it made that commit latest, as when the template's
// ref fast-forwards onto a commit a feature branch's sync recorded (#747).
func recordLatestTemplateRevision(ctx context.Context, tx pgx.Tx, templateRevision domain.TemplateRevision, syncRef string) (bool, error) {
	moved, err := tx.Exec(ctx, `
		update templates
		set
			latest_template_revision_id = $1,
			updated_at = now()
		where tenant_id = $2
			and id = $3
			and source_ref = $4
			and latest_template_revision_id is distinct from $1
	`,
		templateRevision.ID,
		templateRevision.TenantID,
		templateRevision.TemplateID,
		syncRef,
	)
	if err != nil {
		return false, fmt.Errorf("record latest template revision: %w", err)
	}
	return moved.RowsAffected() > 0, nil
}

// templateGone is the error for a revision whose template no longer
// exists. It wraps app.ErrNotFound, the store's not found, and os.ErrNotExist,
// which the sync activity checks for: the activities package can't import app,
// because the executor shares it and must not carry app's dependencies.
func templateGone(id domain.TemplateID) error {
	return fmt.Errorf("template %s: %w (%w)", id, app.ErrNotFound, os.ErrNotExist)
}

// nullJSON keeps an absent JSON value absent: a resource change with no
// before (a create) is not one whose before is the empty object, so empty
// must not be coerced to '{}' the way domain.ConfigOrEmpty does.
func nullJSON(input json.RawMessage) any {
	if len(input) == 0 {
		return nil
	}
	return input
}

// insertTemplateVariables records a new revision's variables in one COPY, so
// the round trips stay the same however many a template declares. A reused
// revision already has them, so callers write them only on insert.
func insertTemplateVariables(ctx context.Context, tx pgx.Tx, revisionID domain.TemplateRevisionID, variables []domain.TemplateVariable) error {
	rows := make([][]any, len(variables))
	for i, variable := range variables {
		rows[i] = []any{
			revisionID, variable.Name, variable.TypeExpression, variable.Description,
			variable.Required, variable.HasDefault, variable.Sensitive, variable.HasValidation,
		}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"template_variables"}, templateVariableColumns, pgx.CopyFromRows(rows)); err != nil {
		return fmt.Errorf("insert template revision variables: %w", err)
	}
	return nil
}

func insertTemplateRevision(ctx context.Context, tx pgx.Tx, templateRevision domain.TemplateRevision, tagsJSON []byte) (domain.TemplateRevision, bool, error) {
	inserted, err := scanTemplateRevision(tx.QueryRow(ctx, `
		insert into template_revisions (`+templateRevisionColumns+`) values (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
			$11, $12, $13::jsonb, $14, coalesce($15::timestamptz, now()), null
		)
		on conflict (tenant_id, template_id, resolved_commit_sha) do nothing
		returning`+templateRevisionColumns,
		templateRevision.ID,
		templateRevision.TenantID,
		templateRevision.TemplateID,
		templateRevision.RepoOwner,
		templateRevision.RepoName,
		templateRevision.SourceRef,
		templateRevision.ResolvedCommitSHA,
		templateRevision.CommitSubject,
		templateRevision.ContentHash,
		templateRevision.RootPath,
		templateRevision.Name,
		templateRevision.Description,
		tagsJSON,
		templateRevision.Status,
		nullTime(templateRevision.CreatedAt),
	))
	if err == nil {
		return inserted, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.TemplateRevision{}, false, fmt.Errorf("insert template revision: %w", err)
	}

	selected, err := selectTemplateRevisionByIdentity(ctx, tx, templateRevision)
	if err != nil {
		return domain.TemplateRevision{}, false, err
	}
	return selected, false, nil
}

func selectTemplateRevisionByIdentity(ctx context.Context, tx pgx.Tx, templateRevision domain.TemplateRevision) (domain.TemplateRevision, error) {
	selected, err := scanTemplateRevision(tx.QueryRow(ctx, `
		select`+templateRevisionColumns+`
		from template_revisions
		where tenant_id = $1
			and template_id = $2
			and resolved_commit_sha = $3
	`,
		templateRevision.TenantID,
		templateRevision.TemplateID,
		templateRevision.ResolvedCommitSHA,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.TemplateRevision{}, app.ErrNotFound
	}
	if err != nil {
		return domain.TemplateRevision{}, fmt.Errorf("select template revision by identity: %w", err)
	}
	return selected, nil
}

func terminalTemplateSyncState(status domain.TemplateSyncState) bool {
	switch status {
	case domain.TemplateSyncStateCompleted, domain.TemplateSyncStateInvalid, domain.TemplateSyncStateFailed:
		return true
	case domain.TemplateSyncStatePending, domain.TemplateSyncStateRunning:
		return false
	default:
		return false
	}
}

func nullTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}

	return value
}
