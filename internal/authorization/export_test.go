package authorization

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/openfga/openfga/pkg/storage"
)

// NewDatastoreForTest exposes the transaction-aware datastore on its own, so
// the differential test can exercise Write's two paths without booting a server.
func NewDatastoreForTest(pool *pgxpool.Pool) (*Datastore, error) {
	return newDatastore(pool)
}

// OpenOverDatastoreForTest is Open over any datastore, as NewWithDatastore is
// New over one.
func OpenOverDatastoreForTest(ctx context.Context, datastore storage.OpenFGADatastore, storeName string) (*Authorization, error) {
	return overDatastore(ctx, datastore, storeName, (*Authorization).adopt)
}
