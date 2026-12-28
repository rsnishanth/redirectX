package store_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"redirectx/analytics"
	"redirectx/db"
	"redirectx/store"
)

func TestPostgresClickWriterWriteBatch(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.NewPool(ctx, url)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)

	code := uniqueCode(t)
	now := time.Now()
	var batch []analytics.Click
	for i := 0; i < 50; i++ {
		batch = append(batch, analytics.NewClick(code, fmt.Sprintf("ua-%d", i), analytics.HashIP("1.2.3.4", "s"), now))
	}
	if err := store.NewPostgresClickWriter(pool).WriteBatch(ctx, batch); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM clicks WHERE code = $1", code).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != len(batch) {
		t.Errorf("rows = %d, want %d", n, len(batch))
	}
}

func TestPostgresClickWriterGetStats(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.NewPool(ctx, url)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)

	w := store.NewPostgresClickWriter(pool)
	code := uniqueCode(t)
	day1 := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 14, 0, 0, 0, time.UTC)

	batch := []analytics.Click{
		analytics.NewClick(code, "Chrome", analytics.HashIP("10.0.0.1", "s"), day1),
		analytics.NewClick(code, "Chrome", analytics.HashIP("10.0.0.2", "s"), day1.Add(time.Hour)),
		analytics.NewClick(code, "Firefox", analytics.HashIP("10.0.0.1", "s"), day2),
		analytics.NewClick(code, "", analytics.HashIP("10.0.0.3", "s"), day2.Add(time.Hour)),
	}
	if err := w.WriteBatch(ctx, batch); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}

	all, err := w.GetStats(ctx, code, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("GetStats all: %v", err)
	}
	if all.TotalClicks != 4 || all.UniqueVisitors != 3 {
		t.Fatalf("all stats = %+v, want 4 total / 3 unique", all)
	}
	if len(all.DailyClicks) != 2 || all.DailyClicks[0].Date != "2026-12-20" || all.DailyClicks[0].Clicks != 2 ||
		all.DailyClicks[1].Date != "2026-12-21" || all.DailyClicks[1].Clicks != 2 {
		t.Errorf("daily = %+v", all.DailyClicks)
	}
	if len(all.TopUserAgents) != 3 || all.TopUserAgents[0].UserAgent != "Chrome" || all.TopUserAgents[0].Clicks != 2 {
		t.Errorf("top UAs = %+v", all.TopUserAgents)
	}

	windowed, err := w.GetStats(ctx, code, day2, day2.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("GetStats windowed: %v", err)
	}
	if windowed.TotalClicks != 2 || windowed.UniqueVisitors != 2 {
		t.Errorf("windowed stats = %+v, want 2 total / 2 unique", windowed)
	}
}
