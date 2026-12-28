package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	"redirectx/store"
)

type fakeCache struct {
	data   map[string]string
	getErr error
	setErr error
}

func newFakeCache() *fakeCache { return &fakeCache{data: map[string]string{}} }

func (f *fakeCache) Get(_ context.Context, key string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.data[key]
	if !ok {
		return "", ErrCacheMiss
	}
	return v, nil
}

func (f *fakeCache) Set(_ context.Context, key, value string, _ time.Duration) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.data[key] = value
	return nil
}

type fakeStore struct {
	data          map[string]store.Link
	gets, creates int
}

func newFakeStore() *fakeStore { return &fakeStore{data: map[string]store.Link{}} }

func (f *fakeStore) Get(_ context.Context, code string) (store.Link, error) {
	f.gets++
	v, ok := f.data[code]
	if !ok {
		return store.Link{}, store.ErrNotFound
	}
	return v, nil
}

func (f *fakeStore) Create(_ context.Context, link store.Link) error {
	f.creates++
	f.data[link.Code] = link
	return nil
}

func (f *fakeStore) Delete(_ context.Context, code string) error {
	if _, ok := f.data[code]; !ok {
		return store.ErrNotFound
	}
	delete(f.data, code)
	return nil
}

func TestGetMissFillsCache(t *testing.T) {
	c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
	s.data["abc"] = store.Link{Code: "abc", TargetURL: "https://example.com"}
	cs := NewCachedLinkStore(s, c, m)

	got, err := cs.Get(context.Background(), "abc")
	if err != nil || got.TargetURL != "https://example.com" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if c.data["link:abc"] != "https://example.com" {
		t.Errorf("cache not filled: %v", c.data)
	}
	if s.gets != 1 {
		t.Errorf("store gets = %d, want 1", s.gets)
	}
	if h, mi, _ := m.Stats(); h != 0 || mi != 1 {
		t.Errorf("stats = %d hits, %d misses", h, mi)
	}
}

func TestGetHitSkipsStore(t *testing.T) {
	c, s, m := newFakeCache(), newFakeStore(), &Metrics{}
	c.data["link:abc"] = "https://example.com"
	cs := NewCachedLinkStore(s, c, m)

	got, err := cs.Get(context.Background(), "abc")
	if err != nil || got.TargetURL != "https://example.com" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if s.gets != 0 {
		t.Errorf("store gets = %d, want 0", s.gets)
	}
	if h, mi, _ := m.Stats(); h != 1 || mi != 0 {
		t.Errorf("stats = %d hits, %d misses", h, mi)
	}
}

func TestGetCacheErrorFallsBack(t *testing.T) {
	c, s := newFakeCache(), newFakeStore()
	c.getErr = errors.New("redis down")
	s.data["abc"] = store.Link{Code: "abc", TargetURL: "https://example.com"}
	cs := NewCachedLinkStore(s, c, &Metrics{})

	got, err := cs.Get(context.Background(), "abc")
	if err != nil || got.TargetURL != "https://example.com" {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	if s.gets != 1 {
		t.Errorf("store gets = %d, want 1", s.gets)
	}
}

func TestGetNotFoundNotCached(t *testing.T) {
	c, s := newFakeCache(), newFakeStore()
	cs := NewCachedLinkStore(s, c, &Metrics{})

	_, err := cs.Get(context.Background(), "nope")
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if len(c.data) != 0 {
		t.Errorf("cache should be empty, got %v", c.data)
	}
}

func TestCreateFillsCache(t *testing.T) {
	c, s := newFakeCache(), newFakeStore()
	cs := NewCachedLinkStore(s, c, &Metrics{})

	if err := cs.Create(context.Background(), store.Link{Code: "abc", TargetURL: "https://example.com"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if s.creates != 1 || s.data["abc"].TargetURL != "https://example.com" {
		t.Errorf("store not written: %v", s.data)
	}
	if c.data["link:abc"] != "https://example.com" {
		t.Errorf("cache not filled: %v", c.data)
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
