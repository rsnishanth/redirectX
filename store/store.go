package store

import (
	"context"
	"errors"
)

var (
	// ErrNotFound is returned when a code has no link.
	ErrNotFound = errors.New("store: link not found")
	// ErrCodeExists is returned when creating a code that is already taken.
	ErrCodeExists = errors.New("store: code already exists")
)

// LinkStore persists short links.
type LinkStore interface {
	Create(ctx context.Context, code, targetURL string) error
	Get(ctx context.Context, code string) (string, error)
}
