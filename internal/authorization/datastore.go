package authorization

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	openfgav1 "github.com/openfga/api/proto/openfga/v1"

	"github.com/openfga/openfga/pkg/storage"
	"github.com/openfga/openfga/pkg/storage/adapter"
	"github.com/openfga/openfga/pkg/storage/postgres"
	"github.com/openfga/openfga/pkg/storage/sqlcommon"
)

// Datastore is OpenFGA's Postgres datastore made safe on the application's
// pool: nothing it does holds one connection while it waits for another, or
// for someone who does. With every connection held that way none comes back,
// and the API deadlocks (#995).
//
// Everything else -- stores, assertions, the changelog, a check's lookup of one
// tuple -- is upstream's, inherited by embedding. What is overridden:
//
//	Write, ReadPage        → run on the transaction in the caller's context,
//	                         which holds a connection already: a tuple write is
//	                         atomic with a domain change, and ListGrants reads
//	                         inside the role-change transaction
//	Read, ReadUsersetTuples,
//	ReadStartingWithUser   → give their connection back before their first row,
//	                         and fail in a way the ListObjects pipeline can't
//	                         take for the caller's cancellation (wholeReads)
//	ReadAuthorizationModel → answers from memory once a model has been read
//	Querier                → keeps OpenFGA's reads on the methods above
//
// A check's reads don't run on the caller's transaction, so Can and CanAll
// refuse to be asked inside one (refuseInTransaction).
type Datastore struct {
	wholeReads // over upstream's Postgres datastore

	// models are the models read so far, by store and model id. A model never
	// changes once written, and a process uses one.
	models sync.Map
}

// newDatastore builds a datastore over an existing pool. The pool is already
// sized by the application, so the datastore must not resize it.
func newDatastore(pool *pgxpool.Pool) (*Datastore, error) {
	if pool == nil {
		return nil, fmt.Errorf("authorization: pool is required")
	}
	inner, err := postgres.NewWithDB(pool, nil, sqlcommon.NewConfig())
	if err != nil {
		return nil, fmt.Errorf("authorization: build datastore: %w", err)
	}
	return &Datastore{wholeReads: wholeReads{inner}}, nil
}

// Write applies a tuple mutation, on the caller's transaction when there is one
// and on its own when there is not.
//
// Both paths are load-bearing. The transactional path is what makes stack
// creation a single commit; the fall-through is what lets
// bootstrap.SeedCatalog write at startup, where no domain transaction exists.
//
//	WithTx(ctx, tx), writes → rows on tx, visible only after the caller commits
//	bare ctx, writes        → upstream's own transaction, committed immediately
func (store *Datastore) Write(
	ctx context.Context,
	storeID string,
	deletes storage.Deletes,
	writes storage.Writes,
	opts ...storage.TupleWriteOption,
) error {
	tx, ok := TxFrom(ctx)
	if !ok {
		return store.OpenFGADatastore.Write(ctx, storeID, deletes, writes, opts...)
	}
	return writeOnTx(ctx, tx, storeID, deletes, writes, storage.NewTupleWriteOptions(opts...), time.Now().UTC())
}

// ReadAuthorizationModel loads a model, from Postgres the first time only. New
// loads the one this process uses, so no request waits for a connection to
// read it.
//
// OpenFGA needs the model for every write and check, and forgets it after a
// week. Everyone who then needs it waits for whoever reads it first. If that
// were a check waiting for a connection, and every connection were held by a
// transaction waiting for the model, none of them would finish.
func (store *Datastore) ReadAuthorizationModel(ctx context.Context, storeID, modelID string) (*openfgav1.AuthorizationModel, error) {
	key := [2]string{storeID, modelID}
	known, _ := store.models.Load(key)
	if model, ok := known.(*openfgav1.AuthorizationModel); ok {
		return model, nil
	}
	model, err := store.OpenFGADatastore.ReadAuthorizationModel(ctx, storeID, modelID)
	if err != nil {
		return nil, err
	}
	store.models.Store(key, model)
	return model, nil
}

// ReadPage reads one page of tuples, on the caller's transaction when there is
// one. The server's Read -- and so ListGrants -- is built on it.
//
//	WithTx(ctx, tx) → query on tx, sees the transaction's uncommitted tuples
//	bare ctx        → upstream's, on the pool
func (store *Datastore) ReadPage(ctx context.Context, storeID string, filter storage.ReadFilter, options storage.ReadPageOptions) ([]*openfgav1.Tuple, string, error) {
	tx, ok := TxFrom(ctx)
	if !ok {
		return store.OpenFGADatastore.ReadPage(ctx, storeID, filter, options)
	}
	return readPageOnTx(ctx, tx, storeID, filter, options)
}

// wholeReads is any OpenFGA datastore with the three reads that answer with an
// iterator made safe on a pool: the rows are read whole before the first is
// handed out (wholeRead), and a read's failure is kept apart from the caller's
// cancellation (readFailed). Datastore is built on it; a test puts it over
// memory to fail a read at will.
type wholeReads struct{ storage.OpenFGADatastore }

func (store wholeReads) Read(ctx context.Context, storeID string, filter storage.ReadFilter, options storage.ReadOptions) (storage.TupleIterator, error) {
	rows, err := store.OpenFGADatastore.Read(ctx, storeID, filter, options)
	return readWhole(ctx, rows, err)
}

func (store wholeReads) ReadUsersetTuples(ctx context.Context, storeID string, filter storage.ReadUsersetTuplesFilter, options storage.ReadUsersetTuplesOptions) (storage.TupleIterator, error) {
	rows, err := store.OpenFGADatastore.ReadUsersetTuples(ctx, storeID, filter, options)
	return readWhole(ctx, rows, err)
}

func (store wholeReads) ReadStartingWithUser(ctx context.Context, storeID string, filter storage.ReadStartingWithUserFilter, options storage.ReadStartingWithUserOptions) (storage.TupleIterator, error) {
	rows, err := store.OpenFGADatastore.ReadStartingWithUser(ctx, storeID, filter, options)
	return readWhole(ctx, rows, err)
}

// ReadUserTuple answers with one row and no iterator, so it needs no
// wholeRead; its failure is kept apart from the caller's cancellation like the
// others', so the layer holds whichever read a list reaches. Not found is an
// answer, not a failure, and stays what upstream's callers test for.
func (store wholeReads) ReadUserTuple(ctx context.Context, storeID string, filter storage.ReadUserTupleFilter, options storage.ReadUserTupleOptions) (*openfgav1.Tuple, error) {
	tuple, err := store.OpenFGADatastore.ReadUserTuple(ctx, storeID, filter, options)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, readFailed(ctx, err)
	}
	return tuple, err
}

// readFailed is a read's error as OpenFGA gets it. The pipeline behind
// ListObjects takes an error that unwraps to a context's for the caller's own
// cancellation: it drops it and answers with the objects found so far (openfga
// v1.23.0, internal/listobjects/pipeline). A read's own timeout is such an
// error while the caller's context is still alive: pgx's connect_timeout fails
// with one that unwraps to context.DeadlineExceeded. So the chain is cut then,
// and the list fails as a failed read must make it; once the caller's context
// has ended it is kept, so the caller still recognises its own cancellation.
func readFailed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	// Not wrapped, on purpose: the chain is what would carry the context error.
	return errors.New("read tuples: " + err.Error())
}

// wholeRead is an iterator that reads every row when it is first asked for one.
//
// Upstream's keeps its connection from its first row until it is asked past its
// last or stopped, and a check that merges several relations keeps each one's
// first row while it asks for the next one's. can_edit is "admin or editor",
// so an admin's check kept the connection its admin row came on and waited for
// another to look for editor; four of those at once stopped a pool of four for
// good. A bigger pool only takes more checks to stop.
//
// The rows wait in memory instead. The model keeps them few: a check follows
// one stack's parent, or one person's roles on the platform. The longest is a
// template catalog's, which has a row for each stack.
type wholeRead struct {
	storage.TupleIterator // upstream's

	mu   sync.Mutex // OpenFGA may stop an iterator while another goroutine reads it
	rows storage.TupleIterator
	err  error
}

func readWhole(ctx context.Context, rows storage.TupleIterator, err error) (storage.TupleIterator, error) {
	if err != nil {
		return nil, readFailed(ctx, err)
	}
	return &wholeRead{TupleIterator: rows}, nil
}

// whole is every row, read on the first call. A read that fails part way
// stays failed: the rows before the failure would pass for all there are, and
// a missing one reads as "not permitted".
func (read *wholeRead) whole(ctx context.Context) (storage.TupleIterator, error) {
	read.mu.Lock()
	defer read.mu.Unlock()
	if read.rows != nil || read.err != nil {
		return read.rows, read.err
	}
	var tuples []*openfgav1.Tuple
	for {
		tuple, err := read.TupleIterator.Next(ctx)
		if errors.Is(err, storage.ErrIteratorDone) {
			read.rows = storage.NewStaticTupleIterator(tuples)
			return read.rows, nil
		}
		if err != nil {
			read.TupleIterator.Stop()
			read.err = readFailed(ctx, err)
			return nil, read.err
		}
		tuples = append(tuples, tuple)
	}
}

func (read *wholeRead) Next(ctx context.Context) (*openfgav1.Tuple, error) {
	rows, err := read.whole(ctx)
	if err != nil {
		return nil, err
	}
	return rows.Next(ctx)
}

func (read *wholeRead) Head(ctx context.Context) (*openfgav1.Tuple, error) {
	rows, err := read.whole(ctx)
	if err != nil {
		return nil, err
	}
	return rows.Head(ctx)
}

// Stop leaves nothing to read. There is no connection to give back: whole did,
// or was never called.
func (read *wholeRead) Stop() {
	read.mu.Lock()
	defer read.mu.Unlock()
	read.rows = storage.NewStaticTupleIterator(nil)
}

// Querier offers OpenFGA no typed-query backend, so its reads go through the
// methods above, which follow the caller's transaction.
//
// Upstream's Postgres returns nil today (v1.23.0), but a querier takes no
// context, so it could never see a pgx.Tx: one inherited from a later release
// would read from the pool and bring back the deadlock described on Datastore.
func (store *Datastore) Querier(openfgav1.ConsistencyPreference) adapter.Querier {
	return nil
}

// Close releases the datastore without closing the pool.
//
// Upstream's Close calls primaryDB.Close() unconditionally, which would shut
// down the application's shared pool -- the one serving every repository, the
// queue and the session store. The pool is borrowed here, not owned, so closing
// it is the caller's business and never ours.
//
// Nothing else is leaked by skipping it: the only other thing upstream's Close
// does is unregister a Prometheus collector, and that collector is created only
// when Config.ExportMetrics is set, which newDatastore does not set.
func (store *Datastore) Close() {}

// Datastore must remain a complete OpenFGA datastore, or it cannot be handed to
// server.WithDatastore.
var (
	_ storage.OpenFGADatastore = (*Datastore)(nil)
	_ storage.OpenFGADatastore = wholeReads{}
)
