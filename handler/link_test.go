package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"redirectx/analytics"
	"redirectx/service"
	"redirectx/store"
)

const testBaseURL = "http://localhost:8080"

func newTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	svc := service.NewLinkService(store.NewMemory())
	RegisterRoutes(r, NewLinkHandler(svc, testBaseURL), NewRedirectHandler(svc))
	return r
}

func newTestRouterWithAnalytics() (*gin.Engine, *store.MemoryClickStore) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	clicks := store.NewMemoryClickStore()
	svc := service.NewLinkService(store.NewMemory()).WithClickReader(clicks)
	RegisterRoutes(r, NewLinkHandler(svc, testBaseURL), NewRedirectHandler(svc))
	return r, clicks
}

func postLink(r *gin.Engine, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/links", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestCreateLinkSuccess(t *testing.T) {
	w := postLink(newTestRouter(), `{"url":"https://example.com/page"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", w.Code, w.Body)
	}
	var resp linkResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code == "" || resp.ShortURL != testBaseURL+"/"+resp.Code || resp.TargetURL != "https://example.com/page" {
		t.Errorf("unexpected response %+v", resp)
	}
	if resp.CreatedAt.IsZero() || resp.ExpiresAt != nil {
		t.Errorf("unexpected timestamps %+v", resp)
	}
}

func TestCreateCustomCodeAndTTL(t *testing.T) {
	r := newTestRouter()
	w := postLink(r, `{"url":"https://example.com/docs","custom_code":"go-docs","ttl_seconds":3600}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", w.Code, w.Body)
	}
	var resp linkResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != "go-docs" || resp.ExpiresAt == nil {
		t.Fatalf("unexpected response %+v", resp)
	}

	// Duplicate custom code returns 409 Conflict.
	dup := postLink(r, `{"url":"https://example.com/other","custom_code":"go-docs"}`)
	if dup.Code != http.StatusConflict {
		t.Errorf("duplicate status = %d, want 409; body %s", dup.Code, dup.Body)
	}
}

func TestCreateLinkBadRequests(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"invalid url", `{"url":"ftp://example.com"}`, http.StatusBadRequest},
		{"missing url", `{}`, http.StatusBadRequest},
		{"self url", `{"url":"http://localhost:8080/abc"}`, http.StatusBadRequest},
		{"malformed json", `{"url":`, http.StatusBadRequest},
		{"empty body", ``, http.StatusBadRequest},
		{"unknown field", `{"url":"https://example.com","extra":true}`, http.StatusBadRequest},
		{"trailing json", `{"url":"https://example.com"}{}`, http.StatusBadRequest},
		{"reserved custom code", `{"url":"https://example.com","custom_code":"ready"}`, http.StatusBadRequest},
		{"short custom code", `{"url":"https://example.com","custom_code":"ab"}`, http.StatusBadRequest},
		{"negative ttl", `{"url":"https://example.com","ttl_seconds":-5}`, http.StatusBadRequest},
		{"body too large", `{"url":"https://example.com/` + strings.Repeat("a", maxCreateBodyBytes) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postLink(newTestRouter(), tt.body)
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d; body %s", w.Code, tt.status, w.Body)
			}
			var resp map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp["error"] == "" {
				t.Errorf("body = %s, want {\"error\": ...}", w.Body)
			}
		})
	}
}

func TestGetAndDeleteLink(t *testing.T) {
	r := newTestRouter()
	w := postLink(r, `{"url":"https://example.com/a","custom_code":"meta1"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d", w.Code)
	}

	got := get(r, "/api/links/meta1")
	if got.Code != http.StatusOK {
		t.Fatalf("get = %d; body %s", got.Code, got.Body)
	}
	var meta linkResponse
	if err := json.Unmarshal(got.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Code != "meta1" || meta.TargetURL != "https://example.com/a" || meta.Expired == nil || *meta.Expired {
		t.Errorf("meta = %+v", meta)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/links/meta1", nil)
	delW := httptest.NewRecorder()
	r.ServeHTTP(delW, delReq)
	if delW.Code != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", delW.Code)
	}

	if after := get(r, "/api/links/meta1"); after.Code != http.StatusNotFound {
		t.Errorf("get after delete = %d, want 404", after.Code)
	}
	if redir := get(r, "/meta1"); redir.Code != http.StatusNotFound {
		t.Errorf("redirect after delete = %d, want 404", redir.Code)
	}

	delAgain := httptest.NewRecorder()
	r.ServeHTTP(delAgain, httptest.NewRequest(http.MethodDelete, "/api/links/meta1", nil))
	if delAgain.Code != http.StatusNotFound {
		t.Errorf("second delete = %d, want 404", delAgain.Code)
	}
}

func TestLinkStatsEndpoint(t *testing.T) {
	r, clicks := newTestRouterWithAnalytics()
	w := postLink(r, `{"url":"https://example.com/s","custom_code":"stat1"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d", w.Code)
	}

	now := time.Now().UTC()
	_ = clicks.WriteBatch(ctx, []analytics.Click{
		analytics.NewClick("stat1", "Chrome", "h1", now.Add(-time.Hour)),
		analytics.NewClick("stat1", "Chrome", "h2", now.Add(-2*time.Hour)),
		analytics.NewClick("stat1", "Safari", "h1", now.Add(-10*24*time.Hour)),
	})

	resp7d := get(r, "/api/links/stat1/stats?window=7d")
	if resp7d.Code != http.StatusOK {
		t.Fatalf("stats 7d = %d; body %s", resp7d.Code, resp7d.Body)
	}
	var s7 statsResponse
	if err := json.Unmarshal(resp7d.Body.Bytes(), &s7); err != nil {
		t.Fatal(err)
	}
	if s7.Window != "7d" || s7.TotalClicks != 2 || s7.UniqueVisitors != 2 {
		t.Errorf("7d stats = %+v", s7)
	}

	respAll := get(r, "/api/links/stat1/stats?window=all")
	if respAll.Code != http.StatusOK {
		t.Fatalf("stats all = %d", respAll.Code)
	}
	var sAll statsResponse
	_ = json.Unmarshal(respAll.Body.Bytes(), &sAll)
	if sAll.TotalClicks != 3 || sAll.UniqueVisitors != 2 {
		t.Errorf("all stats = %+v", sAll)
	}

	if bad := get(r, "/api/links/stat1/stats?window=999d"); bad.Code != http.StatusBadRequest {
		t.Errorf("invalid window = %d, want 400", bad.Code)
	}
	if missing := get(r, "/api/links/unknown/stats"); missing.Code != http.StatusNotFound {
		t.Errorf("missing link stats = %d, want 404", missing.Code)
	}

	// Router without ClickReader returns 503.
	noAnalytics := newTestRouter()
	postLink(noAnalytics, `{"url":"https://example.com/s","custom_code":"stat2"}`)
	if unavail := get(noAnalytics, "/api/links/stat2/stats"); unavail.Code != http.StatusServiceUnavailable {
		t.Errorf("analytics disabled = %d, want 503", unavail.Code)
	}
}
