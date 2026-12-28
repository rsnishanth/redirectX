package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"redirectx/service"
	"redirectx/store"
	"redirectx/validation"
)

const (
	maxCreateBodyBytes = 16 << 10 // 16 KiB
	maxTTLSeconds      = 10 * 365 * 24 * 60 * 60
)

// LinkHandler serves link lifecycle and click analytics endpoints.
type LinkHandler struct {
	svc     *service.LinkService
	baseURL string
}

// NewLinkHandler returns a LinkHandler. baseURL is the public URL without a trailing slash.
func NewLinkHandler(svc *service.LinkService, baseURL string) *LinkHandler {
	return &LinkHandler{svc: svc, baseURL: baseURL}
}

type createRequest struct {
	URL        string `json:"url"`
	CustomCode string `json:"custom_code,omitempty"`
	TTLSeconds int64  `json:"ttl_seconds,omitempty"`
}

type linkResponse struct {
	Code      string     `json:"code"`
	ShortURL  string     `json:"short_url"`
	TargetURL string     `json:"target_url"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Expired   *bool      `json:"expired,omitempty"`
}

type statsResponse struct {
	Code           string                `json:"code"`
	ShortURL       string                `json:"short_url"`
	TargetURL      string                `json:"target_url"`
	CreatedAt      time.Time             `json:"created_at"`
	ExpiresAt      *time.Time            `json:"expires_at,omitempty"`
	Window         string                `json:"window"`
	TotalClicks    int64                 `json:"total_clicks"`
	UniqueVisitors int64                 `json:"unique_visitors"`
	DailyClicks    []store.DailyClick    `json:"daily_clicks"`
	TopUserAgents  []store.UserAgentStat `json:"top_user_agents"`
}

func (h *LinkHandler) toLinkResponse(l store.Link, includeExpired bool) linkResponse {
	resp := linkResponse{
		Code:      l.Code,
		ShortURL:  h.baseURL + "/" + l.Code,
		TargetURL: l.TargetURL,
		CreatedAt: l.CreatedAt.UTC(),
	}
	if !l.ExpiresAt.IsZero() {
		exp := l.ExpiresAt.UTC()
		resp.ExpiresAt = &exp
	}
	if includeExpired {
		expired := l.IsExpired(time.Now().UTC())
		resp.Expired = &expired
	}
	return resp
}

// Create handles POST /api/links.
func (h *LinkHandler) Create(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxCreateBodyBytes)

	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()

	var req createRequest
	if err := dec.Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	// Reject trailing JSON tokens after the first object.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	if err := validation.ValidateURL(req.URL, h.baseURL); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.CustomCode != "" {
		if err := validation.ValidateCustomCode(req.CustomCode); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if req.TTLSeconds < 0 || req.TTLSeconds > maxTTLSeconds {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ttl_seconds must be between 0 and 315360000"})
		return
	}

	link, err := h.svc.CreateLink(c.Request.Context(), service.CreateInput{
		URL:        req.URL,
		CustomCode: req.CustomCode,
		TTL:        time.Duration(req.TTLSeconds) * time.Second,
	})
	if err != nil {
		if req.CustomCode != "" && errors.Is(err, store.ErrCodeExists) {
			c.JSON(http.StatusConflict, gin.H{"error": "custom code already exists"})
			return
		}
		slog.Error("create link failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	c.JSON(http.StatusCreated, h.toLinkResponse(link, false))
}

// Get handles GET /api/links/:code.
func (h *LinkHandler) Get(c *gin.Context) {
	link, err := h.svc.Get(c.Request.Context(), c.Param("code"))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		slog.Error("get link failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	c.JSON(http.StatusOK, h.toLinkResponse(link, true))
}

// Delete handles DELETE /api/links/:code.
func (h *LinkHandler) Delete(c *gin.Context) {
	if err := h.svc.Delete(c.Request.Context(), c.Param("code")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		slog.Error("delete link failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		return
	}
	c.Status(http.StatusNoContent)
}

// Stats handles GET /api/links/:code/stats.
func (h *LinkHandler) Stats(c *gin.Context) {
	windowParam := c.DefaultQuery("window", "7d")
	window, ok := parseStatsWindow(windowParam)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "window must be one of 24h, 7d, 30d, all"})
		return
	}

	res, err := h.svc.Stats(c.Request.Context(), c.Param("code"), window)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		case errors.Is(err, service.ErrAnalyticsUnavailable):
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "click analytics not enabled"})
		default:
			slog.Error("get link stats failed", "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "internal server error"})
		}
		return
	}

	resp := statsResponse{
		Code:           res.Link.Code,
		ShortURL:       h.baseURL + "/" + res.Link.Code,
		TargetURL:      res.Link.TargetURL,
		CreatedAt:      res.Link.CreatedAt.UTC(),
		Window:         windowParam,
		TotalClicks:    res.Stats.TotalClicks,
		UniqueVisitors: res.Stats.UniqueVisitors,
		DailyClicks:    res.Stats.DailyClicks,
		TopUserAgents:  res.Stats.TopUserAgents,
	}
	if !res.Link.ExpiresAt.IsZero() {
		exp := res.Link.ExpiresAt.UTC()
		resp.ExpiresAt = &exp
	}
	c.JSON(http.StatusOK, resp)
}

func parseStatsWindow(raw string) (time.Duration, bool) {
	switch raw {
	case "24h":
		return 24 * time.Hour, true
	case "7d":
		return 7 * 24 * time.Hour, true
	case "30d":
		return 30 * 24 * time.Hour, true
	case "all":
		return 0, true
	default:
		return 0, false
	}
}
