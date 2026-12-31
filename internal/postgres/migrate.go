package postgres

import (
	"context"
	"embed"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vishu42/openplan/internal/migrationlock"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrate applies the application's migrations that have not run yet.
//
// It is safe to call from several processes at once: the whole run, including
// creating schema_migrations, happens under the schema's migration lock, so a
// replica that starts while another is migrating waits and then finds nothing
// left to apply.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	// The pool's config carries the search_path, so the lock is taken for
	// the same schema the migrations write to.
	return migrationlock.Hold(ctx, pool.Config().ConnConfig, func() error {
		return migrate(ctx, pool)
	})
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `
		create table if not exists schema_migrations (
			version text primary key,
			applied_at timestamptz not null default now()
		)
	`); err != nil {
		return fmt.Errorf("create schema migrations table: %w", err)
	}

	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".sql" {
			continue
		}

		version := strings.TrimSuffix(entry.Name(), ".sql")
		sql, err := migrationFiles.ReadFile(path.Join("migrations", entry.Name()))
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}
		if err := applyMigration(ctx, pool, version, string(sql)); err != nil {
			return err
		}
	}

	return nil
}

func applyMigration(ctx context.Context, pool *pgxpool.Pool, version string, sql string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", version, err)
	}
	defer tx.Rollback(ctx)

	var applied bool
	if err := tx.QueryRow(ctx, "select exists (select 1 from schema_migrations where version = $1)", version).Scan(&applied); err != nil {
		return fmt.Errorf("check migration %s: %w", version, err)
	}
	if applied {
		return nil
	}

	// A deferred trigger would hold its events until the commit, and Postgres
	// alters no table that has some waiting. So a migration that updates rows and
	// then alters their table would fail, and only where there are rows.
	if _, err := tx.Exec(ctx, "set constraints all immediate"); err != nil {
		return fmt.Errorf("prepare migration %s: %w", version, err)
	}
	if _, err := tx.Exec(ctx, sql); err != nil {
		return fmt.Errorf("apply migration %s: %w", version, err)
	}
	if _, err := tx.Exec(ctx, "insert into schema_migrations (version) values ($1)", version); err != nil {
		return fmt.Errorf("record migration %s: %w", version, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit migration %s: %w", version, err)
	}

	return nil
}
