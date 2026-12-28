package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"
)

// DefaultRedisTimeout is the default per-operation timeout for Redis rate-limit checks.
const DefaultRedisTimeout = 50 * time.Millisecond

// tokenBucketScript atomically evaluates and updates a token bucket using Redis server TIME.
// KEYS[1]: bucket key
// ARGV[1]: refill rate (tokens per second)
// ARGV[2]: bucket burst capacity
// Returns: {allowed (0|1), remaining (int), reset_ms (unix ms), retry_ms (ms)}
var tokenBucketScript = redis.NewScript(`
if redis.replicate_commands then
	redis.replicate_commands()
end

local key = KEYS[1]
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])

local t = redis.call('TIME')
local now_us = tonumber(t[1]) * 1000000 + tonumber(t[2])

local data = redis.call('HMGET', key, 'tokens', 'ts')
local tokens = tonumber(data[1])
local ts = tonumber(data[2])
if not tokens or not ts then
	tokens = burst
	ts = now_us
end

local elapsed_sec = math.max(0, (now_us - ts) / 1000000.0)
if rate > 0 then
	tokens = math.min(burst, tokens + elapsed_sec * rate)
end

local allowed = 0
local retry_ms = 0
if tokens >= 1.0 then
	tokens = tokens - 1.0
	allowed = 1
else
	allowed = 0
	if rate > 0 then
		retry_ms = math.ceil((1.0 - tokens) / rate * 1000.0)
		if retry_ms < 1 then
			retry_ms = 1
		end
	else
		retry_ms = 1000
	end
end

local wait_ms = 0
if allowed == 0 then
	wait_ms = retry_ms
else
	if rate > 0 then
		local missing = burst - tokens
		if missing > 0 then
			wait_ms = math.ceil(missing / rate * 1000.0)
		end
	else
		wait_ms = 1000
	end
end

local reset_ms = math.floor(now_us / 1000) + wait_ms

local ttl_ms = 60000
if rate > 0 then
	ttl_ms = math.max(60000, math.ceil(burst / rate * 1000.0 * 2.0))
end

redis.call('HSET', key, 'tokens', string.format('%.17g', tokens), 'ts', string.format('%.0f', now_us))
redis.call('PEXPIRE', key, ttl_ms)

return {allowed, math.floor(tokens), reset_ms, retry_ms}
`)

// RedisLimiter is a distributed token-bucket rate limiter backed by Redis.
type RedisLimiter struct {
	client  *redis.Client
	prefix  string
	limit   rate.Limit
	burst   int
	timeout atomic.Int64
}

// NewRedis returns a RedisLimiter whose buckets hold burst tokens and refill at
// limit tokens per second under keys prefixed by prefix.
func NewRedis(client *redis.Client, prefix string, limit rate.Limit, burst int) *RedisLimiter {
	l := &RedisLimiter{
		client: client,
		prefix: prefix,
		limit:  limit,
		burst:  burst,
	}
	l.timeout.Store(int64(DefaultRedisTimeout))
	return l
}

// NewRedisPerMinute returns a RedisLimiter allowing perMin requests per minute with a burst of perMin.
func NewRedisPerMinute(client *redis.Client, prefix string, perMin int) *RedisLimiter {
	return NewRedis(client, prefix, rate.Limit(float64(perMin)/60), perMin)
}

// SetTimeout configures the per-check Redis operation timeout and returns l for chaining.
func (l *RedisLimiter) SetTimeout(d time.Duration) *RedisLimiter {
	if d > 0 {
		l.timeout.Store(int64(d))
	}
	return l
}

func (l *RedisLimiter) redisKey(key string) string {
	if l.prefix == "" {
		return key
	}
	if strings.HasSuffix(l.prefix, ":") {
		return l.prefix + key
	}
	return l.prefix + ":" + key
}

// CheckWithErr executes the atomic Redis token-bucket check for key.
func (l *RedisLimiter) CheckWithErr(ctx context.Context, key string) (Result, error) {
	if l.client == nil {
		return Result{}, errors.New("ratelimit: nil redis client")
	}
	if l.limit == rate.Inf {
		rem := l.burst
		if rem < 0 {
			rem = 0
		}
		return Result{
			Allowed:   true,
			Limit:     l.burst,
			Remaining: rem,
			ResetAt:   time.Now().Add(time.Second),
		}, nil
	}

	timeout := time.Duration(l.timeout.Load())
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	vals, err := tokenBucketScript.Run(ctx, l.client, []string{l.redisKey(key)}, float64(l.limit), l.burst).Int64Slice()
	if err != nil {
		return Result{}, err
	}
	if len(vals) != 4 {
		return Result{}, fmt.Errorf("ratelimit: unexpected redis script result length %d", len(vals))
	}

	remaining := int(vals[1])
	if remaining < 0 {
		remaining = 0
	} else if l.burst >= 0 && remaining > l.burst {
		remaining = l.burst
	}

	return Result{
		Allowed:    vals[0] == 1,
		Limit:      l.burst,
		Remaining:  remaining,
		ResetAt:    time.UnixMilli(vals[2]),
		RetryAfter: time.Duration(vals[3]) * time.Millisecond,
	}, nil
}
