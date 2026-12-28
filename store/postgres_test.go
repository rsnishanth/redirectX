package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"redirectx/db"
	"redirectx/store"
)

func newTestStore(t *testing.T) *store.PostgresLinkStore {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := db.NewPool(context.Background(), url)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	return store.NewPostgres(pool)
}

func uniqueCode(t *testing.T) string {
	t.Helper()
	// 16 chars max: "t" + 15 digits of nanosecond time.
	return fmt.Sprintf("t%015d", time.Now().UnixNano()%1e15)
}

func TestPostgresCreateAndGet(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	code := uniqueCode(t)
	exp := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	if err := s.Create(ctx, store.Link{Code: code, TargetURL: "https://example.com/a", ExpiresAt: exp}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := s.Get(ctx, code)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.TargetURL != "https://example.com/a" || got.Code != code {
		t.Errorf("Get = %+v", got)
	}
	if !got.ExpiresAt.Equal(exp) {
		t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, exp)
	}
	if got.CreatedAt.IsZero() {
		t.Error("expected CreatedAt to be set")
	}
}

func TestPostgresCreateDuplicate(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	code := uniqueCode(t)
	if err := s.Create(ctx, store.Link{Code: code, TargetURL: "https://example.com/a"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.Create(ctx, store.Link{Code: code, TargetURL: "https://example.com/b"}); !errors.Is(err, store.ErrCodeExists) {
		t.Errorf("duplicate Create err = %v, want ErrCodeExists", err)
	}
}

func TestPostgresGetMissing(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Get(context.Background(), uniqueCode(t)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get err = %v, want ErrNotFound", err)
	}
}

func TestPostgresDelete(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	code := uniqueCode(t)
	if err := s.Delete(ctx, code); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Delete missing = %v, want ErrNotFound", err)
	}
	if err := s.Create(ctx, store.Link{Code: code, TargetURL: "https://example.com/del"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := s.Delete(ctx, code); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(ctx, code); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Get after Delete = %v, want ErrNotFound", err)
	}
}
