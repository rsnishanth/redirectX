package ratelimit

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

const (
	numShards = 64

	// DefaultMaxClients is the default upper bound on tracked clients across all shards.
	DefaultMaxClients = 100000
)

var _ Store = (*Limiter)(nil)

type entry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type shard struct {
	mu      sync.Mutex
	clients map[string]*entry
}

// Limiter keeps one token bucket per client key, sharded across 64 buckets with
// a bounded client capacity. It lives in memory, so limits apply per process.
type Limiter struct {
	limit      rate.Limit
	burst      int
	now        func() time.Time
	maxClients atomic.Int64
	shards     [numShards]shard
}

// New returns a Limiter whose buckets hold burst tokens and refill at limit tokens per second.
func New(limit rate.Limit, burst int) *Limiter {
	l := &Limiter{
		limit: limit,
		burst: burst,
		now:   time.Now,
	}
	l.maxClients.Store(DefaultMaxClients)
	for i := range l.shards {
		l.shards[i].clients = make(map[string]*entry)
	}
	return l
}

// NewPerMinute returns a Limiter that allows n requests per minute, with a burst of n.
func NewPerMinute(n int) *Limiter {
	return New(rate.Limit(float64(n)/60), n)
}

// SetMaxClients configures the maximum number of tracked clients across all shards
// (minimum 1 per shard) and returns l for chaining.
func (l *Limiter) SetMaxClients(max int) *Limiter {
	if max < numShards {
		max = numShards
	}
	l.maxClients.Store(int64(max))
	return l
}

// shardIndex maps key to a shard in [0, numShards) using inline 64-bit FNV-1a with zero allocations.
func shardIndex(key string) int {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(key); i++ {
		h ^= uint64(key[i])
		h *= prime64
	}
	return int(h & (numShards - 1))
}

func (l *Limiter) shardCap(idx int) int {
	max := int(l.maxClients.Load())
	if max <= numShards {
		return 1
	}
	base := max / numShards
	if idx < max%numShards {
		return base + 1
	}
	return base
}

// Allow takes one token from key's bucket. When the bucket is empty it returns
// false and how long until a token is available.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	res := l.Check(context.Background(), key)
	return res.Allowed, res.RetryAfter
}

// Check evaluates a rate-limit request for key and returns detailed token-bucket state.
func (l *Limiter) Check(_ context.Context, key string) Result {
	now := l.now()
	idx := shardIndex(key)
	s := &l.shards[idx]

	// Keep the critical section to the shard map lookup; rate.Limiter is itself goroutine-safe.
	s.mu.Lock()
	e, found := s.clients[key]
	if !found {
		cap := l.shardCap(idx)
		if len(s.clients) >= cap {
			// First prune entries idle longer than maxIdle (10m).
			cutoff := now.Add(-maxIdle)
			for k, existing := range s.clients {
				if existing.lastSeen.Before(cutoff) {
					delete(s.clients, k)
				}
			}
			// If still at or above cap, evict oldest lastSeen entries until space is available.
			for len(s.clients) >= cap {
				var (
					oldestKey string
					oldest    time.Time
					first     = true
				)
				for k, existing := range s.clients {
					if first || existing.lastSeen.Before(oldest) {
						oldestKey = k
						oldest = existing.lastSeen
						first = false
					}
				}
				if first {
					break
				}
				delete(s.clients, oldestKey)
			}
		}
		e = &entry{limiter: rate.NewLimiter(l.limit, l.burst)}
		s.clients[key] = e
	}
	e.lastSeen = now
	lim := e.limiter
	s.mu.Unlock()

	r := lim.ReserveN(now, 1)
	if !r.OK() {
		return Result{
			Allowed:    false,
			Limit:      l.burst,
			Remaining:  0,
			ResetAt:    now.Add(time.Second),
			RetryAfter: time.Second,
		}
	}
	if delay := r.DelayFrom(now); delay > 0 {
		r.CancelAt(now) // denied: give the token back
		if delay == rate.InfDuration {
			delay = time.Second
		}
		return Result{
			Allowed:    false,
			Limit:      l.burst,
			Remaining:  clampTokens(lim.TokensAt(now), l.burst),
			ResetAt:    now.Add(delay),
			RetryAfter: delay,
		}
	}

	tokens := lim.TokensAt(now)
	remaining := clampTokens(tokens, l.burst)
	resetAt := now.Add(time.Second)
	if l.limit > 0 && l.limit != rate.Inf {
		missing := float64(l.burst) - tokens
		if missing > 0 {
			secs := missing / float64(l.limit)
			const maxSecs = float64(math.MaxInt64 / int64(time.Second))
			if secs > maxSecs {
				secs = maxSecs
			}
			if d := time.Duration(math.Ceil(secs * float64(time.Second))); d > 0 {
				resetAt = now.Add(d)
			}
		}
	}
	return Result{
		Allowed:    true,
		Limit:      l.burst,
		Remaining:  remaining,
		ResetAt:    resetAt,
		RetryAfter: 0,
	}
}

func clampTokens(tokens float64, burst int) int {
	if burst <= 0 || math.IsNaN(tokens) || tokens <= 0 {
		return 0
	}
	if tokens >= float64(burst) {
		return burst
	}
	return int(math.Floor(tokens))
}

// Cleanup removes clients idle for longer than maxIdle and returns how many were removed.
func (l *Limiter) Cleanup(maxIdle time.Duration) int {
	cutoff := l.now().Add(-maxIdle)
	removed := 0
	for i := range l.shards {
		s := &l.shards[i]
		s.mu.Lock()
		for k, e := range s.clients {
			if e.lastSeen.Before(cutoff) {
				delete(s.clients, k)
				removed++
			}
		}
		s.mu.Unlock()
	}
	return removed
}

// Len returns the number of tracked clients across all shards.
func (l *Limiter) Len() int {
	total := 0
	for i := range l.shards {
		s := &l.shards[i]
		s.mu.Lock()
		total += len(s.clients)
		s.mu.Unlock()
	}
	return total
}
