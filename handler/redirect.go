package handler

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"redirectx/analytics"
	"redirectx/service"
	"redirectx/store"
)

// RedirectHandler serves short-link redirects.
type RedirectHandler struct {
	svc  *service.LinkService
	rec  ClickRecorder
	salt string
}

// ClickRecorder receives click events. Record must not block.
type ClickRecorder interface {
	Record(analytics.Click)
}

// WithAnalytics enables click recording, hashing client IPs with salt.
// Call it before serving requests. A nil rec leaves analytics off.
func (h *RedirectHandler) WithAnalytics(rec ClickRecorder, salt string) *RedirectHandler {
	h.rec = rec
	h.salt = salt
	return h
}

// NewRedirectHandler returns a RedirectHandler backed by svc.
func NewRedirectHandler(svc *service.LinkService) *RedirectHandler {
	return &RedirectHandler{svc: svc}
}

var (
	notFoundBody = []byte(`{"error":"not found"}`)
	expiredBody  = []byte(`{"error":"link expired"}`)
	errorBody    = []byte(`{"error":"internal server error"}`)
)

// Redirect handles GET /:code. It is the hot path: no JSON encoding or logging on success.
func (h *RedirectHandler) Redirect(c *gin.Context) {
	code := c.Param("code")
	target, err := h.svc.Resolve(c.Request.Context(), code)
	if err == nil {
		if h.rec != nil {
			h.rec.Record(analytics.NewClick(code, c.Request.UserAgent(), analytics.HashIP(c.ClientIP(), h.salt), time.Now()))
		}
		c.Redirect(http.StatusFound, target)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		c.Data(http.StatusNotFound, gin.MIMEJSON, notFoundBody)
		return
	}
	if errors.Is(err, store.ErrExpired) {
		c.Data(http.StatusGone, gin.MIMEJSON, expiredBody)
		return
	}
	slog.Error("resolve link failed", "error", err)
	c.Data(http.StatusInternalServerError, gin.MIMEJSON, errorBody)
}
