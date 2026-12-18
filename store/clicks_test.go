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
