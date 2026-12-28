package store

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrNotFound is returned when a code has no link.
	ErrNotFound = errors.New("store: link not found")
	// ErrCodeExists is returned when creating a code that is already taken.
	ErrCodeExists = errors.New("store: code already exists")
	// ErrExpired is returned when a link has passed its expiration time.
	ErrExpired = errors.New("store: link expired")
)

// Link represents a shortened URL record.
type Link struct {
	Code      string
	TargetURL string
	CreatedAt time.Time
	ExpiresAt time.Time // zero value means no expiration
}

// IsExpired reports whether l has an expiration time reached at or before now.
func (l Link) IsExpired(now time.Time) bool {
	return !l.ExpiresAt.IsZero() && !now.Before(l.ExpiresAt)
}

// LinkStore persists short links.
type LinkStore interface {
	Create(ctx context.Context, link Link) error
	Get(ctx context.Context, code string) (Link, error)
	Delete(ctx context.Context, code string) error
}

// DailyClick holds the total click count for a single UTC calendar day.
type DailyClick struct {
	Date   string `json:"date"`
	Clicks int64  `json:"clicks"`
}

// UserAgentStat holds the click count for a single user agent.
type UserAgentStat struct {
	UserAgent string `json:"user_agent"`
	Clicks    int64  `json:"clicks"`
}

// ClickStats holds aggregated click analytics for a short link.
type ClickStats struct {
	TotalClicks    int64           `json:"total_clicks"`
	UniqueVisitors int64           `json:"unique_visitors"`
	DailyClicks    []DailyClick    `json:"daily_clicks"`
	TopUserAgents  []UserAgentStat `json:"top_user_agents"`
}

// ClickReader queries aggregated click analytics for a link.
type ClickReader interface {
	GetStats(ctx context.Context, code string, from, to time.Time) (ClickStats, error)
}
