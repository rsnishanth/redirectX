// Package db opens the PostgreSQL connection pool and applies migrations.
package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"redirectx/migrations"
)

// NewPool opens a pool, pings the database, and runs the migration.
// The migration uses IF NOT EXISTS, so repeated runs are safe.
func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("db: open pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping: %w", err)
	}
	for _, m := range []string{migrations.CreateLinks, migrations.CreateClicks} {
		if _, err := pool.Exec(ctx, m); err != nil {
			pool.Close()
			return nil, fmt.Errorf("db: migrate: %w", err)
		}
	}
	return pool, nil
}
