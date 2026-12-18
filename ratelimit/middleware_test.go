package ratelimit

import (
	"net/http"
	"net/http/httptest"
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
