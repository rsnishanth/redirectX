package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"redirectx/analytics"
	"redirectx/shortcode"
	"redirectx/store"
)

var ctx = context.Background()

// collidingStore fails the first `collisions` Create calls with ErrCodeExists.
type collidingStore struct {
	store.LinkStore
	collisions int
	calls      int
}

func (c *collidingStore) Create(ctx context.Context, link store.Link) error {
	c.calls++
	if c.calls <= c.collisions {
		return store.ErrCodeExists
	}
	return c.LinkStore.Create(ctx, link)
}

func TestCreateAndResolve(t *testing.T) {
	svc := NewLinkService(store.NewMemory())
	code, err := svc.Create(ctx, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != shortcode.DefaultLength {
		t.Errorf("code length = %d", len(code))
	}
	got, err := svc.Resolve(ctx, code)
	if err != nil || got != "https://example.com" {
		t.Errorf("Resolve = %q, %v", got, err)
	}
}

func TestCreateRetriesOnCollision(t *testing.T) {
	cs := &collidingStore{LinkStore: store.NewMemory(), collisions: 4}
	code, err := NewLinkService(cs).Create(ctx, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if cs.calls != 5 {
		t.Errorf("calls = %d, want 5", cs.calls)
	}
	if _, err := cs.Get(ctx, code); err != nil {
		t.Errorf("link not stored: %v", err)
	}
}

func TestCreateGivesUpAfterFiveCollisions(t *testing.T) {
	cs := &collidingStore{LinkStore: store.NewMemory(), collisions: 100}
	_, err := NewLinkService(cs).Create(ctx, "https://example.com")
	if !errors.Is(err, store.ErrCodeExists) {
		t.Errorf("err = %v, want ErrCodeExists", err)
	}
	if cs.calls != 5 {
		t.Errorf("calls = %d, want 5", cs.calls)
	}
}

func TestCreateCustomCodeDoesNotRetry(t *testing.T) {
	cs := &collidingStore{LinkStore: store.NewMemory(), collisions: 1}
	_, err := NewLinkService(cs).CreateLink(ctx, CreateInput{URL: "https://example.com", CustomCode: "docs"})
	if !errors.Is(err, store.ErrCodeExists) {
		t.Fatalf("err = %v, want ErrCodeExists", err)
	}
	if cs.calls != 1 {
		t.Errorf("calls = %d, want 1", cs.calls)
	}
}

func TestCreateAndResolveExpiration(t *testing.T) {
	svc := NewLinkService(store.NewMemory())
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }

	link, err := svc.CreateLink(ctx, CreateInput{
		URL:        "https://example.com/exp",
		CustomCode: "exp1",
		TTL:        time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !link.ExpiresAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("ExpiresAt = %v", link.ExpiresAt)
	}

	if got, err := svc.Resolve(ctx, "exp1"); err != nil || got != "https://example.com/exp" {
		t.Fatalf("Resolve before expiry = %q, %v", got, err)
	}

	now = now.Add(time.Minute)
	if _, err := svc.Resolve(ctx, "exp1"); !errors.Is(err, store.ErrExpired) {
		t.Errorf("Resolve at expiry = %v, want ErrExpired", err)
	}
	if got, err := svc.Get(ctx, "exp1"); err != nil || got.Code != "exp1" {
		t.Errorf("Get expired link should still return metadata: %+v, %v", got, err)
	}
}

func TestDeleteLink(t *testing.T) {
	svc := NewLinkService(store.NewMemory())
	code, err := svc.Create(ctx, "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(ctx, code); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Resolve(ctx, code); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Resolve after Delete = %v, want ErrNotFound", err)
	}
}

func TestStats(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	ms := store.NewMemory()
	cs := store.NewMemoryClickStore()
	svc := NewLinkService(ms)
	svc.now = func() time.Time { return now }

	link, err := svc.CreateLink(ctx, CreateInput{URL: "https://example.com", CustomCode: "stats1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Stats(ctx, link.Code, 7*24*time.Hour); !errors.Is(err, ErrAnalyticsUnavailable) {
		t.Fatalf("Stats without reader = %v, want ErrAnalyticsUnavailable", err)
	}

	svc.WithClickReader(cs)
	_ = cs.WriteBatch(ctx, []analytics.Click{
		analytics.NewClick("stats1", "Chrome", "h1", now.Add(-2*time.Hour)),
		analytics.NewClick("stats1", "Firefox", "h2", now.Add(-10*24*time.Hour)),
	})

	ls, err := svc.Stats(ctx, "stats1", 24*time.Hour)
	if err != nil {
		t.Fatalf("Stats 24h: %v", err)
	}
	if ls.Stats.TotalClicks != 1 || ls.Stats.UniqueVisitors != 1 {
		t.Errorf("24h stats = %+v, want 1/1", ls.Stats)
	}

	all, err := svc.Stats(ctx, "stats1", 0)
	if err != nil {
		t.Fatalf("Stats all: %v", err)
	}
	if all.Stats.TotalClicks != 2 || all.Stats.UniqueVisitors != 2 {
		t.Errorf("all stats = %+v, want 2/2", all.Stats)
	}
}

func TestResolveMissing(t *testing.T) {
	_, err := NewLinkService(store.NewMemory()).Resolve(ctx, "nope")
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
