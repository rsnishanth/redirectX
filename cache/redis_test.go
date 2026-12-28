package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

func newTestRedis(t *testing.T) *RedisCache {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set")
	}
	c, err := NewRedis(url)
	if err != nil {
		t.Fatalf("NewRedis: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestNewRedisDefaults(t *testing.T) {
	c, err := NewRedis("redis://localhost:6379/0")
	if err != nil {
		t.Fatalf("NewRedis: %v", err)
	}
	t.Cleanup(func() { c.Close() })

	if c.Client() == nil {
		t.Fatal("Client() = nil")
	}
	opts := c.Client().Options()
	if opts.DialTimeout != 200*time.Millisecond {
		t.Errorf("DialTimeout = %v, want 200ms", opts.DialTimeout)
	}
	if opts.ReadTimeout != 100*time.Millisecond {
		t.Errorf("ReadTimeout = %v, want 100ms", opts.ReadTimeout)
	}
	if opts.WriteTimeout != 100*time.Millisecond {
		t.Errorf("WriteTimeout = %v, want 100ms", opts.WriteTimeout)
	}
	if opts.MaxRetries != 1 {
		t.Errorf("MaxRetries = %d, want 1", opts.MaxRetries)
	}
	if opts.PoolSize < 20 {
		t.Errorf("PoolSize = %d, want >= 20", opts.PoolSize)
	}
}

func TestRedisSetGet(t *testing.T) {
	c := newTestRedis(t)
	ctx := context.Background()
	key := fmt.Sprintf("test:%d", time.Now().UnixNano())
	if err := c.Set(ctx, key, "v", time.Minute); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := c.Get(ctx, key)
	if err != nil || got != "v" {
		t.Errorf("Get = %q, %v", got, err)
	}
}

func TestRedisMiss(t *testing.T) {
	c := newTestRedis(t)
	key := fmt.Sprintf("test:missing:%d", time.Now().UnixNano())
	if _, err := c.Get(context.Background(), key); !errors.Is(err, ErrCacheMiss) {
		t.Errorf("err = %v, want ErrCacheMiss", err)
	}
}

func TestRedisDeleteAndPing(t *testing.T) {
	c := newTestRedis(t)
	ctx := context.Background()

	if c.Client() == nil {
		t.Fatal("Client() = nil")
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	key := fmt.Sprintf("test:del:%d", time.Now().UnixNano())
	if err := c.Set(ctx, key, "val", time.Minute); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := c.Get(ctx, key)
	if err != nil || got != "val" {
		t.Fatalf("Get before Delete = %q, %v", got, err)
	}
	if err := c.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := c.Get(ctx, key); !errors.Is(err, ErrCacheMiss) {
		t.Errorf("Get after Delete err = %v, want ErrCacheMiss", err)
	}
}
