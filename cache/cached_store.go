package cache

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	"redirectx/store"
)

const (
	keyPrefix        = "link:"
	linkTTL          = 24 * time.Hour
	negativeTTL      = 60 * time.Second
	lookupTimeout    = 3 * time.Second
	notFoundSentinel = "\x00NOT_FOUND"
	encodedPrefix    = "\x01"
)

// CachedLinkStore wraps a LinkStore with a read-through cache, singleflight
// miss coalescing, short-TTL negative caching, and expiration-aware TTLs.
type CachedLinkStore struct {
	next    store.LinkStore
	cache   Cache
	metrics *Metrics
	sf      singleflight.Group
	now     func() time.Time
}

// NewCachedLinkStore wraps next with c. Cache counters are recorded in m.
func NewCachedLinkStore(next store.LinkStore, c Cache, m *Metrics) *CachedLinkStore {
	return &CachedLinkStore{
		next:    next,
		cache:   c,
		metrics: m,
		now:     time.Now,
	}
}

func (s *CachedLinkStore) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// Get checks the cache first, then coalesces concurrent misses through the
// underlying store. Cache failures never fail the lookup, and not-found
// results are negatively cached for negativeTTL.
func (s *CachedLinkStore) Get(ctx context.Context, code string) (store.Link, error) {
	key := keyPrefix + code
	raw, err := s.cache.Get(ctx, key)
	if err == nil {
		if raw == notFoundSentinel {
			s.metrics.addNegativeHit()
			return store.Link{}, store.ErrNotFound
		}
		s.metrics.addHit()
		return decodeLink(code, raw), nil
	}

	s.metrics.addMiss()
	if !errors.Is(err, ErrCacheMiss) {
		s.metrics.addError()
		slog.Error("cache get failed", "error", err)
	}

	v, err, shared := s.sf.Do(code, func() (any, error) {
		lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lookupTimeout)
		defer cancel()

		link, err := s.next.Get(lookupCtx, code)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				if setErr := s.cache.Set(lookupCtx, key, notFoundSentinel, negativeTTL); setErr != nil {
					slog.Error("cache set negative failed", "error", setErr)
				}
			}
			return store.Link{}, err
		}
		if setErr := s.cache.Set(lookupCtx, key, encodeLink(link), ttlForLink(link, s.currentTime())); setErr != nil {
			slog.Error("cache set failed", "error", setErr)
		}
		return link, nil
	})
	if shared {
		s.metrics.addCoalesced()
	}
	if err != nil {
		return store.Link{}, err
	}
	return v.(store.Link), nil
}

// Create writes to the underlying store, then fills the cache (overwriting any
// negative cache entry). A cache write failure is logged and Create still succeeds.
func (s *CachedLinkStore) Create(ctx context.Context, link store.Link) error {
	if err := s.next.Create(ctx, link); err != nil {
		return err
	}
	s.sf.Forget(link.Code)
	if err := s.cache.Set(ctx, keyPrefix+link.Code, encodeLink(link), ttlForLink(link, s.currentTime())); err != nil {
		slog.Error("cache set failed", "error", err)
	}
	return nil
}

// Delete removes code from the underlying store, then invalidates the cache.
// A cache delete failure is logged and Delete still succeeds.
func (s *CachedLinkStore) Delete(ctx context.Context, code string) error {
	if err := s.next.Delete(ctx, code); err != nil {
		return err
	}
	s.sf.Forget(code)
	if err := s.cache.Delete(ctx, keyPrefix+code); err != nil {
		slog.Error("cache delete failed", "error", err)
	}
	return nil
}

func encodeLink(l store.Link) string {
	var createdNs, expiresNs int64
	if !l.CreatedAt.IsZero() {
		createdNs = l.CreatedAt.UTC().UnixNano()
	}
	if !l.ExpiresAt.IsZero() {
		expiresNs = l.ExpiresAt.UTC().UnixNano()
	}

	var numBuf [48]byte
	meta := numBuf[:0]
	meta = append(meta, encodedPrefix...)
	meta = strconv.AppendInt(meta, createdNs, 10)
	meta = append(meta, ',')
	meta = strconv.AppendInt(meta, expiresNs, 10)
	meta = append(meta, '\x00')

	var b strings.Builder
	b.Grow(len(meta) + len(l.TargetURL))
	b.Write(meta)
	b.WriteString(l.TargetURL)
	return b.String()
}

func decodeLink(code, raw string) store.Link {
	if !strings.HasPrefix(raw, encodedPrefix) {
		return store.Link{Code: code, TargetURL: raw}
	}
	meta, targetURL, ok := strings.Cut(raw[len(encodedPrefix):], "\x00")
	if !ok {
		return store.Link{Code: code, TargetURL: raw}
	}
	createdStr, expiresStr, ok := strings.Cut(meta, ",")
	if !ok {
		return store.Link{Code: code, TargetURL: raw}
	}
	createdNs, err1 := strconv.ParseInt(createdStr, 10, 64)
	expiresNs, err2 := strconv.ParseInt(expiresStr, 10, 64)
	if err1 != nil || err2 != nil {
		return store.Link{Code: code, TargetURL: raw}
	}
	link := store.Link{
		Code:      code,
		TargetURL: targetURL,
	}
	if createdNs != 0 {
		link.CreatedAt = time.Unix(0, createdNs).UTC()
	}
	if expiresNs != 0 {
		link.ExpiresAt = time.Unix(0, expiresNs).UTC()
	}
	return link
}

func ttlForLink(link store.Link, now time.Time) time.Duration {
	if link.ExpiresAt.IsZero() {
		return linkTTL
	}
	if rem := link.ExpiresAt.Sub(now); rem > 0 {
		return min(linkTTL, rem)
	}
	return negativeTTL
}
