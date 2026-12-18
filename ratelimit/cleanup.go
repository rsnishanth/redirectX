package ratelimit

import (
	"context"
	"time"
)

const (
	cleanupInterval = time.Minute
	maxIdle         = 10 * time.Minute
)

// RunCleanup removes idle clients every minute until ctx is cancelled.
func RunCleanup(ctx context.Context, l *Limiter) {
	t := time.NewTicker(cleanupInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			l.Cleanup(maxIdle)
		case <-ctx.Done():
			return
		}
	}
}
