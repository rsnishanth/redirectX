package metrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"redirectx/analytics"
	"redirectx/cache"
	"redirectx/ratelimit"
	"redirectx/store"
)

type noopWriter struct{}

func (noopWriter) WriteBatch(context.Context, []analytics.Click) error { return nil }

type memCache map[string]string

func (m memCache) Get(_ context.Context, key string) (string, error) {
	v, ok := m[key]
	if !ok {
		return "", cache.ErrCacheMiss
	}
	return v, nil
}

func (m memCache) Set(_ context.Context, key, value string, _ time.Duration) error {
	m[key] = value
	return nil
}

func (m memCache) Delete(_ context.Context, key string) error {
	delete(m, key)
	return nil
}

func TestHTTPAndSubsystemMetricsExposition(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cm := &cache.Metrics{}
	cs := cache.NewCachedLinkStore(store.NewMemory(), memCache{}, cm)
	_ = cs.Create(context.Background(), store.Link{Code: "abc", TargetURL: "https://example.com"})
	_, _ = cs.Get(context.Background(), "abc")
	_, _ = cs.Get(context.Background(), "missing")
	_, _ = cs.Get(context.Background(), "missing")

	rec := analytics.NewRecorder(noopWriter{}, 1)
	rec.Record(analytics.Click{Code: "abc"})
	rec.Record(analytics.Click{Code: "abc"}) // dropped because buffer=1 and Run not started

	redirectRL := &ratelimit.Metrics{}
	redirectRL.IncAllowed()
	redirectRL.IncDenied()
	redirectRL.IncFallback()

	writeRL := &ratelimit.Metrics{}
	writeRL.IncAllowed()

	reg := New(Options{
		CacheMetrics:    cm,
		Analytics:       rec,
		RedirectRLStats: redirectRL,
		WriteRLStats:    writeRL,
	})

	r := gin.New()
	r.Use(reg.Middleware())
	r.GET("/metrics", reg.Handler())
	r.GET("/:code", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "https://example.com")
	})

	// Hit redirect route and an unmatched multi-segment path.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/abc", nil))
	if w.Code != http.StatusFound {
		t.Fatalf("redirect status = %d", w.Code)
	}
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/no/such/path", nil))
	if w2.Code != http.StatusNotFound {
		t.Fatalf("unmatched status = %d", w2.Code)
	}

	// Scrape /metrics.
	mw := httptest.NewRecorder()
	r.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if mw.Code != http.StatusOK {
		t.Fatalf("/metrics status = %d", mw.Code)
	}
	body := mw.Body.String()

	wantSnippets := []string{
		`redirectx_http_requests_total{method="GET",route="/:code",status="302"} 1`,
		`redirectx_http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`redirectx_http_request_duration_seconds_count{method="GET",route="/:code"} 1`,
		`redirectx_cache_operations_total{result="hit"} 1`,
		`redirectx_cache_operations_total{result="miss"} 1`,
		`redirectx_cache_operations_total{result="negative_hit"} 1`,
		`redirectx_analytics_clicks_total{outcome="recorded"} 1`,
		`redirectx_analytics_clicks_total{outcome="dropped"} 1`,
		`redirectx_analytics_queue_depth 1`,
		`redirectx_ratelimit_decisions_total{outcome="allowed",tier="redirect"} 1`,
		`redirectx_ratelimit_decisions_total{outcome="denied",tier="redirect"} 1`,
		`redirectx_ratelimit_decisions_total{outcome="fallback",tier="redirect"} 1`,
		`redirectx_ratelimit_decisions_total{outcome="allowed",tier="api"} 1`,
	}
	for _, s := range wantSnippets {
		if !strings.Contains(body, s) {
			t.Errorf("metrics output missing %q\nfull output:\n%s", s, body)
		}
	}
	// Ensure raw paths never leak as route labels (cardinality protection).
	if strings.Contains(body, `route="/abc"`) || strings.Contains(body, `route="/no/such/path"`) {
		t.Errorf("raw request path leaked into Prometheus route label:\n%s", body)
	}
}

func TestNilOptionsSafe(t *testing.T) {
	gin.SetMode(gin.TestMode)
	reg := New(Options{})
	r := gin.New()
	r.GET("/metrics", reg.Handler())

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d", w.Code)
	}
}
