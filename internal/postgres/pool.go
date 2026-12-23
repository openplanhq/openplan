package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maxConnections is how many connections one api opens at most, when its URL
// doesn't say. pgxpool's own default follows the node's CPUs, which have
// nothing to do with what Postgres can take: 4 on a small node, 64 on a big one.
const maxConnections = 10

// NewPool opens the pool that serves everything the api does in Postgres,
// authorization included. databaseURL may set pgxpool's own settings, such as
// pool_max_conns.
func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	// pgxpool takes its settings out of the config it returns, so whether the
	// URL sized the pool shows only in one parsed without it.
	connection, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if _, sized := connection.RuntimeParams["pool_max_conns"]; !sized {
		config.MaxConns = maxConnections
	}
	return pgxpool.NewWithConfig(ctx, config)
}
