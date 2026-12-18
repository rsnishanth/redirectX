// Package service holds the link business logic.
package service

import (
	"context"
	"errors"
	"fmt"

	"redirectx/shortcode"
	"redirectx/store"
)

const maxCreateAttempts = 5

// LinkService creates and resolves short links.
type LinkService struct {
	store store.LinkStore
}

// NewLinkService returns a LinkService backed by s.
func NewLinkService(s store.LinkStore) *LinkService {
	return &LinkService{store: s}
}

// Create generates a code for targetURL, retrying on code collisions.
func (s *LinkService) Create(ctx context.Context, targetURL string) (string, error) {
	for i := 0; i < maxCreateAttempts; i++ {
		code, err := shortcode.Generate(shortcode.DefaultLength)
		if err != nil {
			return "", err
		}
		err = s.store.Create(ctx, code, targetURL)
		if err == nil {
			return code, nil
		}
		if !errors.Is(err, store.ErrCodeExists) {
			return "", err
		}
	}
	return "", fmt.Errorf("service: no unique code after %d attempts: %w", maxCreateAttempts, store.ErrCodeExists)
}

// Resolve returns the target URL for code.
func (s *LinkService) Resolve(ctx context.Context, code string) (string, error) {
	return s.store.Get(ctx, code)
}
