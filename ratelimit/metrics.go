package ratelimit

import "sync/atomic"

// Metrics tracks rate-limiting decisions and failover fallbacks.
// The zero value is ready to use.
type Metrics struct {
	allowed   atomic.Uint64
	denied    atomic.Uint64
	fallbacks atomic.Uint64
}

// IncAllowed increments the count of allowed requests.
func (m *Metrics) IncAllowed() {
	if m != nil {
		m.allowed.Add(1)
	}
}

// IncDenied increments the count of denied requests.
func (m *Metrics) IncDenied() {
	if m != nil {
		m.denied.Add(1)
	}
}

// IncFallback increments the count of primary-store failures that fell back to the local limiter.
func (m *Metrics) IncFallback() {
	if m != nil {
		m.fallbacks.Add(1)
	}
}

// Snapshot returns the current allowed, denied, and fallback counts.
func (m *Metrics) Snapshot() (allowed, denied, fallbacks uint64) {
	if m == nil {
		return 0, 0, 0
	}
	return m.allowed.Load(), m.denied.Load(), m.fallbacks.Load()
}
