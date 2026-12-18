package cache

import "sync/atomic"

// Metrics counts cache hits and misses. The zero value is ready to use.
type Metrics struct {
	hits   atomic.Uint64
	misses atomic.Uint64
}

// Stats returns the hit and miss counts and the hit rate in [0, 1].
// The hit rate is 0 when there have been no requests.
func (m *Metrics) Stats() (hits, misses uint64, hitRate float64) {
	hits, misses = m.hits.Load(), m.misses.Load()
	if total := hits + misses; total > 0 {
		hitRate = float64(hits) / float64(total)
	}
	return hits, misses, hitRate
}
