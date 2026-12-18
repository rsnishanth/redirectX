package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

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
