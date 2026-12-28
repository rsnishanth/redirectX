package ratelimit

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

const fallbackLogInterval = 10 * time.Second

var _ Store = (*FailoverLimiter)(nil)

// FailoverLimiter checks a primary RedisLimiter and transparently falls back
// to an in-memory Limiter when Redis is unavailable or times out.
type FailoverLimiter struct {
	primary   *RedisLimiter
	fallback  *Limiter
	metrics   *Metrics
	lastLogNs atomic.Int64
	now       func() time.Time
}

// NewFailover returns a FailoverLimiter backed by primary with fallback on error.
// Metrics m may be nil.
func NewFailover(primary *RedisLimiter, fallback *Limiter, m *Metrics) *FailoverLimiter {
	return &FailoverLimiter{
		primary:  primary,
		fallback: fallback,
		metrics:  m,
		now:      time.Now,
	}
}

// Check evaluates the rate limit via the primary Redis limiter, falling back to
// the local in-memory limiter if Redis returns an error.
func (f *FailoverLimiter) Check(ctx context.Context, key string) Result {
	if f.primary != nil {
		res, err := f.primary.CheckWithErr(ctx, key)
		if err == nil {
			return res
		}
		if f.metrics != nil {
			f.metrics.IncFallback()
		}
		f.logFallback(err)
	}
	return f.fallback.Check(ctx, key)
}

func (f *FailoverLimiter) logFallback(err error) {
	nowNs := f.now().UnixNano()
	last := f.lastLogNs.Load()
	if last != 0 && nowNs-last < int64(fallbackLogInterval) {
		return
	}
	if f.lastLogNs.CompareAndSwap(last, nowNs) {
		slog.Warn("redis rate limiter failed; falling back to in-memory limiter", "error", err)
	}
}
