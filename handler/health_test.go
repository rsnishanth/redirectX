package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestHealth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r, NewLinkHandler(nil, ""), NewRedirectHandler(nil))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"status":"ok"}` {
		t.Errorf("body = %s, want {\"status\":\"ok\"}", got)
	}
}

type readyResponse struct {
	Status string            `json:"status"`
	Checks map[string]string `json:"checks"`
}

func decodeReadyResponse(t *testing.T, body []byte) readyResponse {
	t.Helper()
	var resp readyResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("failed to decode JSON %q: %v", string(body), err)
	}
	return resp
}

func TestHealthHandler_LivenessAlwaysOK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	failPing := func(context.Context) error { return errors.New("down") }
	hh := NewHealthHandler(failPing, failPing)
	hh.SetDraining(true)

	r := gin.New()
	r.GET("/health", hh.Health)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"status":"ok"}` {
		t.Errorf("body = %s, want {\"status\":\"ok\"}", got)
	}
}

func TestHealthHandler_ReadyAllHealthy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	okPing := func(context.Context) error { return nil }
	hh := NewHealthHandler(okPing, okPing)

	r := gin.New()
	r.GET("/ready", hh.Ready)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusOK, w.Body.String())
	}
	resp := decodeReadyResponse(t, w.Body.Bytes())
	if resp.Status != "ok" {
		t.Errorf("status = %q, want ok", resp.Status)
	}
	if resp.Checks["database"] != "ok" || resp.Checks["redis"] != "ok" {
		t.Errorf("checks = %v, want database=ok and redis=ok", resp.Checks)
	}
}

func TestHealthHandler_ReadyMemoryMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hh := NewHealthHandler(nil, nil)

	r := gin.New()
	r.GET("/ready", hh.Ready)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusOK, w.Body.String())
	}
	resp := decodeReadyResponse(t, w.Body.Bytes())
	if resp.Status != "ok" {
		t.Errorf("status = %q, want ok", resp.Status)
	}
	if resp.Checks == nil || len(resp.Checks) != 0 {
		t.Errorf("checks = %#v, want empty non-nil map", resp.Checks)
	}
}

func TestHealthHandler_ReadyDraining(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var pingCalled atomic.Bool
	ping := func(context.Context) error {
		pingCalled.Store(true)
		return nil
	}
	hh := NewHealthHandler(ping, ping)
	if hh.IsDraining() {
		t.Fatal("IsDraining() = true initially, want false")
	}
	hh.SetDraining(true)
	if !hh.IsDraining() {
		t.Fatal("IsDraining() = false after SetDraining(true), want true")
	}

	r := gin.New()
	r.GET("/ready", hh.Ready)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusServiceUnavailable, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"status":"draining"}` {
		t.Errorf("body = %s, want {\"status\":\"draining\"}", got)
	}
	if pingCalled.Load() {
		t.Error("expected pingers not to be called while draining")
	}

	// Clearing draining restores readiness.
	hh.SetDraining(false)
	if hh.IsDraining() {
		t.Fatal("IsDraining() = true after SetDraining(false), want false")
	}
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/ready", nil))
	if w2.Code != http.StatusOK {
		t.Errorf("status after un-draining = %d, want %d", w2.Code, http.StatusOK)
	}
}

func TestHealthHandler_ReadyDBDown(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var redisCalled atomic.Bool
	dbPing := func(context.Context) error { return errors.New("connection refused") }
	redisPing := func(context.Context) error {
		redisCalled.Store(true)
		return nil
	}
	hh := NewHealthHandler(dbPing, redisPing)

	r := gin.New()
	r.GET("/ready", hh.Ready)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusServiceUnavailable, w.Body.String())
	}
	resp := decodeReadyResponse(t, w.Body.Bytes())
	if resp.Status != "unavailable" {
		t.Errorf("status = %q, want unavailable", resp.Status)
	}
	if resp.Checks["database"] != "down" {
		t.Errorf("checks[database] = %q, want down", resp.Checks["database"])
	}
	if redisCalled.Load() {
		t.Error("expected redis pinger not to be called when DB is already down")
	}
}

func TestHealthHandler_ReadyRedisDownDegraded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dbPing := func(context.Context) error { return nil }
	redisPing := func(context.Context) error { return errors.New("redis timeout") }
	hh := NewHealthHandler(dbPing, redisPing)

	r := gin.New()
	r.GET("/ready", hh.Ready)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (degraded should not return 503); body = %s", w.Code, http.StatusOK, w.Body.String())
	}
	resp := decodeReadyResponse(t, w.Body.Bytes())
	if resp.Status != "degraded" {
		t.Errorf("status = %q, want degraded", resp.Status)
	}
	if resp.Checks["database"] != "ok" {
		t.Errorf("checks[database] = %q, want ok", resp.Checks["database"])
	}
	if resp.Checks["redis"] != "degraded" {
		t.Errorf("checks[redis] = %q, want degraded", resp.Checks["redis"])
	}
}

func TestHealthHandler_ReadyTimeoutsEnforced(t *testing.T) {
	gin.SetMode(gin.TestMode)
	blockingPing := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}

	t.Run("db timeout returns 503", func(t *testing.T) {
		hh := NewHealthHandler(blockingPing, nil)
		hh.dbTimeout = 20 * time.Millisecond

		r := gin.New()
		r.GET("/ready", hh.Ready)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
		}
		resp := decodeReadyResponse(t, w.Body.Bytes())
		if resp.Checks["database"] != "down" {
			t.Errorf("checks[database] = %q, want down", resp.Checks["database"])
		}
	})

	t.Run("redis timeout returns 200 degraded", func(t *testing.T) {
		hh := NewHealthHandler(nil, blockingPing)
		hh.redisTimeout = 20 * time.Millisecond

		r := gin.New()
		r.GET("/ready", hh.Ready)

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
		resp := decodeReadyResponse(t, w.Body.Bytes())
		if resp.Status != "degraded" || resp.Checks["redis"] != "degraded" {
			t.Errorf("resp = %+v, want degraded", resp)
		}
	})
}

func TestHealthHandler_ConcurrentDraining(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hh := NewHealthHandler(func(context.Context) error { return nil }, nil)
	r := gin.New()
	r.GET("/ready", hh.Ready)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func(v bool) {
			defer wg.Done()
			hh.SetDraining(v)
			_ = hh.IsDraining()
		}(i%2 == 0)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ready", nil))
			if w.Code != http.StatusOK && w.Code != http.StatusServiceUnavailable {
				t.Errorf("unexpected status = %d", w.Code)
			}
		}()
	}
	wg.Wait()
}
