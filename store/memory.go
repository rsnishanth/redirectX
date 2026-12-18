package store

import (
	"context"
	"sync"
)

// Memory is an in-memory LinkStore.
type Memory struct {
	mu    sync.RWMutex
	links map[string]string
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{links: make(map[string]string)}
}

// Create stores a link, or returns ErrCodeExists if the code is taken.
func (m *Memory) Create(_ context.Context, code, targetURL string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.links[code]; ok {
		return ErrCodeExists
	}
	m.links[code] = targetURL
	return nil
}

// Get returns the target URL for code, or ErrNotFound.
func (m *Memory) Get(_ context.Context, code string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.links[code]
	if !ok {
		return "", ErrNotFound
	}
	return u, nil
}
