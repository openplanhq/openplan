package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/queue"
)

// txRepo is the transaction-scoped subset of Store handed to an InTx callback.
type txRepo struct {
	tx pgx.Tx
}

func (repo *txRepo) CreateStack(ctx context.Context, stack domain.Stack) error {
	return insertStack(ctx, repo.tx, stack)
}

func (repo *txRepo) HoldStack(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID) error {
	return holdStack(ctx, repo.tx, tenantID, stackID)
}

func (repo *txRepo) UpdateStack(ctx context.Context, tenantID domain.TenantID, stackID domain.StackID, change func(domain.Stack) (domain.Stack, error)) (domain.Stack, error) {
	return updateStack(ctx, repo.tx, tenantID, stackID, change)
}

func (repo *txRepo) DeleteStack(ctx context.Context, stack domain.StackDelete) error {
	return deleteStack(ctx, repo.tx, stack)
}

func (repo *txRepo) CreateTemplate(ctx context.Context, template domain.Template) (domain.Template, error) {
	return createTemplate(ctx, repo.tx, template)
}

func (repo *txRepo) ChangeTemplateRef(ctx context.Context, tenantID domain.TenantID, id domain.TemplateID, sourceRef string) (domain.Template, error) {
	return changeTemplateRef(ctx, repo.tx, tenantID, id, sourceRef)
}

func (repo *txRepo) AppendAuditEvent(ctx context.Context, event domain.SecurityAuditEvent) error {
	return appendAuditEvent(ctx, repo.tx, event)
}

// TakePlatformRoleTurn updates the one row 0065 made, so a second transaction
// waits at its own update until this one ends. A table without that row would
// let every change through at once, so finding none is an error.
func (repo *txRepo) TakePlatformRoleTurn(ctx context.Context) error {
	taken, err := repo.tx.Exec(ctx, `update platform_role_turn set changes = changes + 1`)
	if err != nil {
		return fmt.Errorf("take the platform role turn: %w", err)
	}
	if taken.RowsAffected() != 1 {
		return errors.New("take the platform role turn: platform_role_turn has lost its row")
	}
	return nil
}

func (repo *txRepo) CreateTemplateRun(ctx context.Context, run domain.TemplateRun) (int, error) {
	return createTemplateRun(ctx, repo.tx, run)
}

func (repo *txRepo) CreateTemplateSync(ctx context.Context, templateSync domain.TemplateSync) error {
	return createTemplateSync(ctx, repo.tx, templateSync)
}

func (repo *txRepo) ApproveTemplateRun(ctx context.Context, approval domain.TemplateRunApproval) error {
	return approveTemplateRun(ctx, repo.tx, approval)
}

func (repo *txRepo) DiscardTemplateRun(ctx context.Context, discard domain.TemplateRunDiscard) (bool, error) {
	return discardTemplateRun(ctx, repo.tx, discard)
}

func (repo *txRepo) EndTemplateRun(ctx context.Context, end domain.TemplateRunEnd) (bool, error) {
	return endTemplateRun(ctx, repo.tx, end)
}

// txEnqueuer enqueues inside the caller's transaction. This is the entire
// reason the queue is an outbox rather than a message broker: the intent and
// the domain write commit or roll back together, so a crash can never leave
// state written with its intent lost.
type txEnqueuer struct {
	tx    pgx.Tx
	specs *queue.SpecRegistry
}

func (enqueuer *txEnqueuer) Enqueue(ctx context.Context, requests ...queue.Request) error {
	return enqueueRequests(ctx, enqueuer.tx, enqueuer.specs, requests...)
}

// InTx runs fn inside one transaction, giving it a transaction-scoped
// repository, a transaction-bound enqueuer, and a context carrying the
// transaction itself. Returning an error rolls back everything written under
// any of the three.
//
// The context is what extends the unit of work beyond this package. An
// authorization write made under it lands in this same transaction, so a stack
// row and the grant that makes it reachable commit together or not at all.
//
// fn takes a context rather than closing over the caller's on purpose: closing
// over it would compile, pass, and silently leave the tuple committing
// separately, which is the bug this signature exists to prevent.
func (store *Store) InTx(ctx context.Context, fn func(context.Context, app.TxRepo, queue.Enqueuer) error) error {
	return store.withTx(ctx, "unit of work", func(tx pgx.Tx) error {
		return fn(authorization.WithTx(ctx, tx), &txRepo{tx: tx}, &txEnqueuer{tx: tx, specs: store.queueSpecs})
	})
}

// withTx runs fn in one transaction, committing it when fn returns nil and
// rolling it back otherwise; label names the write in begin and commit errors.
// A path that returns nil having written nothing commits nothing.
//
// Read committed is asked for, not left to the database's own default: a
// transaction that waited for a row another one held has to see what that one
// saved, where under repeatable read it would fail instead.
func (store *Store) withTx(ctx context.Context, label string, fn func(pgx.Tx) error) error {
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin %s: %w", label, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit %s: %w", label, err)
	}
	return nil
}
