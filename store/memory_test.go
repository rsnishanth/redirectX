package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"redirectx/analytics"
)

var ctx = context.Background()

func TestMemoryCreateAndGet(t *testing.T) {
	m := NewMemory()
	exp := time.Now().UTC().Add(time.Hour)
	if err := m.Create(ctx, Link{Code: "abc", TargetURL: "https://example.com", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	got, err := m.Get(ctx, "abc")
	if err != nil || got.TargetURL != "https://example.com" || !got.ExpiresAt.Equal(exp) {
		t.Errorf("Get = %+v, %v", got, err)
	}
	if got.CreatedAt.IsZero() {
		t.Error("expected CreatedAt to be populated")
	}
}

func TestMemoryDuplicateCreate(t *testing.T) {
	m := NewMemory()
	_ = m.Create(ctx, Link{Code: "abc", TargetURL: "https://a.com"})
	err := m.Create(ctx, Link{Code: "abc", TargetURL: "https://b.com"})
	if !errors.Is(err, ErrCodeExists) {
		t.Errorf("err = %v, want ErrCodeExists", err)
	}
	if got, _ := m.Get(ctx, "abc"); got.TargetURL != "https://a.com" {
		t.Errorf("original overwritten: %+v", got)
	}
}

func TestMemoryGetMissing(t *testing.T) {
	_, err := NewMemory().Get(ctx, "nope")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestMemoryDelete(t *testing.T) {
	m := NewMemory()
	if err := m.Delete(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete missing = %v, want ErrNotFound", err)
	}
	_ = m.Create(ctx, Link{Code: "abc", TargetURL: "https://example.com"})
	if err := m.Delete(ctx, "abc"); err != nil {
		t.Fatalf("Delete existing: %v", err)
	}
	if _, err := m.Get(ctx, "abc"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete = %v, want ErrNotFound", err)
	}
}

func TestLinkIsExpired(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	if (Link{}).IsExpired(now) {
		t.Error("zero ExpiresAt should not be expired")
	}
	if (Link{ExpiresAt: now.Add(time.Second)}).IsExpired(now) {
		t.Error("future ExpiresAt should not be expired")
	}
	if !(Link{ExpiresAt: now}).IsExpired(now) {
		t.Error("ExpiresAt == now should be expired")
	}
	if !(Link{ExpiresAt: now.Add(-time.Second)}).IsExpired(now) {
		t.Error("past ExpiresAt should be expired")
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
			if err := m.Create(ctx, Link{Code: code, TargetURL: "https://example.com"}); err != nil {
				t.Errorf("Create %s: %v", code, err)
			}
			if _, err := m.Get(ctx, code); err != nil {
				t.Errorf("Get %s: %v", code, err)
			}
			_, _ = m.Get(ctx, "shared")
			_ = m.Create(ctx, Link{Code: "shared", TargetURL: "https://shared.com"})
		}(i)
	}
	wg.Wait()
}

func TestMemoryClickStoreGetStats(t *testing.T) {
	cs := NewMemoryClickStore()
	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	err := cs.WriteBatch(ctx, []analytics.Click{
		analytics.NewClick("abc", "Chrome", "ip1", day1),
		analytics.NewClick("abc", "Chrome", "ip2", day1.Add(time.Hour)),
		analytics.NewClick("abc", "Firefox", "ip1", day2),
		analytics.NewClick("abc", "", "ip3", day2.Add(time.Hour)),
		analytics.NewClick("other", "Safari", "ip9", day2),
	})
	if err != nil {
		t.Fatal(err)
	}

	all, err := cs.GetStats(ctx, "abc", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if all.TotalClicks != 4 || all.UniqueVisitors != 3 {
		t.Fatalf("totals = %+v, want 4 clicks / 3 unique", all)
	}
	if len(all.DailyClicks) != 2 || all.DailyClicks[0].Date != "2026-12-20" || all.DailyClicks[0].Clicks != 2 {
		t.Errorf("daily = %+v", all.DailyClicks)
	}
	if len(all.TopUserAgents) != 3 || all.TopUserAgents[0].UserAgent != "Chrome" || all.TopUserAgents[0].Clicks != 2 {
		t.Errorf("top UAs = %+v", all.TopUserAgents)
	}

	windowed, err := cs.GetStats(ctx, "abc", day2, day2.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if windowed.TotalClicks != 2 || windowed.UniqueVisitors != 2 {
		t.Errorf("windowed = %+v, want 2 clicks / 2 unique", windowed)
	}
}
