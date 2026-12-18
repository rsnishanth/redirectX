package service

import (
	"context"
	"errors"
	"testing"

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

func (c *collidingStore) Create(ctx context.Context, code, url string) error {
	c.calls++
	if c.calls <= c.collisions {
		return store.ErrCodeExists
	}
	return c.LinkStore.Create(ctx, code, url)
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

func TestResolveMissing(t *testing.T) {
	_, err := NewLinkService(store.NewMemory()).Resolve(ctx, "nope")
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
