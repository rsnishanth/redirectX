package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const uniqueViolation = "23505"

// PostgresLinkStore is a LinkStore backed by PostgreSQL.
type PostgresLinkStore struct {
	pool *pgxpool.Pool
}

// NewPostgres returns a store that uses pool.
func NewPostgres(pool *pgxpool.Pool) *PostgresLinkStore {
	return &PostgresLinkStore{pool: pool}
}

// Create inserts a link, returning ErrCodeExists on a duplicate code.
func (s *PostgresLinkStore) Create(ctx context.Context, code, targetURL string) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO links (code, target_url) VALUES ($1, $2)`, code, targetURL)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return ErrCodeExists
	}
	return err
}

// Get returns the target URL for code, or ErrNotFound.
func (s *PostgresLinkStore) Get(ctx context.Context, code string) (string, error) {
	var target string
	err := s.pool.QueryRow(ctx,
		`SELECT target_url FROM links WHERE code = $1`, code).Scan(&target)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return target, nil
}
