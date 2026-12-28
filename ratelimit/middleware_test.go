package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func newTestRouter(l *Limiter) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(Middleware(l))
	r.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	return r
}

func newTestRouterWithStore(s Store, m *Metrics) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(MiddlewareWithStore(s, m))
	r.GET("/x", func(c *gin.Context) { c.String(http.StatusOK, "ok") })
	return r
}

func do(r *gin.Engine, remoteAddr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.RemoteAddr = remoteAddr
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestMiddlewareLimits(t *testing.T) {
	r := newTestRouter(New(1, 2))
	for i := 0; i < 2; i++ {
		if w := do(r, "1.1.1.1:1000"); w.Code != http.StatusOK {
			t.Fatalf("request %d = %d, want 200", i+1, w.Code)
		}
	}
	w := do(r, "1.1.1.1:1000")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("code = %d, want 429", w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Errorf("Retry-After = %q, want 1", got)
	}
	if got := w.Body.String(); got != `{"error":"rate limit exceeded"}` {
		t.Errorf("body = %q", got)
	}
}

func TestMiddlewareOtherClientUnaffected(t *testing.T) {
	r := newTestRouter(New(1, 1))
	do(r, "1.1.1.1:1000")
	if w := do(r, "1.1.1.1:1000"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("client A code = %d, want 429", w.Code)
	}
	if w := do(r, "2.2.2.2:1000"); w.Code != http.StatusOK {
		t.Errorf("client B code = %d, want 200", w.Code)
	}
}

func TestRetryAfterSecondsRoundsUp(t *testing.T) {
	for _, tc := range []struct {
		in   int64 // milliseconds
		want int
	}{{1, 1}, {1000, 1}, {1001, 2}, {59500, 60}} {
		if got := retryAfterSeconds(time.Duration(tc.in) * time.Millisecond); got != tc.want {
			t.Errorf("%dms = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestMiddlewareHeadersAndMetrics(t *testing.T) {
	l, now := newTestLimiter() // rate 1/s, burst 3
	var m Metrics
	r := newTestRouterWithStore(l, &m)

	// 3 allowed requests.
	for i := 0; i < 3; i++ {
		w := do(r, "10.0.0.1:5000")
		if w.Code != http.StatusOK {
			t.Fatalf("req %d: code = %d, want 200", i+1, w.Code)
		}
		if got := w.Header().Get("X-RateLimit-Limit"); got != "3" {
			t.Errorf("req %d: X-RateLimit-Limit = %q, want 3", i+1, got)
		}
		wantRem := strconv.Itoa(2 - i)
		if got := w.Header().Get("X-RateLimit-Remaining"); got != wantRem {
			t.Errorf("req %d: X-RateLimit-Remaining = %q, want %s", i+1, got, wantRem)
		}
		wantReset := strconv.FormatInt(now.Add(time.Duration(i+1)*time.Second).Unix(), 10)
		if got := w.Header().Get("X-RateLimit-Reset"); got != wantReset {
			t.Errorf("req %d: X-RateLimit-Reset = %q, want %s", i+1, got, wantReset)
		}
		if got := w.Header().Get("Retry-After"); got != "" {
			t.Errorf("req %d: unexpected Retry-After = %q on allowed response", i+1, got)
		}
	}

	// 4th request denied.
	w := do(r, "10.0.0.1:5000")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("4th req: code = %d, want 429", w.Code)
	}
	if got := w.Header().Get("X-RateLimit-Limit"); got != "3" {
		t.Errorf("denied X-RateLimit-Limit = %q, want 3", got)
	}
	if got := w.Header().Get("X-RateLimit-Remaining"); got != "0" {
		t.Errorf("denied X-RateLimit-Remaining = %q, want 0", got)
	}
	wantReset := strconv.FormatInt(now.Add(time.Second).Unix(), 10)
	if got := w.Header().Get("X-RateLimit-Reset"); got != wantReset {
		t.Errorf("denied X-RateLimit-Reset = %q, want %s", got, wantReset)
	}
	if got := w.Header().Get("Retry-After"); got != "1" {
		t.Errorf("denied Retry-After = %q, want 1", got)
	}

	allowed, denied, fallbacks := m.Snapshot()
	if allowed != 3 || denied != 1 || fallbacks != 0 {
		t.Errorf("metrics = (allowed=%d, denied=%d, fallbacks=%d), want (3, 1, 0)", allowed, denied, fallbacks)
	}
}
