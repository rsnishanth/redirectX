package handler

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	defaultDBPingTimeout    = 2 * time.Second
	defaultRedisPingTimeout = 500 * time.Millisecond
)

// Pinger checks connectivity to a backing dependency within the given context deadline.
type Pinger func(ctx context.Context) error

// Health is a standalone liveness check kept for backward compatibility.
func Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// HealthHandler serves liveness (/health) and readiness (/ready) probes.
type HealthHandler struct {
	dbPing       Pinger
	redisPing    Pinger
	draining     atomic.Bool
	dbTimeout    time.Duration
	redisTimeout time.Duration
}

// NewHealthHandler returns a HealthHandler with optional database and Redis pingers.
// A nil dbPing indicates in-memory storage; a nil redisPing indicates no Redis cache.
func NewHealthHandler(dbPing, redisPing Pinger) *HealthHandler {
	return &HealthHandler{
		dbPing:       dbPing,
		redisPing:    redisPing,
		dbTimeout:    defaultDBPingTimeout,
		redisTimeout: defaultRedisPingTimeout,
	}
}

// SetDraining marks the instance as draining (or resumes accepting traffic).
func (h *HealthHandler) SetDraining(v bool) {
	h.draining.Store(v)
}

// IsDraining reports whether the instance is currently draining traffic.
func (h *HealthHandler) IsDraining() bool {
	return h.draining.Load()
}

// Health is a liveness probe that always reports ok while the process is running.
func (h *HealthHandler) Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Ready is a readiness probe that verifies draining state and backing dependencies.
func (h *HealthHandler) Ready(c *gin.Context) {
	if h.IsDraining() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "draining"})
		return
	}

	checks := make(map[string]string)

	if h.dbPing != nil {
		timeout := h.dbTimeout
		if timeout <= 0 {
			timeout = defaultDBPingTimeout
		}
		dbCtx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		err := h.dbPing(dbCtx)
		cancel()
		if err != nil {
			checks["database"] = "down"
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"status": "unavailable",
				"checks": checks,
			})
			return
		}
		checks["database"] = "ok"
	}

	status := "ok"
	if h.redisPing != nil {
		timeout := h.redisTimeout
		if timeout <= 0 {
			timeout = defaultRedisPingTimeout
		}
		redisCtx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		err := h.redisPing(redisCtx)
		cancel()
		if err != nil {
			checks["redis"] = "degraded"
			status = "degraded"
		} else {
			checks["redis"] = "ok"
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"status": status,
		"checks": checks,
	})
}
