package cache

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"redirectx/store"
)

const (
	keyPrefix = "link:"
	linkTTL   = 24 * time.Hour
)

// CachedLinkStore wraps a LinkStore with a read-through cache.
type CachedLinkStore struct {
	next    store.LinkStore
	cache   Cache
	metrics *Metrics
}

// NewCachedLinkStore wraps next with c. Hits and misses are recorded in m.
func NewCachedLinkStore(next store.LinkStore, c Cache, m *Metrics) *CachedLinkStore {
	return &CachedLinkStore{next: next, cache: c, metrics: m}
}

// Get checks the cache first, then the underlying store. Cache failures
// never fail the lookup, and not-found results are not cached.
func (s *CachedLinkStore) Get(ctx context.Context, code string) (store.Link, error) {
	key := keyPrefix + code
	v, err := s.cache.Get(ctx, key)
	if err == nil {
		s.metrics.hits.Add(1)
		return store.Link{Code: code, TargetURL: v}, nil
	}
	s.metrics.misses.Add(1)
	if !errors.Is(err, ErrCacheMiss) {
		slog.Error("cache get failed", "error", err)
	}

	link, err := s.next.Get(ctx, code)
	if err != nil {
		return store.Link{}, err
	}
	if err := s.cache.Set(ctx, key, link.TargetURL, linkTTL); err != nil {
		slog.Error("cache set failed", "error", err)
	}
	return link, nil
}

// Create writes to the underlying store, then fills the cache. A cache
// write failure is logged and Create still succeeds.
func (s *CachedLinkStore) Create(ctx context.Context, link store.Link) error {
	if err := s.next.Create(ctx, link); err != nil {
		return err
	}
	if err := s.cache.Set(ctx, keyPrefix+link.Code, link.TargetURL, linkTTL); err != nil {
		slog.Error("cache set failed", "error", err)
	}
	return nil
}

// Delete removes code from the underlying store.
func (s *CachedLinkStore) Delete(ctx context.Context, code string) error {
	return s.next.Delete(ctx, code)
}
