// Package pg wraps pgx: pool, migrations, transactions and error mapping.
package pg

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/migrations"
)

type Tx = pgx.Tx

func Connect(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	return pgxpool.New(ctx, dsn)
}

// Migrate applies unapplied migrations/*.sql in name order, each in its own tx.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY)`); err != nil {
		return err
	}
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		if len(name) < 4 || name[len(name)-4:] != ".sql" {
			continue
		}
		sqlText, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		err = WithTx(ctx, pool, func(tx Tx) error {
			// Serialize concurrent starters, then re-check inside the lock.
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727274)`); err != nil {
				return err
			}
			var done bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&done); err != nil || done {
				return err
			}
			if _, err := tx.Exec(ctx, string(sqlText)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations(name) VALUES ($1)`, name)
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

// WithTx runs fn in a transaction; it rolls back on error or panic.
func WithTx(ctx context.Context, pool *pgxpool.Pool, fn func(Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op after commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func IsUniqueViolation(err error) bool     { return pgCode(err) == "23505" }
func IsForeignKeyViolation(err error) bool { return pgCode(err) == "23503" }
func IsCheckViolation(err error) bool      { return pgCode(err) == "23514" }
