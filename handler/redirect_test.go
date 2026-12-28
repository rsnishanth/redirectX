package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"redirectx/analytics"
	"redirectx/service"
	"redirectx/store"
)

var ctx = context.Background()

func newRedirectRouter() (*gin.Engine, *service.LinkService) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	svc := service.NewLinkService(store.NewMemory())
	RegisterRoutes(r, NewLinkHandler(svc, testBaseURL), NewRedirectHandler(svc))
	return r, svc
}

func get(r *gin.Engine, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestRedirectExistingCode(t *testing.T) {
	r, svc := newRedirectRouter()
	const target = "https://example.com/page?q=1"
	code, err := svc.Create(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	w := get(r, "/"+code)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != target {
		t.Errorf("Location = %q, want %q", loc, target)
	}
}

func TestRedirectUnknownCode(t *testing.T) {
	r, _ := newRedirectRouter()
	w := get(r, "/nope123")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if got := w.Body.String(); got != `{"error":"not found"}` {
		t.Errorf("body = %s", got)
	}
}

func TestRedirectExpiredCodeReturns410(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ms := store.NewMemory()
	_ = ms.Create(ctx, store.Link{
		Code:      "oldlink",
		TargetURL: "https://example.com/expired",
		ExpiresAt: time.Now().UTC().Add(-time.Minute),
	})
	svc := service.NewLinkService(ms)
	rec := &fakeRecorder{}
	r := gin.New()
	RegisterRoutes(r, NewLinkHandler(svc, testBaseURL), NewRedirectHandler(svc).WithAnalytics(rec, "salt"))

	w := get(r, "/oldlink")
	if w.Code != http.StatusGone {
		t.Fatalf("status = %d, want 410", w.Code)
	}
	if got := w.Body.String(); got != `{"error":"link expired"}` {
		t.Errorf("body = %s", got)
	}
	if len(rec.clicks) != 0 {
		t.Errorf("clicks for expired link = %d, want 0", len(rec.clicks))
	}
}

func TestRedirectAfterCreateViaAPI(t *testing.T) {
	r, _ := newRedirectRouter()
	w := postLink(r, `{"url":"https://example.com/x"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d", w.Code)
	}
	var created struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	code := created.Code
	w = get(r, "/"+code)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "https://example.com/x" {
		t.Errorf("status = %d, Location = %q", w.Code, w.Header().Get("Location"))
	}
}

func TestStaticRoutesNotShadowedByCode(t *testing.T) {
	r, _ := newRedirectRouter()
	if w := get(r, "/health"); w.Code != http.StatusOK {
		t.Errorf("/health status = %d, want 200", w.Code)
	}
	if w := postLink(r, `{"url":"https://example.com"}`); w.Code != http.StatusCreated {
		t.Errorf("POST /api/links status = %d, want 201", w.Code)
	}
}

type fakeRecorder struct {
	mu     sync.Mutex
	clicks []analytics.Click
}

func (f *fakeRecorder) Record(c analytics.Click) {
	f.mu.Lock()
	f.clicks = append(f.clicks, c)
	f.mu.Unlock()
}

func TestRedirectRecordsClick(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := service.NewLinkService(store.NewMemory())
	rec := &fakeRecorder{}
	r := gin.New()
	RegisterRoutes(r, NewLinkHandler(svc, testBaseURL), NewRedirectHandler(svc).WithAnalytics(rec, "salt"))
	code, err := svc.Create(ctx, "https://example.com/p")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/"+code, nil)
	req.Header.Set("User-Agent", "test-agent")
	req.RemoteAddr = "203.0.113.9:1234"
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("status = %d", w.Code)
	}
	if len(rec.clicks) != 1 {
		t.Fatalf("clicks = %d, want 1", len(rec.clicks))
	}
	c := rec.clicks[0]
	if c.Code != code || c.UserAgent != "test-agent" || c.IPHash != analytics.HashIP("203.0.113.9", "salt") {
		t.Errorf("click = %+v", c)
	}

	if w := get(r, "/nope123"); w.Code != http.StatusNotFound {
		t.Fatalf("status = %d", w.Code)
	}
	if len(rec.clicks) != 1 {
		t.Errorf("clicks after 404 = %d, want 1", len(rec.clicks))
	}
}
