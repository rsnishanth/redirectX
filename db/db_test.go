package db

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"redirectx/migrations"
)

func TestMigrationsList(t *testing.T) {
	migs, err := migrations.List()
	if err != nil {
		t.Fatalf("migrations.List: %v", err)
	}

	wantVersions := []string{
		"001_create_links.sql",
		"002_create_clicks.sql",
		"003_add_link_expires_at.sql",
	}
	if len(migs) != len(wantVersions) {
		t.Fatalf("len(migrations.List()) = %d, want %d", len(migs), len(wantVersions))
	}
	for i, want := range wantVersions {
		if migs[i].Version != want {
			t.Errorf("migs[%d].Version = %q, want %q", i, migs[i].Version, want)
		}
		if strings.TrimSpace(migs[i].SQL) == "" {
			t.Errorf("migs[%d] (%s) has empty SQL", i, migs[i].Version)
		}
	}
}

func TestDefaultPoolConfig(t *testing.T) {
	cfg := DefaultPoolConfig()
	if cfg.MaxConns != 25 {
		t.Errorf("MaxConns = %d, want 25", cfg.MaxConns)
	}
	if cfg.MinConns != 2 {
		t.Errorf("MinConns = %d, want 2", cfg.MinConns)
	}
	if cfg.MaxConnLifetime != 30*time.Minute {
		t.Errorf("MaxConnLifetime = %v, want 30m", cfg.MaxConnLifetime)
	}
	if cfg.MaxConnIdleTime != 5*time.Minute {
		t.Errorf("MaxConnIdleTime = %v, want 5m", cfg.MaxConnIdleTime)
	}
	if cfg.HealthCheckPeriod != time.Minute {
		t.Errorf("HealthCheckPeriod = %v, want 1m", cfg.HealthCheckPeriod)
	}
}

func TestApplyPoolConfig(t *testing.T) {
	baseCfg, err := pgxpool.ParseConfig("postgres://user:pass@localhost:5432/dbname")
	if err != nil {
		t.Fatalf("ParseConfig: %v", err)
	}

	applyPoolConfig(baseCfg, PoolConfig{
		MaxConns:          10,
		MinConns:          20, // should be clamped to MaxConns
		MaxConnLifetime:   15 * time.Minute,
		MaxConnIdleTime:   2 * time.Minute,
		HealthCheckPeriod: 30 * time.Second,
	})

	if baseCfg.MaxConns != 10 {
		t.Errorf("MaxConns = %d, want 10", baseCfg.MaxConns)
	}
	if baseCfg.MinConns != 10 {
		t.Errorf("MinConns = %d, want 10 (clamped)", baseCfg.MinConns)
	}
	if baseCfg.MaxConnLifetime != 15*time.Minute {
		t.Errorf("MaxConnLifetime = %v, want 15m", baseCfg.MaxConnLifetime)
	}
	if baseCfg.MaxConnIdleTime != 2*time.Minute {
		t.Errorf("MaxConnIdleTime = %v, want 2m", baseCfg.MaxConnIdleTime)
	}
	if baseCfg.HealthCheckPeriod != 30*time.Second {
		t.Errorf("HealthCheckPeriod = %v, want 30s", baseCfg.HealthCheckPeriod)
	}

	// Non-positive values should leave existing settings untouched.
	applyPoolConfig(baseCfg, PoolConfig{
		MaxConns:          0,
		MinConns:          -1,
		MaxConnLifetime:   -time.Second,
		MaxConnIdleTime:   0,
		HealthCheckPeriod: 0,
	})
	if baseCfg.MaxConns != 10 || baseCfg.MinConns != 10 || baseCfg.MaxConnLifetime != 15*time.Minute {
		t.Errorf("non-positive values overwrote config: %+v", baseCfg)
	}
}

func TestMigrateIdempotent(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}

	ctx := context.Background()

	pool1, err := NewPool(ctx, url)
	if err != nil {
		t.Fatalf("first NewPool: %v", err)
	}
	pool1.Close()

	pool2, err := NewPool(ctx, url)
	if err != nil {
		t.Fatalf("second NewPool: %v", err)
	}
	defer pool2.Close()

	rows, err := pool2.Query(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	defer rows.Close()

	got := make(map[string]bool)
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			t.Fatalf("scan version: %v", err)
		}
		got[version] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate schema_migrations: %v", err)
	}

	wantVersions := []string{
		"001_create_links.sql",
		"002_create_clicks.sql",
		"003_add_link_expires_at.sql",
	}
	for _, v := range wantVersions {
		if !got[v] {
			t.Errorf("schema_migrations missing version %q (got: %v)", v, got)
		}
	}

	var columnExists bool
	err = pool2.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = current_schema()
			  AND table_name = 'links'
			  AND column_name = 'expires_at'
		)
	`).Scan(&columnExists)
	if err != nil {
		t.Fatalf("check links.expires_at column: %v", err)
	}
	if !columnExists {
		t.Error("expected column expires_at to exist on table links")
	}
}

func TestMigrateConcurrent(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}

	ctx := context.Background()
	pool, err := NewPool(ctx, url)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	const workers = 5
	start := make(chan struct{})
	errs := make(chan error, workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			errs <- Migrate(ctx, pool)
		}()
	}

	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Errorf("concurrent Migrate failed: %v", err)
		}
	}
}
