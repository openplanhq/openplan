package authorization_test

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"
	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vishu42/openplan/internal/authorization"
)

// One check reads several relations at once, and the api has few connections
// to read them over. Code that holds one while it waits for another stops for
// good once every connection is held that way (#995). Most of these run on a
// pool of one connection, the fewest pgxpool takes, where the first such wait
// stops at once: with more, it would take several checks overlapping. patience
// is how long each may take, so a check that stops fails its test.

func TestEveryRoleOpensAStackOverOneConnection(t *testing.T) {
	pool := sizedPool(t, 1)
	storeName := newTestStoreName(t)
	auth := authorizationOver(t, pool, storeName)
	stack := stackObject(t, "one")
	checks := []authorization.Check{
		{Relation: authorization.RelationCanView, Object: stack},
		{Relation: authorization.RelationCanOperate, Object: stack},
		{Relation: authorization.RelationCanApprove, Object: stack},
		{Relation: authorization.RelationCanManageAccess, Object: stack},
	}
	// The answers are the model's ladder: view, operate, approve, manage access.
	for _, role := range []struct {
		name string
		held map[authorization.Object][]authorization.Relation
		want []bool
	}{
		{"platform admin", held(authorization.Platform, authorization.RelationAdmin), []bool{true, true, true, true}},
		{"platform admin who is an editor too", held(authorization.Platform, authorization.RelationAdmin, authorization.RelationEditor), []bool{true, true, true, true}},
		{"platform editor", held(authorization.Platform, authorization.RelationEditor), []bool{true, false, false, false}},
		{"platform viewer", held(authorization.Platform, authorization.RelationViewer), []bool{true, false, false, false}},
		{"stack owner", held(stack, authorization.RelationOwner), []bool{true, true, true, true}},
		{"stack approver", held(stack, authorization.RelationApprover), []bool{true, true, true, false}},
		{"stack operator", held(stack, authorization.RelationOperator), []bool{true, true, false, false}},
		{"stack viewer", held(stack, authorization.RelationViewer), []bool{true, false, false, false}},
		{"nobody", nil, []bool{false, false, false, false}},
	} {
		t.Run(role.name, func(t *testing.T) {
			sub := "sub-" + randomHex(t, 8)
			for object, relations := range role.held {
				for _, relation := range relations {
					hold(t, auth, sub, object, relation)
				}
			}
			ctx := patient(t)

			// OpenFGA resolves a check in one of two ways, partly at random and
			// then by which has been quicker, and only one merges reads. A
			// process that has just started all but always tries that one, so
			// several of them do.
			for range 5 {
				fresh := startOver(t, pool, storeName)
				for range 5 {
					answers, err := fresh.CanAll(ctx, sub, checks)

					require.NoError(t, err)
					require.Equal(t, role.want, answers)
				}
			}
		})
	}
}

func TestMoreReadersThanConnectionsAreAllAnswered(t *testing.T) {
	// 40 people opening the same stack as platform admins, the role whose
	// check reads the most, over the 4 connections a small node used to get.
	auth := authorizationOver(t, sizedPool(t, 4), newTestStoreName(t))
	stack := stackObject(t, "one")
	checks := []authorization.Check{
		{Relation: authorization.RelationCanView, Object: stack},
		{Relation: authorization.RelationCanManageAccess, Object: stack},
	}
	hold(t, auth, "ada", authorization.Platform, authorization.RelationAdmin)
	ctx := patient(t)

	results := make([]error, 40)
	var readers sync.WaitGroup
	for reader := range results {
		readers.Go(func() { _, results[reader] = auth.CanAll(ctx, "ada", checks) })
	}
	readers.Wait()

	assert.Equal(t, make([]error, 40), results)
}

func TestTheCatalogIsAnsweredOverOneConnectionHoweverManyStacksItNames(t *testing.T) {
	// The catalog names every stack's members, so someone who holds no role is
	// the longest question: none of the stacks lets them in.
	pool := sizedPool(t, 1)
	storeName := newTestStoreName(t)
	auth := startOver(t, pool, storeName)
	stacks := make([]string, 100)
	for index := range stacks {
		stacks[index] = fmt.Sprintf("stack-%03d", index)
	}
	ctx := patient(t)
	require.NoError(t, auth.Ensure(ctx, catalogGrants(t, stacks...)...))
	catalog := catalogObject(t, "default")

	// Several fresh processes, for the reason TestEveryRoleOpensAStack gives.
	for range 5 {
		fresh := startOver(t, pool, storeName)
		allowed, results := make([]bool, 40), make([]error, 40)
		var readers sync.WaitGroup
		for reader := range results {
			readers.Go(func() {
				allowed[reader], results[reader] = fresh.Can(ctx, "nobody", authorization.RelationCanView, catalog)
			})
		}
		readers.Wait()

		require.Equal(t, make([]error, 40), results)
		require.Equal(t, make([]bool, 40), allowed)
	}
}

// The contract the two above rest on, for each read OpenFGA is answered with
// an iterator: the connection is back in the pool before the first row is out.
func TestAReadGivesItsConnectionBackBeforeItsFirstRow(t *testing.T) {
	pool := sizedPool(t, 1)
	store := newTestDatastore(t, pool)
	storeID := newTestStoreID(t)
	require.NoError(t, store.Write(t.Context(), storeID, nil, storage.Writes{
		{Object: "stack:one", Relation: "viewer", User: "user:alice"},
		{Object: "stack:one", Relation: "viewer", User: "user:bob"},
		{Object: "stack:two", Relation: "viewer", User: "user:alice"},
		{Object: "stack:one", Relation: "viewer", User: "group:eng#member"},
		{Object: "stack:one", Relation: "viewer", User: "group:ops#member"},
	}))
	for name, read := range map[string]struct {
		read func(context.Context) (storage.TupleIterator, error)
		want []string
	}{
		"Read": {func(ctx context.Context) (storage.TupleIterator, error) {
			return store.Read(ctx, storeID, storage.ReadFilter{Object: "stack:one", Relation: "viewer", User: "user:"}, storage.ReadOptions{})
		}, []string{"stack:one#viewer@user:alice", "stack:one#viewer@user:bob"}},
		"ReadUsersetTuples": {func(ctx context.Context) (storage.TupleIterator, error) {
			return store.ReadUsersetTuples(ctx, storeID, storage.ReadUsersetTuplesFilter{Object: "stack:one", Relation: "viewer"}, storage.ReadUsersetTuplesOptions{})
		}, []string{"stack:one#viewer@group:eng#member", "stack:one#viewer@group:ops#member"}},
		"ReadStartingWithUser": {func(ctx context.Context) (storage.TupleIterator, error) {
			return readStartingWithAlice(ctx, store, storeID)
		}, []string{"stack:one#viewer@user:alice", "stack:two#viewer@user:alice"}},
	} {
		t.Run(name, func(t *testing.T) {
			rows, err := read.read(t.Context())
			require.NoError(t, err)
			defer rows.Stop()

			first, err := rows.Head(t.Context())

			require.NoError(t, err)
			assert.Zero(t, pool.Stat().AcquiredConns())
			assert.Contains(t, read.want, tupleString(first))
			assert.ElementsMatch(t, read.want, drain(t, rows))
		})
	}
}

// The reads made safe that way are the ones that answer with an iterator. A
// new one upstream, which a check or a list might start using, fails here the
// day the dependency is bumped rather than in production.
func TestEveryReadThatAnswersWithAnIteratorIsOneTheDatastoreReadsWhole(t *testing.T) {
	iterator := reflect.TypeOf((*storage.TupleIterator)(nil)).Elem()
	datastore := reflect.TypeOf((*storage.OpenFGADatastore)(nil)).Elem()

	var answering []string
	for index := range datastore.NumMethod() {
		method := datastore.Method(index)
		for out := range method.Type.NumOut() {
			if method.Type.Out(out).Implements(iterator) {
				answering = append(answering, method.Name)
				break
			}
		}
	}

	assert.ElementsMatch(t, []string{"Read", "ReadUsersetTuples", "ReadStartingWithUser"}, answering)
}

// The rows read before a failure would pass for all there are, and a role
// that is missing from them reads as "not permitted".
func TestAReadThatFailsPartWayIsAnErrorHoweverOftenItIsAsked(t *testing.T) {
	pool := sizedPool(t, 1)
	store := newTestDatastore(t, pool)
	storeID := newTestStoreID(t)
	require.NoError(t, store.Write(t.Context(), storeID, nil, storage.Writes{
		{Object: "stack:one", Relation: "viewer", User: "user:alice"},
		{Object: "stack:two", Relation: "viewer", User: "user:alice"},
	}))
	// The rows come in the order of their ids, and stack two's holds a
	// condition that can't be decoded.
	_, err := pool.Exec(t.Context(), `update tuple set condition_context = '\xff' where store = $1 and object_id = 'two'`, storeID)
	require.NoError(t, err)
	rows, err := readStartingWithAlice(t.Context(), store, storeID)
	require.NoError(t, err)
	defer rows.Stop()

	for range 2 {
		_, err := rows.Next(t.Context())

		require.Error(t, err)
		assert.NotErrorIs(t, err, storage.ErrIteratorDone)
	}
	assert.Zero(t, pool.Stat().AcquiredConns())
}

// A check that has its answer stops the reads its other goroutines are still
// on. The race detector is what fails this one.
func TestAReadMayBeStoppedWhileItIsRead(t *testing.T) {
	store := newTestDatastore(t, sizedPool(t, 1))
	rows, err := readStartingWithAlice(t.Context(), store, newTestStoreID(t))
	require.NoError(t, err)
	var reading sync.WaitGroup
	reading.Go(func() {
		_, err := rows.Next(t.Context())
		assert.ErrorIs(t, err, storage.ErrIteratorDone)
	})

	rows.Stop()

	reading.Wait()
}

func TestAStoppedReadHasNoRowsLeft(t *testing.T) {
	pool := sizedPool(t, 1)
	store := newTestDatastore(t, pool)
	storeID := newTestStoreID(t)
	require.NoError(t, store.Write(t.Context(), storeID, nil, storage.Writes{{Object: "stack:one", Relation: "viewer", User: "user:alice"}}))
	rows, err := readStartingWithAlice(t.Context(), store, storeID)
	require.NoError(t, err)

	rows.Stop()

	_, err = rows.Next(t.Context())
	assert.ErrorIs(t, err, storage.ErrIteratorDone)
}

// A unit of work holds a connection already, so a check that took another
// would wait on a pool the units of work around it may have emptied. It would
// also be answered from outside the transaction: a role just revoked in it
// would still count.
func TestACheckInsideATransactionIsRefused(t *testing.T) {
	pool := sizedPool(t, 1)
	auth := authorizationOver(t, pool, newTestStoreName(t))
	hold(t, auth, "olive", stackObject(t, "one"), authorization.RelationOwner)
	for name, check := range map[string]func(context.Context) error{
		"Can": func(ctx context.Context) error {
			_, err := auth.Can(ctx, "olive", authorization.RelationCanView, stackObject(t, "one"))
			return err
		},
		"CanAll": func(ctx context.Context) error {
			_, err := auth.CanAll(ctx, "olive", []authorization.Check{{Relation: authorization.RelationCanView, Object: stackObject(t, "one")}})
			return err
		},
		"ListObjects": func(ctx context.Context) error {
			_, err := auth.ListObjects(ctx, "olive", authorization.RelationCanView, authorization.TypeStack)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := patient(t)
			tx, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer tx.Rollback(context.Background())

			err = check(authorization.WithTx(ctx, tx))

			require.ErrorContains(t, err, "inside a transaction")
		})
	}
}

// What a unit of work does with tuples runs on the connection it holds, so it
// finishes over a pool of one.
func TestTupleReadsAndWritesInsideATransactionNeedNoSecondConnection(t *testing.T) {
	pool := sizedPool(t, 1)
	auth := authorizationOver(t, pool, newTestStoreName(t))
	stack := stackObject(t, "one")
	hold(t, auth, "olive", stack, authorization.RelationOwner)
	ctx := patient(t)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(context.Background())
	inTx := authorization.WithTx(ctx, tx)

	// OpenFGA reads tuples under a context that never ends, so a read that asked
	// for a second connection would wait past the test's own limit.
	stuck := time.AfterFunc(2*patience, func() { panic("a transaction waits for a second connection") })
	defer stuck.Stop()

	require.NoError(t, auth.Grant(inTx, newGrant(t, "vera", "one", authorization.RelationViewer)))
	require.NoError(t, auth.Revoke(inTx, newGrant(t, "olive", "one", authorization.RelationOwner)))
	granted, err := auth.ListGrants(inTx, stack)
	require.NoError(t, err)
	require.NoError(t, auth.RevokeAll(inTx, stack))
	left, err := auth.ListGrants(inTx, stack)
	require.NoError(t, err)

	assert.Equal(t, []string{"user:vera viewer stack:one"}, render(granted))
	assert.Empty(t, left)
}

// The other side of the same transaction: a check outside it waits for the
// connection it holds, and must not hold up what it does meanwhile. OpenFGA
// has everyone who needs the model wait for whoever reads it first, so a check
// reading it over the pool would. The first use of a process stands for the
// one a week in, when OpenFGA forgets the model.
func TestAWriteInsideATransactionDoesNotWaitForACheckWaitingForItsConnection(t *testing.T) {
	asked := make(acquireStarts, 1)
	pool := sizedPool(t, 1, func(config *pgxpool.Config) { config.ConnConfig.Tracer = asked })
	auth := startOver(t, pool, newTestStoreName(t))
	ctx := patient(t)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(context.Background())
	<-asked // by New and by the transaction
	checked := make(chan error, 1)
	go func() {
		_, err := auth.Can(ctx, "vera", authorization.RelationCanManagePlatformAccess, authorization.Platform)
		checked <- err
	}()
	<-asked // the check now waits for the transaction's connection

	granted := auth.Grant(authorization.WithTx(ctx, tx), newGrant(t, "vera", "one", authorization.RelationViewer))

	require.NoError(t, granted)
	require.NoError(t, tx.Commit(ctx))
	assert.NoError(t, <-checked)
}

// A check with no answer after 30 seconds is an error. It must not be read as
// "not permitted" either: here the reads that find no role answer, and the one
// that would find the platform's reach, the stack's parent, never does.
// @openspec backend/auth/roles#a-check-without-an-answer
func TestACheckThatRunsOutOfTimeIsAnErrorNotADenial(t *testing.T) {
	for name, check := range map[string]func(context.Context, *authorization.Authorization) (bool, error){
		"Can": func(ctx context.Context, auth *authorization.Authorization) (bool, error) {
			return auth.Can(ctx, "ada", authorization.RelationCanView, stackObject(t, "one"))
		},
		"CanAll": func(ctx context.Context, auth *authorization.Authorization) (bool, error) {
			answers, err := auth.CanAll(ctx, "ada", []authorization.Check{{Relation: authorization.RelationCanView, Object: stackObject(t, "one")}})
			return len(answers) > 0, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				auth, err := authorization.NewWithDatastore(t.Context(), slowParents{memory.New(), time.Hour}, "openplan")
				require.NoError(t, err)
				defer auth.Close()
				// Longer than a check may take, on the test's fake clock, so
				// one with no limit of its own fails here instead of hanging.
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				asked := time.Now()

				answered, err := check(ctx, auth)

				require.Error(t, err)
				assert.False(t, answered)
				assert.Equal(t, 30*time.Second, time.Since(asked))
			})
		})
	}
}

// The limit is for one batch, so a long list, such as every stack in a tenant,
// may take longer than that in all.
func TestAListOfChecksMayTakeLongerThanOneOfItsBatches(t *testing.T) {
	// 51 checks are a batch of 50 and one of 1, each waiting 20 seconds.
	checks, _ := alternatingViewOperateChecks(t, stackObject(t, "one"), 51)
	synctest.Test(t, func(t *testing.T) {
		auth, err := authorization.NewWithDatastore(t.Context(), slowParents{memory.New(), 20 * time.Second}, "openplan")
		require.NoError(t, err)
		defer auth.Close()
		asked := time.Now()

		answers, err := auth.CanAll(t.Context(), "nobody", checks)

		require.NoError(t, err)
		assert.Equal(t, make([]bool, 51), answers)
		assert.Equal(t, 40*time.Second, time.Since(asked))
	})
}

// slowParents is a datastore that takes wait to look up an object's parent.
type slowParents struct {
	storage.OpenFGADatastore
	wait time.Duration
}

func (store slowParents) Read(ctx context.Context, storeID string, filter storage.ReadFilter, options storage.ReadOptions) (storage.TupleIterator, error) {
	rows, err := store.OpenFGADatastore.Read(ctx, storeID, filter, options)
	return slowRows{rows, store.wait}, err
}

type slowRows struct {
	storage.TupleIterator
	wait time.Duration
}

func (rows slowRows) Next(ctx context.Context) (*openfgav1.Tuple, error) {
	select {
	case <-time.After(rows.wait):
		return rows.TupleIterator.Next(ctx)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// acquireStarts hears each time someone asks a pool for a connection.
type acquireStarts chan struct{}

func (starts acquireStarts) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	select {
	case starts <- struct{}{}:
	default: // one is waiting to be heard already
	}
	return ctx
}

func (acquireStarts) TraceAcquireEnd(context.Context, *pgxpool.Pool, pgxpool.TraceAcquireEndData) {}

// A pool takes its tracer only as one of queries.
func (acquireStarts) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (acquireStarts) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// sizedPool is testPool with at most size connections.
func sizedPool(t *testing.T, size int32, configure ...func(*pgxpool.Config)) *pgxpool.Pool {
	t.Helper()
	config := testPool(t).Config()
	config.MaxConns = size
	for _, set := range configure {
		set(config)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	require.NoError(t, err)
	// Closing waits for every connection to come back, so one that never does
	// is a failure here too.
	t.Cleanup(func() {
		closed := make(chan struct{})
		go func() { pool.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(patience):
			t.Error("a connection was never given back to the pool")
		}
	})
	return pool
}

// patient is a context that ends when patience runs out, or the test does.
func patient(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	t.Cleanup(cancel)
	return ctx
}

// startOver starts authorization over pool. New waits for a connection however
// long it takes, so it is given up on here.
func startOver(t *testing.T, pool *pgxpool.Pool, storeName string) *authorization.Authorization {
	t.Helper()
	done := make(chan started, 1)
	go func() {
		auth, err := authorization.New(t.Context(), pool, storeName)
		done <- started{auth, err}
	}()
	return receive(t, done)
}

// authorizationOver is authorization over pool, in a store that knows stack
// one, linked to the platform.
func authorizationOver(t *testing.T, pool *pgxpool.Pool, storeName string) *authorization.Authorization {
	t.Helper()
	auth := startOver(t, pool, storeName)
	parent, err := authorization.NewStructuralRelationship(authorization.PlatformSubject, stackObject(t, "one"), authorization.RelationParent)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(patient(t), parent))
	return auth
}

func held(object authorization.Object, relations ...authorization.Relation) map[authorization.Object][]authorization.Relation {
	return map[authorization.Object][]authorization.Relation{object: relations}
}

// hold gives sub relation on object.
func hold(t *testing.T, auth *authorization.Authorization, sub string, object authorization.Object, relation authorization.Relation) {
	t.Helper()
	subject, err := authorization.SubjectFromOIDCSub(sub)
	require.NoError(t, err)
	role, err := authorization.NewGrant(subject, object, relation)
	require.NoError(t, err)
	require.NoError(t, auth.Grant(patient(t), role))
}

// readStartingWithAlice reads the stacks alice views, in the order of their ids.
func readStartingWithAlice(ctx context.Context, store *authorization.Datastore, storeID string) (storage.TupleIterator, error) {
	return store.ReadStartingWithUser(ctx, storeID, storage.ReadStartingWithUserFilter{
		ObjectType: "stack", Relation: "viewer", UserFilter: []*openfgav1.ObjectRelation{{Object: "user:alice"}},
	}, storage.ReadStartingWithUserOptions{})
}

func drain(t *testing.T, rows storage.TupleIterator) []string {
	t.Helper()
	var tuples []string
	for {
		row, err := rows.Next(t.Context())
		if err != nil {
			require.ErrorIs(t, err, storage.ErrIteratorDone)
			return tuples
		}
		tuples = append(tuples, tupleString(row))
	}
}

func tupleString(row *openfgav1.Tuple) string {
	key := row.GetKey()
	return key.GetObject() + "#" + key.GetRelation() + "@" + key.GetUser()
}
