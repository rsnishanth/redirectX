package handler

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"redirectx/service"
	"redirectx/validation"
)

// LinkHandler serves link endpoints.
type LinkHandler struct {
	svc     *service.LinkService
	baseURL string
}

// NewLinkHandler returns a LinkHandler. baseURL is the public URL without a trailing slash.
func NewLinkHandler(svc *service.LinkService, baseURL string) *LinkHandler {
	return &LinkHandler{svc: svc, baseURL: baseURL}
}

type createRequest struct {
	URL string `json:"url"`
}

// Create handles POST /api/links.
func (h *LinkHandler) Create(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	if err := validation.ValidateURL(req.URL, h.baseURL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	code, err := h.svc.Create(c.Request.Context(), req.URL)
	if err != nil {
		slog.Error("create link failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"code": code, "short_url": h.baseURL + "/" + code})
}
