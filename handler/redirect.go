package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"redirectx/service"
	"redirectx/store"
)

// RedirectHandler serves short-link redirects.
type RedirectHandler struct {
	svc *service.LinkService
}

// NewRedirectHandler returns a RedirectHandler backed by svc.
func NewRedirectHandler(svc *service.LinkService) *RedirectHandler {
	return &RedirectHandler{svc: svc}
}

var (
	notFoundBody = []byte(`{"error":"not found"}`)
	errorBody    = []byte(`{"error":"internal server error"}`)
)

// Redirect handles GET /:code. It is the hot path: no JSON encoding or logging on success.
func (h *RedirectHandler) Redirect(c *gin.Context) {
	target, err := h.svc.Resolve(c.Request.Context(), c.Param("code"))
	if err == nil {
		c.Redirect(http.StatusFound, target)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		c.Data(http.StatusNotFound, gin.MIMEJSON, notFoundBody)
		return
	}
	slog.Error("resolve link failed", "error", err)
	c.Data(http.StatusInternalServerError, gin.MIMEJSON, errorBody)
}
