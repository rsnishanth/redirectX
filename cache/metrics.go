package cache

import "sync/atomic"

// Metrics counts cache operations. The zero value is ready to use.
type Metrics struct {
	hits         atomic.Uint64
	misses       atomic.Uint64
	negativeHits atomic.Uint64
	errors       atomic.Uint64
	coalesced    atomic.Uint64
}

// MetricsSnapshot is a point-in-time snapshot of cache counters and hit rate.
type MetricsSnapshot struct {
	Hits         uint64  `json:"hits"`
	Misses       uint64  `json:"misses"`
	NegativeHits uint64  `json:"negative_hits"`
	Errors       uint64  `json:"errors"`
	Coalesced    uint64  `json:"coalesced"`
	HitRate      float64 `json:"hit_rate"`
}

// Stats returns the positive hit and miss counts and the hit rate in [0, 1].
// The hit rate is 0 when there have been no requests.
func (m *Metrics) Stats() (hits, misses uint64, hitRate float64) {
	if m == nil {
		return 0, 0, 0
	}
	hits, misses = m.hits.Load(), m.misses.Load()
	if total := hits + misses; total > 0 {
		hitRate = float64(hits) / float64(total)
	}
	return hits, misses, hitRate
}

// Snapshot returns all cache counters and the overall hit rate in [0, 1],
// counting both positive and negative cache hits.
func (m *Metrics) Snapshot() MetricsSnapshot {
	if m == nil {
		return MetricsSnapshot{}
	}
	snap := MetricsSnapshot{
		Hits:         m.hits.Load(),
		Misses:       m.misses.Load(),
		NegativeHits: m.negativeHits.Load(),
		Errors:       m.errors.Load(),
		Coalesced:    m.coalesced.Load(),
	}
	totalHits := snap.Hits + snap.NegativeHits
	if total := totalHits + snap.Misses; total > 0 {
		snap.HitRate = float64(totalHits) / float64(total)
	}
	return snap
}

func (m *Metrics) addHit() {
	if m != nil {
		m.hits.Add(1)
	}
}

func (m *Metrics) addMiss() {
	if m != nil {
		m.misses.Add(1)
	}
}

func (m *Metrics) addNegativeHit() {
	if m != nil {
		m.negativeHits.Add(1)
	}
}

func (m *Metrics) addError() {
	if m != nil {
		m.errors.Add(1)
	}
}

func (m *Metrics) addCoalesced() {
	if m != nil {
		m.coalesced.Add(1)
	}
}
