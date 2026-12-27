// Package testutil gives tests an isolated Postgres schema and fixtures.
// It needs the compose Postgres running (make up) or TEST_DATABASE_URL.
package testutil

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shoonya0/tomatolive/internal/store/pg"
)

func dsn() string {
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://tomato:tomato@localhost:5432/tomato?sslmode=disable"
}

// NewDB returns a pool bound to a fresh schema with all migrations applied.
func NewDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	schema := "t_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("postgres not reachable (run `make up`): %v", err)
	}
	cfg, _ := pgxpool.ParseConfig(dsn())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 20 // CI Postgres allows 100 connections in total; two packages run at once
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	return pool
}
