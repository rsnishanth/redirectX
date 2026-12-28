package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"redirectx/analytics"
)

// Memory is an in-memory LinkStore.
type Memory struct {
	mu    sync.RWMutex
	links map[string]Link
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{links: make(map[string]Link)}
}

// Create stores a link, or returns ErrCodeExists if the code is taken.
func (m *Memory) Create(_ context.Context, link Link) error {
	if link.CreatedAt.IsZero() {
		link.CreatedAt = time.Now().UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.links[link.Code]; ok {
		return ErrCodeExists
	}
	m.links[link.Code] = link
	return nil
}

// Get returns the link for code, or ErrNotFound.
func (m *Memory) Get(_ context.Context, code string) (Link, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	l, ok := m.links[code]
	if !ok {
		return Link{}, ErrNotFound
	}
	return l, nil
}

// Delete removes the link for code, or returns ErrNotFound.
func (m *Memory) Delete(_ context.Context, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.links[code]; !ok {
		return ErrNotFound
	}
	delete(m.links, code)
	return nil
}

// MemoryClickStore is an in-memory ClickWriter and ClickReader for tests and local runs.
type MemoryClickStore struct {
	mu     sync.RWMutex
	clicks []analytics.Click
}

// NewMemoryClickStore returns an empty in-memory click store.
func NewMemoryClickStore() *MemoryClickStore {
	return &MemoryClickStore{}
}

// WriteBatch appends clicks in memory.
func (s *MemoryClickStore) WriteBatch(_ context.Context, clicks []analytics.Click) error {
	if len(clicks) == 0 {
		return nil
	}
	s.mu.Lock()
	s.clicks = append(s.clicks, clicks...)
	s.mu.Unlock()
	return nil
}

// GetStats computes aggregated click stats for code in [from, to].
// A zero from/to leaves that bound open.
func (s *MemoryClickStore) GetStats(_ context.Context, code string, from, to time.Time) (ClickStats, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := ClickStats{
		DailyClicks:   []DailyClick{},
		TopUserAgents: []UserAgentStat{},
	}
	uniqueIPs := make(map[string]struct{})
	byDay := make(map[string]int64)
	byUA := make(map[string]int64)

	for _, c := range s.clicks {
		if c.Code != code {
			continue
		}
		if !from.IsZero() && c.ClickedAt.Before(from) {
			continue
		}
		if !to.IsZero() && c.ClickedAt.After(to) {
			continue
		}
		stats.TotalClicks++
		if c.IPHash != "" {
			uniqueIPs[c.IPHash] = struct{}{}
		}
		day := c.ClickedAt.UTC().Format("2006-01-02")
		byDay[day]++
		ua := c.UserAgent
		if ua == "" {
			ua = "unknown"
		}
		byUA[ua]++
	}

	stats.UniqueVisitors = int64(len(uniqueIPs))

	for day, count := range byDay {
		stats.DailyClicks = append(stats.DailyClicks, DailyClick{Date: day, Clicks: count})
	}
	sort.Slice(stats.DailyClicks, func(i, j int) bool {
		return stats.DailyClicks[i].Date < stats.DailyClicks[j].Date
	})

	for ua, count := range byUA {
		stats.TopUserAgents = append(stats.TopUserAgents, UserAgentStat{UserAgent: ua, Clicks: count})
	}
	sort.Slice(stats.TopUserAgents, func(i, j int) bool {
		if stats.TopUserAgents[i].Clicks != stats.TopUserAgents[j].Clicks {
			return stats.TopUserAgents[i].Clicks > stats.TopUserAgents[j].Clicks
		}
		return stats.TopUserAgents[i].UserAgent < stats.TopUserAgents[j].UserAgent
	})
	if len(stats.TopUserAgents) > 5 {
		stats.TopUserAgents = stats.TopUserAgents[:5]
	}

	return stats, nil
}
