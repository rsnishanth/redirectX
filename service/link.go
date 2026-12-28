// Package service holds the link business logic.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"redirectx/shortcode"
	"redirectx/store"
)

const maxCreateAttempts = 5

// ErrAnalyticsUnavailable is returned when click analytics storage is not configured.
var ErrAnalyticsUnavailable = errors.New("service: click analytics unavailable")

// CreateInput holds parameters for creating a short link.
type CreateInput struct {
	URL        string
	CustomCode string
	TTL        time.Duration
}

// LinkStats combines a link record with its aggregated click analytics.
type LinkStats struct {
	Link  store.Link
	Stats store.ClickStats
}

// LinkService creates, resolves, inspects, and deletes short links.
type LinkService struct {
	store  store.LinkStore
	clicks store.ClickReader
	now    func() time.Time
}

// NewLinkService returns a LinkService backed by s.
func NewLinkService(s store.LinkStore) *LinkService {
	return &LinkService{store: s, now: time.Now}
}

// WithClickReader attaches a ClickReader for analytics queries.
func (s *LinkService) WithClickReader(r store.ClickReader) *LinkService {
	s.clicks = r
	return s
}

// Create generates a random code for targetURL, retrying on code collisions.
func (s *LinkService) Create(ctx context.Context, targetURL string) (string, error) {
	link, err := s.CreateLink(ctx, CreateInput{URL: targetURL})
	if err != nil {
		return "", err
	}
	return link.Code, nil
}

// CreateLink creates a link with optional custom code and expiration TTL.
// Random codes retry on collision; custom codes return store.ErrCodeExists directly.
func (s *LinkService) CreateLink(ctx context.Context, in CreateInput) (store.Link, error) {
	now := s.now().UTC()
	link := store.Link{
		TargetURL: in.URL,
		CreatedAt: now,
	}
	if in.TTL > 0 {
		link.ExpiresAt = now.Add(in.TTL)
	}

	if in.CustomCode != "" {
		link.Code = in.CustomCode
		if err := s.store.Create(ctx, link); err != nil {
			return store.Link{}, err
		}
		return link, nil
	}

	for i := 0; i < maxCreateAttempts; i++ {
		code, err := shortcode.Generate(shortcode.DefaultLength)
		if err != nil {
			return store.Link{}, err
		}
		link.Code = code
		err = s.store.Create(ctx, link)
		if err == nil {
			return link, nil
		}
		if !errors.Is(err, store.ErrCodeExists) {
			return store.Link{}, err
		}
	}
	return store.Link{}, fmt.Errorf("service: no unique code after %d attempts: %w", maxCreateAttempts, store.ErrCodeExists)
}

// Resolve returns the active target URL for code, or store.ErrExpired if expired.
func (s *LinkService) Resolve(ctx context.Context, code string) (string, error) {
	link, err := s.store.Get(ctx, code)
	if err != nil {
		return "", err
	}
	if link.IsExpired(s.now()) {
		return "", store.ErrExpired
	}
	return link.TargetURL, nil
}

// Get returns full metadata for code, including expired links.
func (s *LinkService) Get(ctx context.Context, code string) (store.Link, error) {
	return s.store.Get(ctx, code)
}

// Delete removes code from the store.
func (s *LinkService) Delete(ctx context.Context, code string) error {
	return s.store.Delete(ctx, code)
}

// Stats returns link metadata and aggregated click statistics over window.
// A non-positive window aggregates clicks across all time.
func (s *LinkService) Stats(ctx context.Context, code string, window time.Duration) (LinkStats, error) {
	link, err := s.store.Get(ctx, code)
	if err != nil {
		return LinkStats{}, err
	}
	if s.clicks == nil {
		return LinkStats{}, ErrAnalyticsUnavailable
	}
	var from, to time.Time
	if window > 0 {
		to = s.now().UTC()
		from = to.Add(-window)
	}
	stats, err := s.clicks.GetStats(ctx, code, from, to)
	if err != nil {
		return LinkStats{}, err
	}
	return LinkStats{Link: link, Stats: stats}, nil
}
