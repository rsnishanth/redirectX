package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

var ctx = context.Background()

func TestMemoryCreateAndGet(t *testing.T) {
	m := NewMemory()
	if err := m.Create(ctx, "abc", "https://example.com"); err != nil {
		t.Fatal(err)
	}
	got, err := m.Get(ctx, "abc")
	if err != nil || got != "https://example.com" {
		t.Errorf("Get = %q, %v", got, err)
	}
}

func TestMemoryDuplicateCreate(t *testing.T) {
	m := NewMemory()
	_ = m.Create(ctx, "abc", "https://a.com")
	err := m.Create(ctx, "abc", "https://b.com")
	if !errors.Is(err, ErrCodeExists) {
		t.Errorf("err = %v, want ErrCodeExists", err)
	}
	if got, _ := m.Get(ctx, "abc"); got != "https://a.com" {
		t.Errorf("original overwritten: %q", got)
	}
}

func TestMemoryGetMissing(t *testing.T) {
	_, err := NewMemory().Get(ctx, "nope")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestMemoryConcurrent(t *testing.T) {
	m := NewMemory()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code := fmt.Sprintf("c%d", i)
			if err := m.Create(ctx, code, "https://example.com"); err != nil {
				t.Errorf("Create %s: %v", code, err)
			}
			if _, err := m.Get(ctx, code); err != nil {
				t.Errorf("Get %s: %v", code, err)
			}
			_, _ = m.Get(ctx, "shared")
			_ = m.Create(ctx, "shared", "https://shared.com")
		}(i)
	}
	wg.Wait()
}
