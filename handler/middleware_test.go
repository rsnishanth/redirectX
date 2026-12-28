package handler

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRequestID_GeneratesWhenMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestID())

	var ctxID string
	r.GET("/ping", func(c *gin.Context) {
		ctxID = GetRequestID(c)
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ping", nil))

	headerID := w.Header().Get(RequestIDHeader)
	if len(headerID) != 32 {
		t.Fatalf("generated %s = %q (len %d), want 32 hex chars", RequestIDHeader, headerID, len(headerID))
	}
	if _, err := hex.DecodeString(headerID); err != nil {
		t.Errorf("generated %s = %q is not valid hex: %v", RequestIDHeader, headerID, err)
	}
	if ctxID != headerID {
		t.Errorf("context request_id = %q, header = %q", ctxID, headerID)
	}

	// Subsequent request generates a distinct ID.
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if w2.Header().Get(RequestIDHeader) == headerID {
		t.Errorf("expected unique request IDs across requests, got duplicate %q", headerID)
	}
}

func TestRequestID_PropagatesValidClientID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestID())

	var ctxID string
	r.GET("/ping", func(c *gin.Context) {
		ctxID = GetRequestID(c)
		c.Status(http.StatusOK)
	})

	validIDs := []string{
		"a",
		"req-123_abc.456/789",
		strings.Repeat("x", 64),
		"!#$%&'*+-.^_`|~",
	}

	for _, id := range validIDs {
		req := httptest.NewRequest(http.MethodGet, "/ping", nil)
		req.Header.Set(RequestIDHeader, id)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		if got := w.Header().Get(RequestIDHeader); got != id {
			t.Errorf("header = %q, want propagated %q", got, id)
		}
		if ctxID != id {
			t.Errorf("ctxID = %q, want propagated %q", ctxID, id)
		}
	}
}

func TestRequestID_ReplacesInvalidClientID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequestID())

	var ctxID string
	r.GET("/ping", func(c *gin.Context) {
		ctxID = GetRequestID(c)
		c.Status(http.StatusOK)
	})

	invalidIDs := []struct {
		name string
		val  string
	}{
		{name: "contains space", val: "bad id"},
		{name: "contains CRLF", val: "bad\r\nid"},
		{name: "contains tab", val: "bad\tid"},
		{name: "contains DEL", val: "bad\x7fid"},
		{name: "non-ASCII", val: "req-é"},
		{name: "exceeds 64 chars", val: strings.Repeat("a", 65)},
	}

	for _, tc := range invalidIDs {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			req.Header[RequestIDHeader] = []string{tc.val}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			got := w.Header().Get(RequestIDHeader)
			if got == tc.val {
				t.Fatalf("expected invalid ID %q to be replaced", tc.val)
			}
			if len(got) != 32 {
				t.Errorf("replacement ID = %q (len %d), want 32 hex chars", got, len(got))
			}
			if _, err := hex.DecodeString(got); err != nil {
				t.Errorf("replacement ID = %q is not valid hex: %v", got, err)
			}
			if ctxID != got {
				t.Errorf("ctxID = %q, header = %q", ctxID, got)
			}
		})
	}
}

func TestGetRequestID_UnsetOrNil(t *testing.T) {
	if got := GetRequestID(nil); got != "" {
		t.Errorf("GetRequestID(nil) = %q, want empty", got)
	}
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	if got := GetRequestID(c); got != "" {
		t.Errorf("GetRequestID(empty ctx) = %q, want empty", got)
	}
}

func TestAPIKeyAuth_DisabledWhenEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(APIKeyAuth(""))
	r.GET("/api/links", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/links", nil))

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestAPIKeyAuth_Enforced(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const secret = "s3cr3t-api-key"

	cases := []struct {
		name       string
		headers    map[string]string
		wantStatus int
		wantCalled bool
	}{
		{
			name:       "valid X-API-Key",
			headers:    map[string]string{"X-API-Key": secret},
			wantStatus: http.StatusOK,
			wantCalled: true,
		},
		{
			name:       "valid Authorization Bearer",
			headers:    map[string]string{"Authorization": "Bearer " + secret},
			wantStatus: http.StatusOK,
			wantCalled: true,
		},
		{
			name:       "valid Authorization lowercase bearer",
			headers:    map[string]string{"Authorization": "bearer " + secret},
			wantStatus: http.StatusOK,
			wantCalled: true,
		},
		{
			name:       "valid Authorization uppercase BEARER",
			headers:    map[string]string{"Authorization": "BEARER " + secret},
			wantStatus: http.StatusOK,
			wantCalled: true,
		},
		{
			name:       "missing credentials",
			headers:    nil,
			wantStatus: http.StatusUnauthorized,
			wantCalled: false,
		},
		{
			name:       "wrong X-API-Key",
			headers:    map[string]string{"X-API-Key": "wrong-key"},
			wantStatus: http.StatusUnauthorized,
			wantCalled: false,
		},
		{
			name:       "wrong Bearer token",
			headers:    map[string]string{"Authorization": "Bearer wrong-key"},
			wantStatus: http.StatusUnauthorized,
			wantCalled: false,
		},
		{
			name:       "non-Bearer scheme rejected",
			headers:    map[string]string{"Authorization": "Basic " + secret},
			wantStatus: http.StatusUnauthorized,
			wantCalled: false,
		},
		{
			name:       "empty Bearer token rejected",
			headers:    map[string]string{"Authorization": "Bearer "},
			wantStatus: http.StatusUnauthorized,
			wantCalled: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			r := gin.New()
			r.Use(APIKeyAuth(secret))
			r.POST("/api/links", func(c *gin.Context) {
				called = true
				c.Status(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodPost, "/api/links", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d; body = %s", w.Code, tc.wantStatus, w.Body.String())
			}
			if called != tc.wantCalled {
				t.Errorf("handler called = %v, want %v", called, tc.wantCalled)
			}
			if tc.wantStatus == http.StatusUnauthorized {
				if got := strings.TrimSpace(w.Body.String()); got != `{"error":"unauthorized"}` {
					t.Errorf("body = %s, want {\"error\":\"unauthorized\"}", got)
				}
			}
		})
	}
}

func captureSlogJSON(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func parseLogLine(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	raw := strings.TrimSpace(buf.String())
	if raw == "" {
		t.Fatal("expected a log entry, got empty output")
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(raw), &entry); err != nil {
		t.Fatalf("failed to parse JSON log %q: %v", raw, err)
	}
	return entry
}

func TestAccessLogger_SkipsFastRedirectAnd2xxProbes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	buf := captureSlogJSON(t)

	r := gin.New()
	r.Use(RequestID(), AccessLogger())
	r.GET("/:code", func(c *gin.Context) {
		c.Redirect(http.StatusFound, "https://example.com")
	})
	r.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/ready", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.GET("/metrics", func(c *gin.Context) { c.Status(http.StatusOK) })

	for _, path := range []string{"/abc123", "/health", "/ready", "/metrics"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	}

	if buf.Len() != 0 {
		t.Errorf("expected no logs for fast redirect and 2xx probes, got: %s", buf.String())
	}
}

func TestAccessLogger_LogsAPIAndErrorsAndSlowRedirect(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("201 POST /api/links logs Info", func(t *testing.T) {
		buf := captureSlogJSON(t)
		r := gin.New()
		r.Use(RequestID(), AccessLogger())
		r.POST("/api/links", func(c *gin.Context) {
			c.Status(http.StatusCreated)
		})

		req := httptest.NewRequest(http.MethodPost, "/api/links", nil)
		req.Header.Set(RequestIDHeader, "req-api-1")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		entry := parseLogLine(t, buf)
		if entry["level"] != "INFO" {
			t.Errorf("level = %v, want INFO", entry["level"])
		}
		if entry["request_id"] != "req-api-1" {
			t.Errorf("request_id = %v, want req-api-1", entry["request_id"])
		}
		if entry["method"] != http.MethodPost {
			t.Errorf("method = %v, want POST", entry["method"])
		}
		if entry["path"] != "/api/links" {
			t.Errorf("path = %v, want /api/links", entry["path"])
		}
		if entry["route"] != "/api/links" {
			t.Errorf("route = %v, want /api/links", entry["route"])
		}
		if entry["status"] != float64(http.StatusCreated) {
			t.Errorf("status = %v, want 201", entry["status"])
		}
		if _, ok := entry["latency_ms"]; !ok {
			t.Error("expected latency_ms field in log entry")
		}
		if _, ok := entry["client_ip"]; !ok {
			t.Error("expected client_ip field in log entry")
		}
	})

	t.Run("404 logs Warn", func(t *testing.T) {
		buf := captureSlogJSON(t)
		r := gin.New()
		r.Use(RequestID(), AccessLogger())
		r.GET("/:code", func(c *gin.Context) {
			c.Status(http.StatusNotFound)
		})

		req := httptest.NewRequest(http.MethodGet, "/missing", nil)
		req.Header.Set(RequestIDHeader, "req-404")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		entry := parseLogLine(t, buf)
		if entry["level"] != "WARN" {
			t.Errorf("level = %v, want WARN", entry["level"])
		}
		if entry["request_id"] != "req-404" {
			t.Errorf("request_id = %v, want req-404", entry["request_id"])
		}
		if entry["status"] != float64(http.StatusNotFound) {
			t.Errorf("status = %v, want 404", entry["status"])
		}
		if entry["method"] != http.MethodGet || entry["path"] != "/missing" {
			t.Errorf("method=%v path=%v, want GET /missing", entry["method"], entry["path"])
		}
	})

	t.Run("500 logs Error", func(t *testing.T) {
		buf := captureSlogJSON(t)
		r := gin.New()
		r.Use(RequestID(), AccessLogger())
		r.GET("/api/links/:code", func(c *gin.Context) {
			c.Status(http.StatusInternalServerError)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/links/boom", nil)
		req.Header.Set(RequestIDHeader, "req-500")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		entry := parseLogLine(t, buf)
		if entry["level"] != "ERROR" {
			t.Errorf("level = %v, want ERROR", entry["level"])
		}
		if entry["request_id"] != "req-500" {
			t.Errorf("request_id = %v, want req-500", entry["request_id"])
		}
		if entry["status"] != float64(http.StatusInternalServerError) {
			t.Errorf("status = %v, want 500", entry["status"])
		}
		if entry["method"] != http.MethodGet || entry["path"] != "/api/links/boom" {
			t.Errorf("method=%v path=%v, want GET /api/links/boom", entry["method"], entry["path"])
		}
	})

	t.Run("503 on /ready is logged as Error", func(t *testing.T) {
		buf := captureSlogJSON(t)
		r := gin.New()
		r.Use(RequestID(), AccessLogger())
		r.GET("/ready", func(c *gin.Context) {
			c.Status(http.StatusServiceUnavailable)
		})

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

		entry := parseLogLine(t, buf)
		if entry["level"] != "ERROR" {
			t.Errorf("level = %v, want ERROR", entry["level"])
		}
		if entry["status"] != float64(http.StatusServiceUnavailable) {
			t.Errorf("status = %v, want 503", entry["status"])
		}
	})

	t.Run("slow 302 redirect logs Warn", func(t *testing.T) {
		buf := captureSlogJSON(t)
		r := gin.New()
		r.Use(RequestID(), AccessLogger())
		r.GET("/:code", func(c *gin.Context) {
			time.Sleep(110 * time.Millisecond)
			c.Redirect(http.StatusFound, "https://example.com")
		})

		req := httptest.NewRequest(http.MethodGet, "/slow", nil)
		req.Header.Set(RequestIDHeader, "req-slow")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		entry := parseLogLine(t, buf)
		if entry["level"] != "WARN" {
			t.Errorf("level = %v, want WARN", entry["level"])
		}
		if entry["request_id"] != "req-slow" {
			t.Errorf("request_id = %v, want req-slow", entry["request_id"])
		}
		if entry["status"] != float64(http.StatusFound) {
			t.Errorf("status = %v, want 302", entry["status"])
		}
		if entry["path"] != "/slow" || entry["route"] != "/:code" {
			t.Errorf("path=%v route=%v, want /slow and /:code", entry["path"], entry["route"])
		}
	})
}
