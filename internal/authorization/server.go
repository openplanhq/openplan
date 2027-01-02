package authorization

import (
	"context"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/openfga/openfga/pkg/server"
	serverconfig "github.com/openfga/openfga/pkg/server/config"
	"github.com/openfga/openfga/pkg/storage"

	"github.com/vishu42/openplan/internal/migrationlock"
)

// defaultStoreName is the OpenFGA store this application adopts when none is
// named. The name is what bootstrap reconciles against, so it is configuration
// rather than an identifier anyone has to record.
const defaultStoreName = "openplan"

// serverOptions is how every embedded server is built: the api's, a command's
// (Open) and a test's (NewWithDatastore, the model matrix), so that all of them
// answer the same way.
func serverOptions(datastore storage.OpenFGADatastore) []server.OpenFGAServiceV1Option {
	return []server.OpenFGAServiceV1Option{
		server.WithDatastore(datastore),
		// ListObjects decides what a list shows in one question (#1070), so its
		// answer has to be whole. Upstream returns what it has found when its
		// deadline (3 s) or its cap (1,000 objects) is reached, with no error,
		// and a big tenant would get a short list that passed for the whole
		// one. Both are off; checkTimeout is the one limit, as for a check.
		server.WithListObjectsDeadline(0),
		server.WithListObjectsMaxResults(0),
		// The weighted-graph pipeline is the algorithm measured: a tenant's
		// visible stacks in 7 statements whatever its size. The standalone
		// binary runs it by default; the library runs the reverse-expand
		// algorithm unless this flag is on (commands.NewListObjectsQuery).
		// Its reads stay unbounded, as upstream leaves them: the bound it
		// offers is released before a read's iterator is returned, and a read
		// here runs on the first row (wholeRead), so it would reach nothing.
		server.WithExperimentals(serverconfig.ExperimentalPipelineListObjects),
	}
}

// Authorization answers authorization questions against an in-process OpenFGA.
//
// There is no interface over this type. There is one provider and there will
// only ever be one, so a port would buy nothing and cost a layer. Tests
// construct a real Authorization over an in-memory datastore rather than a fake,
// which is why the model's own tier ordering is exercised rather than stubbed.
type Authorization struct {
	server    *server.Server
	store     storage.OpenFGADatastore
	storeID   string
	modelID   string
	closeOnce sync.Once
}

// New starts an embedded OpenFGA over the application's pool and resolves the
// store and authorization model this process will use.
//
// The schema must already be migrated: Migrate is the caller's to run, beside
// the application's own migrations, because it needs a DSN rather than a pool
// and because a constructor that silently migrates hides the one step an
// operator most needs to see.
//
// The pool is borrowed, not owned: Close shuts down the server and datastore
// and leaves the pool to whoever created it, because the application is still
// using it for everything else.
//
// Replicas starting together would each find no store, or no model matching
// this release's, and each create one. Two stores split the tuples between
// the replicas, and either duplicate makes every later start refuse to choose
// (bootstrap). So the store and model are resolved under the schema's
// migration lock, and the replicas take turns: the first creates, the rest
// adopt.
//
//	pool, "openplan" → *Authorization with a resolved store and model
//	nil pool       → nil, error
//	a second call against the same database adopts the same store and model,
//	whether it starts after the first or alongside it
func New(ctx context.Context, pool *pgxpool.Pool, storeName string) (*Authorization, error) {
	return overPool(ctx, pool, storeName, (*Authorization).bootstrap)
}

// Open is New for a command that runs beside the api: it uses the store and
// model the api made, and makes neither. A mistyped store name would otherwise
// get an empty store of its own, where a role is given that the api never
// sees, and a newer image would change the model under a running api.
//
//	a database no openplan started on → ErrNeverStarted
//	no store of that name             → ErrNoStore
//	a store without this model        → ErrOtherVersion
//
// While an api is starting it waits, as a second api would.
func Open(ctx context.Context, pool *pgxpool.Pool, storeName string) (*Authorization, error) {
	return overPool(ctx, pool, storeName, (*Authorization).adopt)
}

// overPool starts the server over pool, with resolve finding the store and
// model under the schema's migration lock.
func overPool(ctx context.Context, pool *pgxpool.Pool, storeName string, resolve func(*Authorization, context.Context, string) error) (*Authorization, error) {
	if pool == nil {
		return nil, fmt.Errorf("authorization: pool is required")
	}
	if err := requireMigratedSchema(ctx, pool); err != nil {
		return nil, err
	}
	datastore, err := newDatastore(pool)
	if err != nil {
		return nil, err
	}
	var auth *Authorization
	err = migrationlock.Hold(ctx, pool.Config().ConnConfig, func() error {
		auth, err = overDatastore(ctx, datastore, storeName, resolve)
		return err
	})
	if err != nil {
		return nil, err
	}
	// Into the datastore's memory, where every later read finds it.
	if _, err := datastore.ReadAuthorizationModel(ctx, auth.storeID, auth.modelID); err != nil {
		auth.Close()
		return nil, fmt.Errorf("authorization: read model: %w", err)
	}
	return auth, nil
}

// NewWithDatastore builds an Authorization over any OpenFGA datastore.
//
// It exists so tests -- in this package and in every package that depends on
// authorization -- can run a real engine over memory.New() instead of a fake.
// That is what makes the missing interface a non-issue: there is nothing to
// stub, because the real thing costs a few microseconds to construct and
// answers from the actual model rather than from a test's idea of it.
//
// Production code calls New, which supplies the transaction-aware Postgres
// datastore.
func NewWithDatastore(ctx context.Context, datastore storage.OpenFGADatastore, storeName string) (*Authorization, error) {
	return overDatastore(ctx, datastore, storeName, (*Authorization).bootstrap)
}

func overDatastore(ctx context.Context, datastore storage.OpenFGADatastore, storeName string, resolve func(*Authorization, context.Context, string) error) (*Authorization, error) {
	if storeName == "" {
		storeName = defaultStoreName
	}
	engine, err := server.NewServerWithOpts(serverOptions(datastore)...)
	if err != nil {
		datastore.Close()
		return nil, fmt.Errorf("authorization: start server: %w", err)
	}
	auth := &Authorization{server: engine, store: datastore}
	if err := resolve(auth, ctx, storeName); err != nil {
		auth.Close()
		return nil, err
	}
	return auth, nil
}

// StoreID and ModelID name what this process resolved at startup. They exist
// for diagnostics: nothing configures them, and nothing else needs them.
func (auth *Authorization) StoreID() string { return auth.storeID }
func (auth *Authorization) ModelID() string { return auth.modelID }

// Close shuts the server down. It is safe to call more than once, because New
// closes on a failed bootstrap and callers also defer it.
func (auth *Authorization) Close() {
	auth.closeOnce.Do(func() {
		auth.server.Close()
		auth.store.Close()
	})
}
