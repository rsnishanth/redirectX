// Package ratelimit provides an in-memory, per-client token-bucket rate limiter.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type entry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Limiter keeps one token bucket per client key. It lives in memory, so
// limits apply per process, not across instances.
type Limiter struct {
	limit rate.Limit
	burst int
	now   func() time.Time

	mu      sync.Mutex
	clients map[string]*entry
}

// New returns a Limiter whose buckets hold burst tokens and refill at limit tokens per second.
func New(limit rate.Limit, burst int) *Limiter {
	return &Limiter{limit: limit, burst: burst, now: time.Now, clients: make(map[string]*entry)}
}

// NewPerMinute returns a Limiter that allows n requests per minute, with a burst of n.
func NewPerMinute(n int) *Limiter {
	return New(rate.Limit(float64(n)/60), n)
}

// Allow takes one token from key's bucket. When the bucket is empty it returns
// false and how long until a token is available.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	now := l.now()

	// Keep the critical section to the map lookup; rate.Limiter is itself goroutine-safe.
	l.mu.Lock()
	e, found := l.clients[key]
	if !found {
		e = &entry{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.clients[key] = e
	}
	e.lastSeen = now
	lim := e.limiter
	l.mu.Unlock()

	r := lim.ReserveN(now, 1)
	if !r.OK() {
		return false, time.Second
	}
	if delay := r.DelayFrom(now); delay > 0 {
		r.CancelAt(now) // denied: give the token back
		return false, delay
	}
	return true, 0
}

// Cleanup removes clients idle for longer than maxIdle and returns how many were removed.
func (l *Limiter) Cleanup(maxIdle time.Duration) int {
	cutoff := l.now().Add(-maxIdle)
	l.mu.Lock()
	defer l.mu.Unlock()
	removed := 0
	for k, e := range l.clients {
		if e.lastSeen.Before(cutoff) {
			delete(l.clients, k)
			removed++
		}
	}
	return removed
}

// Len returns the number of tracked clients.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.clients)
}
