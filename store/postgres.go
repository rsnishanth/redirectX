package store

import (
	"context"
	"errors"
	"time"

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
func (s *PostgresLinkStore) Create(ctx context.Context, link Link) error {
	createdAt := link.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	var expiresAt *time.Time
	if !link.ExpiresAt.IsZero() {
		t := link.ExpiresAt.UTC()
		expiresAt = &t
	}
	_, err := s.pool.Exec(ctx,
		`INSERT INTO links (code, target_url, created_at, expires_at) VALUES ($1, $2, $3, $4)`,
		link.Code, link.TargetURL, createdAt, expiresAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return ErrCodeExists
	}
	return err
}

// Get returns the link for code, or ErrNotFound.
func (s *PostgresLinkStore) Get(ctx context.Context, code string) (Link, error) {
	var (
		link      Link
		expiresAt *time.Time
	)
	err := s.pool.QueryRow(ctx,
		`SELECT code, target_url, created_at, expires_at FROM links WHERE code = $1`, code).
		Scan(&link.Code, &link.TargetURL, &link.CreatedAt, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, ErrNotFound
	}
	if err != nil {
		return Link{}, err
	}
	link.CreatedAt = link.CreatedAt.UTC()
	if expiresAt != nil {
		link.ExpiresAt = expiresAt.UTC()
	}
	return link, nil
}

// Delete removes the link for code, or returns ErrNotFound if no row existed.
func (s *PostgresLinkStore) Delete(ctx context.Context, code string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM links WHERE code = $1`, code)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
