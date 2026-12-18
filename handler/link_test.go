package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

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
	var resp struct {
		Code     string `json:"code"`
		ShortURL string `json:"short_url"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code == "" || resp.ShortURL != testBaseURL+"/"+resp.Code {
		t.Errorf("unexpected response %+v", resp)
	}
}

func TestCreateLinkBadRequests(t *testing.T) {
	tests := []struct{ name, body string }{
		{"invalid url", `{"url":"ftp://example.com"}`},
		{"missing url", `{}`},
		{"self url", `{"url":"http://localhost:8080/abc"}`},
		{"malformed json", `{"url":`},
		{"empty body", ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postLink(newTestRouter(), tt.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", w.Code)
			}
			var resp map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp["error"] == "" {
				t.Errorf("body = %s, want {\"error\": ...}", w.Body)
			}
		})
	}
}
