package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"redirectx/analytics"
	"redirectx/service"
	"redirectx/store"
)

type discardRecorder struct{}

func (discardRecorder) Record(analytics.Click) {}

// benchRedirect measures the redirect handler end to end through the router.
// The request and response recorder are reused, so allocations reported are the
// handler's own plus Gin's.
func benchRedirect(b *testing.B, rec ClickRecorder) {
	gin.SetMode(gin.ReleaseMode)
	svc := service.NewLinkService(store.NewMemory())
	code, err := svc.Create(ctx, "https://example.com/page")
	if err != nil {
		b.Fatal(err)
	}
	h := NewRedirectHandler(svc)
	if rec != nil {
		h.WithAnalytics(rec, "salt")
	}
	r := gin.New()
	RegisterRoutes(r, NewLinkHandler(svc, testBaseURL), h)

	req := httptest.NewRequest(http.MethodGet, "/"+code, nil)
	req.RemoteAddr = "203.0.113.9:1234"
	req.Header.Set("User-Agent", "bench-agent")
	w := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.Body.Reset()
		r.ServeHTTP(w, req)
	}
}

func BenchmarkRedirectNoAnalytics(b *testing.B)   { benchRedirect(b, nil) }
func BenchmarkRedirectWithAnalytics(b *testing.B) { benchRedirect(b, discardRecorder{}) }
