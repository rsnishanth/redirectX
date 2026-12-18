package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"redirectx/analytics"
)

// PostgresClickWriter writes click batches to PostgreSQL.
type PostgresClickWriter struct {
	pool *pgxpool.Pool
}

// NewPostgresClickWriter returns a writer backed by pool.
func NewPostgresClickWriter(pool *pgxpool.Pool) *PostgresClickWriter {
	return &PostgresClickWriter{pool: pool}
}

// WriteBatch inserts all clicks in one transaction using COPY.
func (w *PostgresClickWriter) WriteBatch(ctx context.Context, clicks []analytics.Click) error {
	if len(clicks) == 0 {
		return nil
	}
	tx, err := w.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	_, err = tx.CopyFrom(ctx, pgx.Identifier{"clicks"},
		[]string{"code", "clicked_at", "user_agent", "ip_hash"},
		pgx.CopyFromSlice(len(clicks), func(i int) ([]any, error) {
			c := clicks[i]
			return []any{c.Code, c.ClickedAt, c.UserAgent, c.IPHash}, nil
		}))
	if err != nil {
		return fmt.Errorf("store: copy clicks: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}
