package ratelimit

import (
	"context"
	"time"
)

// Result describes the outcome of a single rate-limit check.
type Result struct {
	Allowed    bool
	Limit      int
	Remaining  int
	ResetAt    time.Time
	RetryAfter time.Duration
}

// Store evaluates rate-limit checks for client keys.
type Store interface {
	Check(ctx context.Context, key string) Result
}
