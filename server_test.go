package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"redirectx/cache"
	"redirectx/config"
	"redirectx/handler"
	"redirectx/store"
)

func defaultTestConfig() config.Config {
	return config.Config{
		Port:                 "0",
		BaseURL:              "http://localhost:8080",
		RateLimitPerMin:      100,
		WriteRateLimitPerMin: 30,
		RateLimitMaxClients:  1000,
		AnalyticsBuffer:      1000,
		MetricsEnabled:       true,
	}
}

func doReq(r http.Handler, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	req.RemoteAddr = "203.0.113.10:4321"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestServerHTTPTimeoutsConfigured(t *testing.T) {
	a, err := buildApp(defaultTestConfig(), appDeps{linkStore: store.NewMemory()})
	if err != nil {
		t.Fatalf("buildApp: %v", err)
	}
	defer func() { _ = a.Shutdown(context.Background()) }()

	srv := a.httpServer
	if srv.ReadHeaderTimeout <= 0 || srv.ReadTimeout <= 0 || srv.WriteTimeout <= 0 || srv.IdleTimeout <= 0 {
		t.Errorf("expected all HTTP timeouts configured: %+v", srv)
	}
	if srv.MaxHeaderBytes != maxHeaderBytes {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, maxHeaderBytes)
	}
}

func TestServerFullLifecycleAndAnalyticsFlush(t *testing.T) {
	cfg := defaultTestConfig()
	cfg.IPHashSalt = "test-salt"
	clicks := store.NewMemoryClickStore()

	a, err := buildApp(cfg, appDeps{
		linkStore:   store.NewMemory(),
		clickWriter: clicks,
		clickReader: clicks,
	})
	if err != nil {
		t.Fatalf("buildApp: %v", err)
	}

	// Create link with custom code and TTL.
	w := doReq(a.router, http.MethodPost, "/api/links", `{"url":"https://example.com/guide","custom_code":"guide","ttl_seconds":3600}`, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body = %s", w.Code, w.Body)
	}
	if w.Header().Get(handler.RequestIDHeader) == "" {
		t.Error("expected X-Request-ID header on response")
	}

	// Inspect metadata.
	metaW := doReq(a.router, http.MethodGet, "/api/links/guide", "", nil)
	if metaW.Code != http.StatusOK {
		t.Fatalf("get metadata = %d; body = %s", metaW.Code, metaW.Body)
	}

	// Trigger two redirects.
	for i := 0; i < 2; i++ {
		rw := doReq(a.router, http.MethodGet, "/guide", "", map[string]string{"User-Agent": "TestBrowser/1.0"})
		if rw.Code != http.StatusFound || rw.Header().Get("Location") != "https://example.com/guide" {
			t.Fatalf("redirect %d = %d, loc=%q", i+1, rw.Code, rw.Header().Get("Location"))
		}
	}

	// Shutdown flushes buffered clicks synchronously.
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	stats, err := clicks.GetStats(context.Background(), "guide", time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if stats.TotalClicks != 2 || stats.UniqueVisitors != 1 {
		t.Errorf("flushed stats = %+v, want 2 clicks / 1 unique", stats)
	}
}

func TestServerReadinessAndDraining(t *testing.T) {
	a, err := buildApp(defaultTestConfig(), appDeps{linkStore: store.NewMemory()})
	if err != nil {
		t.Fatalf("buildApp: %v", err)
	}
	defer func() { _ = a.Shutdown(context.Background()) }()

	if w := doReq(a.router, http.MethodGet, "/health", "", nil); w.Code != http.StatusOK {
		t.Fatalf("/health = %d, want 200", w.Code)
	}
	if w := doReq(a.router, http.MethodGet, "/ready", "", nil); w.Code != http.StatusOK {
		t.Fatalf("/ready = %d, want 200", w.Code)
	}

	a.health.SetDraining(true)
	if w := doReq(a.router, http.MethodGet, "/ready", "", nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("/ready while draining = %d, want 503", w.Code)
	}
	if w := doReq(a.router, http.MethodGet, "/health", "", nil); w.Code != http.StatusOK {
		t.Fatalf("/health while draining = %d, want 200", w.Code)
	}
}

func TestServerDualTierRateLimitingAndExemptions(t *testing.T) {
	cfg := defaultTestConfig()
	cfg.WriteRateLimitPerMin = 2
	cfg.RateLimitPerMin = 5

	a, err := buildApp(cfg, appDeps{linkStore: store.NewMemory()})
	if err != nil {
		t.Fatalf("buildApp: %v", err)
	}
	defer func() { _ = a.Shutdown(context.Background()) }()

	// Exhaust API write tier (burst 2).
	var code string
	for i := 0; i < 2; i++ {
		w := doReq(a.router, http.MethodPost, "/api/links", `{"url":"https://example.com/x"}`, nil)
		if w.Code != http.StatusCreated {
			t.Fatalf("create %d = %d, want 201", i+1, w.Code)
		}
		if w.Header().Get("X-RateLimit-Limit") != "2" {
			t.Errorf("X-RateLimit-Limit = %q, want 2", w.Header().Get("X-RateLimit-Limit"))
		}
		var resp struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		code = resp.Code
	}

	denied := doReq(a.router, http.MethodPost, "/api/links", `{"url":"https://example.com/y"}`, nil)
	if denied.Code != http.StatusTooManyRequests {
		t.Fatalf("3rd create = %d, want 429", denied.Code)
	}
	if denied.Header().Get("Retry-After") == "" {
		t.Error("expected Retry-After header on 429")
	}

	// Redirect tier is independent and still succeeds.
	redir := doReq(a.router, http.MethodGet, "/"+code, "", nil)
	if redir.Code != http.StatusFound {
		t.Fatalf("redirect while API rate-limited = %d, want 302", redir.Code)
	}
	if redir.Header().Get("X-RateLimit-Limit") != "5" {
		t.Errorf("redirect X-RateLimit-Limit = %q, want 5", redir.Header().Get("X-RateLimit-Limit"))
	}

	// Operational endpoints remain exempt even after rate-limit exhaustion.
	for _, path := range []string{"/health", "/ready", "/metrics"} {
		if w := doReq(a.router, http.MethodGet, path, "", nil); w.Code != http.StatusOK {
			t.Errorf("%s status = %d, want 200", path, w.Code)
		}
	}
}

func TestServerAPIKeyProtection(t *testing.T) {
	cfg := defaultTestConfig()
	cfg.APIKey = "top-secret-key"

	a, err := buildApp(cfg, appDeps{linkStore: store.NewMemory()})
	if err != nil {
		t.Fatalf("buildApp: %v", err)
	}
	defer func() { _ = a.Shutdown(context.Background()) }()

	// Unauthenticated create fails with 401.
	if w := doReq(a.router, http.MethodPost, "/api/links", `{"url":"https://example.com"}`, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated create = %d, want 401", w.Code)
	}

	// Valid Bearer token succeeds.
	w := doReq(a.router, http.MethodPost, "/api/links", `{"url":"https://example.com/auth","custom_code":"auth1"}`, map[string]string{
		"Authorization": "Bearer top-secret-key",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("authenticated create = %d, want 201", w.Code)
	}

	// Public redirect works WITHOUT API key.
	if rw := doReq(a.router, http.MethodGet, "/auth1", "", nil); rw.Code != http.StatusFound {
		t.Fatalf("public redirect = %d, want 302", rw.Code)
	}

	// Delete requires API key and accepts X-API-Key.
	if dw := doReq(a.router, http.MethodDelete, "/api/links/auth1", "", nil); dw.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated delete = %d, want 401", dw.Code)
	}
	if dw := doReq(a.router, http.MethodDelete, "/api/links/auth1", "", map[string]string{"X-API-Key": "top-secret-key"}); dw.Code != http.StatusNoContent {
		t.Fatalf("authenticated delete = %d, want 204", dw.Code)
	}
}

func TestServerRequestIDAndMetrics(t *testing.T) {
	a, err := buildApp(defaultTestConfig(), appDeps{linkStore: store.NewMemory()})
	if err != nil {
		t.Fatalf("buildApp: %v", err)
	}
	defer func() { _ = a.Shutdown(context.Background()) }()

	w := doReq(a.router, http.MethodPost, "/api/links", `{"url":"https://example.com/m"}`, map[string]string{
		handler.RequestIDHeader: "trace-req-123",
	})
	if w.Header().Get(handler.RequestIDHeader) != "trace-req-123" {
		t.Errorf("X-Request-ID = %q, want trace-req-123", w.Header().Get(handler.RequestIDHeader))
	}

	mw := doReq(a.router, http.MethodGet, "/metrics", "", nil)
	if mw.Code != http.StatusOK {
		t.Fatalf("/metrics = %d, want 200", mw.Code)
	}
	body := mw.Body.String()
	for _, want := range []string{
		`redirectx_http_requests_total{method="POST",route="/api/links",status="201"} 1`,
		`redirectx_ratelimit_decisions_total{outcome="allowed",tier="api"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics missing %q", want)
		}
	}
}

func TestDebugServerIsolated(t *testing.T) {
	cm := &cache.Metrics{}
	ds := newDebugServer("127.0.0.1:0", nil, cm)
	if ds.Handler == nil || ds.ReadHeaderTimeout <= 0 {
		t.Fatalf("unexpected debug server config: %+v", ds)
	}

	w := httptest.NewRecorder()
	ds.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/debug/vars", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("/debug/vars = %d, want 200", w.Code)
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid debug vars JSON: %v", err)
	}
	if _, ok := payload["analytics_dropped"]; !ok {
		t.Errorf("missing analytics_dropped in %v", payload)
	}
	if _, ok := payload["cache"]; !ok {
		t.Errorf("missing cache in %v", payload)
	}
}

func TestServerLivePostgresAndRedisE2E(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	redisURL := os.Getenv("TEST_REDIS_URL")
	if dbURL == "" || redisURL == "" {
		t.Skip("TEST_DATABASE_URL and TEST_REDIS_URL must both be set")
	}

	cfg := defaultTestConfig()
	cfg.DatabaseURL = dbURL
	cfg.RedisURL = redisURL
	cfg.DBMaxConns = 10
	cfg.DBMinConns = 1
	cfg.IPHashSalt = "e2e-salt"

	a, err := newApp(cfg)
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}

	// /ready checks both Postgres and Redis live.
	rw := doReq(a.router, http.MethodGet, "/ready", "", nil)
	if rw.Code != http.StatusOK {
		t.Fatalf("/ready = %d; body = %s", rw.Code, rw.Body)
	}
	if !strings.Contains(rw.Body.String(), `"database":"ok"`) || !strings.Contains(rw.Body.String(), `"redis":"ok"`) {
		t.Errorf("unexpected /ready body: %s", rw.Body)
	}

	code := fmt.Sprintf("e2e%09d", time.Now().UnixNano()%1e9)
	cw := doReq(a.router, http.MethodPost, "/api/links", fmt.Sprintf(`{"url":"https://example.com/e2e","custom_code":"%s"}`, code), nil)
	if cw.Code != http.StatusCreated {
		t.Fatalf("create = %d; body = %s", cw.Code, cw.Body)
	}

	// Redirect hits warm Redis cache and queues click.
	if w := doReq(a.router, http.MethodGet, "/"+code, "", map[string]string{"User-Agent": "E2EAgent"}); w.Code != http.StatusFound {
		t.Fatalf("redirect = %d, want 302", w.Code)
	}

	// Delete invalidates Redis cache immediately.
	if dw := doReq(a.router, http.MethodDelete, "/api/links/"+code, "", nil); dw.Code != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", dw.Code)
	}
	if after := doReq(a.router, http.MethodGet, "/"+code, "", nil); after.Code != http.StatusNotFound {
		t.Fatalf("redirect after delete = %d, want 404", after.Code)
	}

	// Prometheus /metrics exposes DB pool and cache metrics.
	mw := doReq(a.router, http.MethodGet, "/metrics", "", nil)
	if mw.Code != http.StatusOK || !strings.Contains(mw.Body.String(), "redirectx_db_pool_connections") ||
		!strings.Contains(mw.Body.String(), "redirectx_cache_operations_total") {
		t.Errorf("missing expected Prometheus metrics in /metrics")
	}

	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}
