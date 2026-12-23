package authorization

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/openfga/openfga/pkg/server/config"
	"github.com/openfga/openfga/pkg/storage/migrate"

	"github.com/vishu42/openplan/internal/migrationlock"
)

// Migrate applies OpenFGA's schema migrations to the application database.
//
// OpenFGA exports RunMigrations precisely for embedders: it runs the same goose
// migrations the `openfga migrate` CLI does, so this process and that command
// can never disagree about what the schema is. It opens its own database/sql
// connection from the DSN rather than borrowing a pgxpool, which is why this
// takes a URL where every other entry point in the package takes a pool.
//
// The timeouts are not optional. A zero PingTimeout makes every ping context
// expire before it is used, and a zero Timeout means the retry policy never
// gives up -- together they hang startup with no error. OpenFGA's own defaults
// are used so this matches what the CLI would do.
//
// RunMigrations is goose.Up with no lock of its own, so the run holds the
// schema's migration lock: api replicas starting together migrate one at a
// time, and the ones that wait find nothing left to apply.
func Migrate(ctx context.Context, databaseURL string) error {
	if databaseURL == "" {
		return fmt.Errorf("authorization: database url is required")
	}
	poolConfig, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return fmt.Errorf("authorization: parse database url: %w", err)
	}
	migrationURL, err := withoutPoolSettings(databaseURL)
	if err != nil {
		return err
	}
	return migrationlock.Hold(ctx, poolConfig.ConnConfig, func() error {
		if err := migrate.RunMigrations(migrate.MigrationConfig{
			Engine:      "postgres",
			URI:         migrationURL,
			Timeout:     config.DefaultDatastorePingRetryMaxElapsedTime,
			PingTimeout: config.DefaultDatastorePingTimeout,
		}); err != nil {
			return fmt.Errorf("authorization: migrate: %w", err)
		}
		return nil
	})
}

// withoutPoolSettings is databaseURL without the settings meant for pgxpool,
// such as pool_max_conns. pgxpool takes them out itself, but the migrations
// connect without it and would send them to Postgres, which refuses the
// connection.
func withoutPoolSettings(databaseURL string) (string, error) {
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		// The cause repeats the URL, password included.
		return "", errors.New("authorization: the database url is not a valid URL")
	}
	// The rest stays as it was written: url.Values would encode a space as
	// "+", which pgx reads as a plus.
	settings := slices.DeleteFunc(strings.Split(parsed.RawQuery, "&"), func(setting string) bool {
		name, _, _ := strings.Cut(setting, "=")
		return strings.HasPrefix(name, "pool_")
	})
	parsed.RawQuery = strings.Join(settings, "&")
	return parsed.String(), nil
}

// requireMigratedSchema fails before the server starts when OpenFGA's tables
// are absent.
//
// New does not migrate, so it depends on a caller having done it. Without this
// check that dependency surfaces as OpenFGA's generic internal error -- the
// underlying "relation \"store\" does not exist" is lost crossing the service
// boundary, so nothing in the failure points at migrations.
//
//	migrated database   → nil
//	empty database      → an error naming Migrate
func requireMigratedSchema(ctx context.Context, pool *pgxpool.Pool) error {
	var migrated bool
	if err := pool.QueryRow(ctx,
		`select to_regclass('public.store') is not null`,
	).Scan(&migrated); err != nil {
		return fmt.Errorf("authorization: check schema: %w", err)
	}
	if !migrated {
		return fmt.Errorf("authorization: schema is not migrated; call Migrate first")
	}
	return nil
}
