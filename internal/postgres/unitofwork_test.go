package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/app"
	"github.com/vishu42/openplan/internal/authorization"
	"github.com/vishu42/openplan/internal/domain"
	"github.com/vishu42/openplan/internal/postgres"
	"github.com/vishu42/openplan/internal/postgres/postgrestest"
	"github.com/vishu42/openplan/internal/queue"
)

// InTx's contract is that the repository writes, the enqueued work and any
// write made through the transaction its context carries (how an OpenFGA
// tuple write joins the unit, see authorization.WithTx) commit or roll back
// together. Each test makes all three kinds of write and checks one of them.
//
// The authorization write here goes through authorization.TxFrom directly,
// into a table of the test's own: a real tuple write needs OpenFGA's schema,
// which authorization.New looks for in public, not in a test's schema. That
// OpenFGA's write path uses the transaction TxFrom returns is the
// authorization package's differential test to guard.

// keyedKind is a reconcile kind whose resource key is the payload's "key".
const keyedKind queue.Kind = "keyed"

// jobKind is a job kind keyed the same way.
const jobKind queue.Kind = "job"

func payloadKey(payload json.RawMessage) (string, error) {
	var body struct{ Key string }
	err := json.Unmarshal(payload, &body)
	return body.Key, err
}

// queueStore is a fixture whose store can enqueue keyedKind and jobKind.
func queueStore(t *testing.T) fixture {
	t.Helper()
	pool := postgrestest.MigratedPool(t)
	specs, err := queue.NewSpecRegistry(
		queue.Spec{Kind: keyedKind, Mode: queue.ModeReconcile, Key: payloadKey},
		queue.Spec{Kind: jobKind, Mode: queue.ModeJob, Key: payloadKey},
	)
	require.NoError(t, err)
	f := fixture{t: t, pool: pool, store: postgres.NewStore(pool, postgres.WithQueueSpecs(specs))}
	f.exec(`create table authorization_marker (subject text)`)
	return f
}

// unitOfWork runs InTx writing a stack, a work item and an authorization
// marker, then returns result.
func unitOfWork(f fixture, result error) error {
	return f.store.InTx(f.t.Context(), func(ctx context.Context, repo app.TxRepo, enqueuer queue.Enqueuer) error {
		require.NoError(f.t, repo.CreateStack(ctx, domain.Stack{
			ID: "stack-1", TenantID: tenantA, Name: "web", Slug: "web", CreatedBy: "user-1", CreatedAt: time.Now(),
		}))
		require.NoError(f.t, enqueuer.Enqueue(ctx, queue.Request{
			Kind: keyedKind, Payload: json.RawMessage(`{"key": "stack-1"}`), TenantID: string(tenantA),
		}))
		tx, ok := authorization.TxFrom(ctx)
		require.True(f.t, ok, "InTx's context carries no transaction")
		_, err := tx.Exec(ctx, `insert into authorization_marker values ('user-1')`)
		require.NoError(f.t, err)
		return result
	})
}

var errLaterStep = errors.New("a later step of the unit failed")

func TestInTxReturnsTheErrorTheUnitFailedWith(t *testing.T) {
	t.Parallel()
	f := queueStore(t)

	err := unitOfWork(f, errLaterStep)

	assert.ErrorIs(t, err, errLaterStep)
}

func TestInTxRollsBackTheRepositoryWritesOfAFailedUnit(t *testing.T) {
	t.Parallel()
	f := queueStore(t)

	_ = unitOfWork(f, errLaterStep)

	assert.Equal(t, 0, f.count(`select count(*) from stacks`))
}

func TestInTxRollsBackTheWorkAFailedUnitEnqueued(t *testing.T) {
	t.Parallel()
	f := queueStore(t)

	_ = unitOfWork(f, errLaterStep)

	assert.Equal(t, 0, f.count(`select count(*) from work_queue`))
}

func TestInTxRollsBackTheAuthorizationWritesOfAFailedUnit(t *testing.T) {
	t.Parallel()
	f := queueStore(t)

	_ = unitOfWork(f, errLaterStep)

	assert.Equal(t, 0, f.count(`select count(*) from authorization_marker`))
}

func TestInTxCommitsEveryWriteOfASucceededUnit(t *testing.T) {
	t.Parallel()
	f := queueStore(t)

	require.NoError(t, unitOfWork(f, nil))

	assert.Equal(t, 1, f.count(`select count(*) from stacks`))
	assert.Equal(t, 1, f.count(`select count(*) from work_queue`))
	assert.Equal(t, 1, f.count(`select count(*) from authorization_marker`))
}
