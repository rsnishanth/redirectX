package cache

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"redirectx/store"
)

type fakeCache struct {
	mu     sync.Mutex
	data   map[string]string
	ttls   map[string]time.Duration
	getErr error
	setErr error
	delErr error
}

func newFakeCache() *fakeCache {
	return &fakeCache{
		data: map[string]string{},
		ttls: map[string]time.Duration{},
	}
}

func (f *fakeCache) Get(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.data[key]
	if !ok {
		return "", ErrCacheMiss
	}
	return v, nil
}

func (f *fakeCache) Set(_ context.Context, key, value string, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	f.data[key] = value
	f.ttls[key] = ttl
	return nil
}

func (f *fakeCache) Delete(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.delErr != nil {
		return f.delErr
	}
	delete(f.data, key)
	delete(f.ttls, key)
	return nil
}

func (f *fakeCache) getRaw(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.data[key]
	return v, ok
}

func (f *fakeCache) getTTL(key string) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ttls[key]
}

type fakeStore struct {
	mu            sync.Mutex
	data          map[string]store.Link
	gets, creates int
	deletes       int
	getDelay      time.Duration
	onGet         func(ctx context.Context)
}

func newFakeStore() *fakeStore { return &fakeStore{data: map[string]store.Link{}} }

func (f *fakeStore) Get(ctx context.Context, code string) (store.Link, error) {
	f.mu.Lock()
	delay := f.getDelay
	hook := f.onGet
	f.mu.Unlock()

	if hook != nil {
		hook(ctx)
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return store.Link{}, ctx.Err()
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	v, ok := f.data[code]
	if !ok {
		return store.Link{}, store.ErrNotFound
	}
	return v, nil
}

func (f *fakeStore) Create(_ context.Context, link store.Link) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creates++
	f.data[link.Code] = link
	return nil
}

func (f *fakeStore) Delete(_ context.Context, code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes++
	if _, ok := f.data[code]; !ok {
		return store.ErrNotFound
	}
	delete(f.data, code)
	return nil
}

func (f *fakeStore) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}

func TestGetMissFillsCache(t *testing.T) {
	c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
	created := time.Date(2026, 4, 1, 12, 30, 45, 123456789, time.UTC)
	expires := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Nanosecond)
	s.data["abc"] = store.Link{
		Code:      "abc",
		TargetURL: "https://example.com/path?a=1&b=2",
		CreatedAt: created,
		ExpiresAt: expires,
	}
	cs := NewCachedLinkStore(s, c, m)

	got, err := cs.Get(context.Background(), "abc")
	if err != nil || got.TargetURL != "https://example.com/path?a=1&b=2" {
		t.Fatalf("Get (miss) = %+v, %v", got, err)
	}
	if _, ok := c.getRaw("link:abc"); !ok {
		t.Fatalf("cache not filled")
	}
	if s.getCount() != 1 {
		t.Errorf("store gets = %d, want 1", s.getCount())
	}
	if h, mi, _ := m.Stats(); h != 0 || mi != 1 {
		t.Errorf("stats = %d hits, %d misses; want 0, 1", h, mi)
	}

	// Second read must come from cache and preserve CreatedAt and ExpiresAt.
	cached, err := cs.Get(context.Background(), "abc")
	if err != nil {
		t.Fatalf("Get (hit): %v", err)
	}
	if s.getCount() != 1 {
		t.Errorf("store gets after hit = %d, want 1", s.getCount())
	}
	if cached.Code != "abc" || cached.TargetURL != "https://example.com/path?a=1&b=2" {
		t.Errorf("cached link = %+v", cached)
	}
	if !cached.CreatedAt.Equal(created) {
		t.Errorf("CreatedAt = %v, want %v", cached.CreatedAt, created)
	}
	if !cached.ExpiresAt.Equal(expires) {
		t.Errorf("ExpiresAt = %v, want %v", cached.ExpiresAt, expires)
	}
	if h, mi, _ := m.Stats(); h != 1 || mi != 1 {
		t.Errorf("stats = %d hits, %d misses; want 1, 1", h, mi)
	}
}

func TestGetHitSkipsStore(t *testing.T) {
	t.Run("encoded entry", func(t *testing.T) {
		c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
		created := time.Date(2026, 3, 15, 8, 0, 0, 0, time.UTC)
		want := store.Link{Code: "abc", TargetURL: "https://example.com", CreatedAt: created}
		c.data["link:abc"] = encodeLink(want)
		cs := NewCachedLinkStore(s, c, m)

		got, err := cs.Get(context.Background(), "abc")
		if err != nil || got.TargetURL != want.TargetURL || !got.CreatedAt.Equal(created) || !got.ExpiresAt.IsZero() {
			t.Fatalf("Get = %+v, %v", got, err)
		}
		if s.getCount() != 0 {
			t.Errorf("store gets = %d, want 0", s.getCount())
		}
		if h, mi, _ := m.Stats(); h != 1 || mi != 0 {
			t.Errorf("stats = %d hits, %d misses; want 1, 0", h, mi)
		}
	})

	t.Run("legacy plain URL entry", func(t *testing.T) {
		c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
		c.data["link:legacy"] = "https://example.com/legacy"
		cs := NewCachedLinkStore(s, c, m)

		got, err := cs.Get(context.Background(), "legacy")
		if err != nil || got.Code != "legacy" || got.TargetURL != "https://example.com/legacy" {
			t.Fatalf("Get = %+v, %v", got, err)
		}
		if !got.CreatedAt.IsZero() || !got.ExpiresAt.IsZero() {
			t.Errorf("legacy entry timestamps should be zero, got %+v", got)
		}
		if s.getCount() != 0 {
			t.Errorf("store gets = %d, want 0", s.getCount())
		}
		if h, mi, _ := m.Stats(); h != 1 || mi != 0 {
			t.Errorf("stats = %d hits, %d misses; want 1, 0", h, mi)
		}
	})
}

func TestGetCacheErrorFallsBack(t *testing.T) {
	c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
	c.getErr = errors.New("redis down")
	s.data["abc"] = store.Link{Code: "abc", TargetURL: "https://example.com"}
	cs := NewCachedLinkStore(s, c, m)

	got, err := cs.Get(context.Background(), "abc")
	if err != nil || got.TargetURL != "https://example.com" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if s.getCount() != 1 {
		t.Errorf("store gets = %d, want 1", s.getCount())
	}
	snap := m.Snapshot()
	if snap.Errors != 1 {
		t.Errorf("Errors = %d, want 1", snap.Errors)
	}
	if snap.Misses != 1 {
		t.Errorf("Misses = %d, want 1", snap.Misses)
	}
}

func TestGetNotFoundCachesNegativeEntry(t *testing.T) {
	c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
	cs := NewCachedLinkStore(s, c, m)
	ctx := context.Background()

	// 1st miss queries store and writes negative sentinel.
	if _, err := cs.Get(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("1st Get err = %v, want ErrNotFound", err)
	}
	if s.getCount() != 1 {
		t.Fatalf("store gets after 1st miss = %d, want 1", s.getCount())
	}
	if raw, ok := c.getRaw("link:nope"); !ok || raw != notFoundSentinel {
		t.Fatalf("cache entry = %q (ok=%v), want negative sentinel", raw, ok)
	}
	if gotTTL := c.getTTL("link:nope"); gotTTL != negativeTTL {
		t.Errorf("negative cache TTL = %v, want %v", gotTTL, negativeTTL)
	}

	// 2nd miss hits negative cache with 0 extra store queries.
	if _, err := cs.Get(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("2nd Get err = %v, want ErrNotFound", err)
	}
	if s.getCount() != 1 {
		t.Errorf("store gets after negative hit = %d, want 1", s.getCount())
	}
	snap := m.Snapshot()
	if snap.NegativeHits != 1 {
		t.Errorf("NegativeHits = %d, want 1", snap.NegativeHits)
	}
	if snap.Misses != 1 || snap.Hits != 0 {
		t.Errorf("Snapshot = %+v; want Hits=0, Misses=1, NegativeHits=1", snap)
	}

	// Create immediately overwrites the negative cache entry.
	created := time.Now().UTC().Truncate(time.Nanosecond)
	newLink := store.Link{Code: "nope", TargetURL: "https://example.com/created", CreatedAt: created}
	if err := cs.Create(ctx, newLink); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := cs.Get(ctx, "nope")
	if err != nil || got.TargetURL != newLink.TargetURL || !got.CreatedAt.Equal(created) {
		t.Fatalf("Get after Create = %+v, %v", got, err)
	}
	if s.getCount() != 1 {
		t.Errorf("store gets after Create+Get = %d, want 1", s.getCount())
	}
}

func TestCreateFillsCache(t *testing.T) {
	c, s := newFakeCache(), newFakeStore()
	cs := NewCachedLinkStore(s, c, &Metrics{})
	created := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	link := store.Link{Code: "abc", TargetURL: "https://example.com", CreatedAt: created}

	if err := cs.Create(context.Background(), link); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if s.creates != 1 || s.data["abc"].TargetURL != "https://example.com" {
		t.Errorf("store not written: %v", s.data)
	}
	raw, ok := c.getRaw("link:abc")
	if !ok {
		t.Fatalf("cache not filled")
	}
	decoded := decodeLink("abc", raw)
	if decoded.TargetURL != link.TargetURL || !decoded.CreatedAt.Equal(created) {
		t.Errorf("decoded cached link = %+v, want %+v", decoded, link)
	}
}

func TestCreateCacheErrorStillSucceeds(t *testing.T) {
	c, s := newFakeCache(), newFakeStore()
	c.setErr = errors.New("redis down")
	cs := NewCachedLinkStore(s, c, &Metrics{})

	if err := cs.Create(context.Background(), store.Link{Code: "abc", TargetURL: "https://example.com"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

func TestDeleteInvalidatesCache(t *testing.T) {
	ctx := context.Background()

	t.Run("deletes store and cache", func(t *testing.T) {
		c, s := newFakeCache(), newFakeStore()
		link := store.Link{Code: "abc", TargetURL: "https://example.com"}
		s.data["abc"] = link
		c.data["link:abc"] = encodeLink(link)
		cs := NewCachedLinkStore(s, c, &Metrics{})

		if err := cs.Delete(ctx, "abc"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, ok := s.data["abc"]; ok {
			t.Errorf("store entry was not deleted")
		}
		if _, ok := c.getRaw("link:abc"); ok {
			t.Errorf("cache entry was not invalidated")
		}
	})

	t.Run("cache delete error still succeeds", func(t *testing.T) {
		c, s := newFakeCache(), newFakeStore()
		s.data["abc"] = store.Link{Code: "abc", TargetURL: "https://example.com"}
		c.data["link:abc"] = encodeLink(s.data["abc"])
		c.delErr = errors.New("redis down")
		cs := NewCachedLinkStore(s, c, &Metrics{})

		if err := cs.Delete(ctx, "abc"); err != nil {
			t.Fatalf("Delete returned error on cache failure: %v", err)
		}
		if _, ok := s.data["abc"]; ok {
			t.Errorf("store entry was not deleted")
		}
	})

	t.Run("store error propagates without deleting cache", func(t *testing.T) {
		c, s := newFakeCache(), newFakeStore()
		c.data["link:missing"] = notFoundSentinel
		cs := NewCachedLinkStore(s, c, &Metrics{})

		if err := cs.Delete(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("Delete err = %v, want ErrNotFound", err)
		}
		if _, ok := c.getRaw("link:missing"); !ok {
			t.Errorf("cache entry should remain when store Delete fails")
		}
	})
}

func TestExpiringLinkCapsCacheTTL(t *testing.T) {
	fixedNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	c, s := newFakeCache(), newFakeStore()
	cs := NewCachedLinkStore(s, c, &Metrics{})
	cs.now = func() time.Time { return fixedNow }
	ctx := context.Background()

	cases := []struct {
		name    string
		code    string
		expires time.Time
		wantTTL time.Duration
	}{
		{
			name:    "no expiry uses linkTTL",
			code:    "noexp",
			expires: time.Time{},
			wantTTL: linkTTL,
		},
		{
			name:    "short expiry caps TTL to remaining",
			code:    "short",
			expires: fixedNow.Add(10 * time.Minute),
			wantTTL: 10 * time.Minute,
		},
		{
			name:    "long expiry caps TTL to linkTTL",
			code:    "long",
			expires: fixedNow.Add(48 * time.Hour),
			wantTTL: linkTTL,
		},
		{
			name:    "already expired uses negativeTTL",
			code:    "expired",
			expires: fixedNow.Add(-5 * time.Minute),
			wantTTL: negativeTTL,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			link := store.Link{
				Code:      tc.code,
				TargetURL: "https://example.com/" + tc.code,
				CreatedAt: fixedNow.Add(-time.Hour),
				ExpiresAt: tc.expires,
			}
			s.mu.Lock()
			s.data[tc.code] = link
			s.mu.Unlock()

			if _, err := cs.Get(ctx, tc.code); err != nil {
				t.Fatalf("Get(%q): %v", tc.code, err)
			}
			if got := c.getTTL("link:" + tc.code); got != tc.wantTTL {
				t.Errorf("TTL for %q = %v, want %v", tc.code, got, tc.wantTTL)
			}
			// Verify reading back from cache preserves expiration state.
			cached, err := cs.Get(ctx, tc.code)
			if err != nil {
				t.Fatalf("cached Get(%q): %v", tc.code, err)
			}
			if !cached.ExpiresAt.Equal(tc.expires) {
				t.Errorf("cached ExpiresAt = %v, want %v", cached.ExpiresAt, tc.expires)
			}
		})
	}
}

func TestSingleflightCoalescesConcurrentMisses(t *testing.T) {
	c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
	s.getDelay = 40 * time.Millisecond
	want := store.Link{
		Code:      "hot",
		TargetURL: "https://example.com/hot",
		CreatedAt: time.Now().UTC().Truncate(time.Nanosecond),
	}
	s.data["hot"] = want
	cs := NewCachedLinkStore(s, c, m)

	const workers = 30
	var ready, done sync.WaitGroup
	ready.Add(workers)
	done.Add(workers)
	start := make(chan struct{})
	errs := make(chan error, workers)

	for range workers {
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			got, err := cs.Get(context.Background(), "hot")
			if err != nil {
				errs <- err
				return
			}
			if got.TargetURL != want.TargetURL || !got.CreatedAt.Equal(want.CreatedAt) {
				errs <- errors.New("unexpected link returned")
			}
		}()
	}

	ready.Wait()
	close(start)
	done.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Get failed: %v", err)
	}
	if got := s.getCount(); got != 1 {
		t.Errorf("store gets = %d, want 1", got)
	}
	if snap := m.Snapshot(); snap.Coalesced == 0 {
		t.Errorf("Coalesced = %d, want > 0 (snapshot=%+v)", snap.Coalesced, snap)
	}
}

func TestSingleflightDetachesCallerCancel(t *testing.T) {
	c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
	entered := make(chan struct{})
	release := make(chan struct{})
	s.data["slow"] = store.Link{Code: "slow", TargetURL: "https://example.com/slow"}
	s.onGet = func(ctx context.Context) {
		close(entered)
		<-release
		if ctx.Err() != nil {
			t.Errorf("lookup context was cancelled: %v", ctx.Err())
		}
	}
	cs := NewCachedLinkStore(s, c, m)

	ctx1, cancel1 := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)

	errCh := make(chan error, 2)
	go func() {
		defer wg.Done()
		_, err := cs.Get(ctx1, "slow")
		errCh <- err
	}()

	// Wait until caller 1 is inside s.next.Get, then start caller 2 and cancel caller 1.
	<-entered
	go func() {
		defer wg.Done()
		got, err := cs.Get(context.Background(), "slow")
		if err != nil {
			errCh <- err
			return
		}
		if got.TargetURL != "https://example.com/slow" {
			errCh <- errors.New("wrong target URL")
			return
		}
		errCh <- nil
	}()

	time.Sleep(10 * time.Millisecond)
	cancel1()
	close(release)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if s.getCount() != 1 {
		t.Errorf("store gets = %d, want 1", s.getCount())
	}
}

func TestNilMetricsSafe(t *testing.T) {
	c, s := newFakeCache(), newFakeStore()
	s.data["ok"] = store.Link{Code: "ok", TargetURL: "https://example.com"}
	cs := NewCachedLinkStore(s, c, nil)
	ctx := context.Background()

	if _, err := cs.Get(ctx, "ok"); err != nil {
		t.Fatalf("Get miss: %v", err)
	}
	if _, err := cs.Get(ctx, "ok"); err != nil {
		t.Fatalf("Get hit: %v", err)
	}
	if _, err := cs.Get(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Get not found: %v", err)
	}
	if _, err := cs.Get(ctx, "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Get negative hit: %v", err)
	}
	c.getErr = errors.New("boom")
	if _, err := cs.Get(ctx, "ok"); err != nil {
		t.Fatalf("Get cache error fallback: %v", err)
	}
}
