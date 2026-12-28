package ratelimit

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/time/rate"
)

func newTestRedisClient(t *testing.T) (*redis.Client, string) {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatalf("redis.ParseURL: %v", err)
	}
	client := redis.NewClient(opts)
	prefix := fmt.Sprintf("rltest:%s:%d", t.Name(), time.Now().UnixNano())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var cursor uint64
		for {
			keys, next, err := client.Scan(ctx, cursor, prefix+"*", 100).Result()
			if err != nil {
				break
			}
			if len(keys) > 0 {
				_ = client.Del(ctx, keys...).Err()
			}
			cursor = next
			if cursor == 0 {
				break
			}
		}
		_ = client.Close()
	})
	return client, prefix
}

func TestFailoverToLocalOnRedisError(t *testing.T) {
	// Closed client guarantees deterministic, immediate Redis error without relying on OS TCP timeouts.
	deadClient := redis.NewClient(&redis.Options{
		Addr:       "127.0.0.1:1",
		MaxRetries: 0,
	})
	_ = deadClient.Close()

	primary := NewRedis(deadClient, "rl:dead", 1, 2).SetTimeout(20 * time.Millisecond)
	fallback := New(0, 2)
	var metrics Metrics
	failover := NewFailover(primary, fallback, &metrics)

	ctx := context.Background()

	// First request fails over to local limiter and is allowed (remaining 1).
	res1 := failover.Check(ctx, "client-a")
	if !res1.Allowed {
		t.Fatalf("req 1: Allowed = false, want true via local fallback")
	}
	if res1.Limit != 2 || res1.Remaining != 1 {
		t.Errorf("req 1: Limit=%d Remaining=%d, want 2 and 1", res1.Limit, res1.Remaining)
	}
	_, _, fallbacks := metrics.Snapshot()
	if fallbacks != 1 {
		t.Fatalf("after 1st call: fallbacks = %d, want 1", fallbacks)
	}

	// Second request still allowed via local fallback; third request denied by local fallback.
	res2 := failover.Check(ctx, "client-a")
	if !res2.Allowed || res2.Remaining != 0 {
		t.Fatalf("req 2: got %+v, want Allowed=true Remaining=0", res2)
	}
	res3 := failover.Check(ctx, "client-a")
	if res3.Allowed || res3.RetryAfter <= 0 {
		t.Fatalf("req 3: got %+v, want denied with positive RetryAfter", res3)
	}

	_, _, fallbacks = metrics.Snapshot()
	if fallbacks != 3 {
		t.Errorf("after 3 calls: fallbacks = %d, want 3", fallbacks)
	}

	// Verify MiddlewareWithStore tracks allowed, denied, and fallbacks together.
	var mwMetrics Metrics
	mwFailover := NewFailover(primary, New(0, 1), &mwMetrics)
	router := newTestRouterWithStore(mwFailover, &mwMetrics)

	if w := do(router, "9.9.9.9:1234"); w.Code != http.StatusOK {
		t.Fatalf("mw req 1: code = %d, want 200", w.Code)
	}
	if w := do(router, "9.9.9.9:1234"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("mw req 2: code = %d, want 429", w.Code)
	}
	allowed, denied, fb := mwMetrics.Snapshot()
	if allowed != 1 || denied != 1 || fb != 2 {
		t.Errorf("mw metrics = (%d, %d, %d), want (1, 1, 2)", allowed, denied, fb)
	}
}

func TestFailoverLogThrottling(t *testing.T) {
	deadClient := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: 0})
	_ = deadClient.Close()

	primary := NewRedis(deadClient, "rl:throttle", 1, 5)
	fallback := New(1, 5)
	f := NewFailover(primary, fallback, nil)

	now := time.Unix(1_700_000_000, 0)
	f.now = func() time.Time { return now }

	f.Check(context.Background(), "k")
	firstLog := f.lastLogNs.Load()
	if firstLog != now.UnixNano() {
		t.Fatalf("firstLog = %d, want %d", firstLog, now.UnixNano())
	}

	// Within 10s window, lastLogNs must not advance.
	now = now.Add(5 * time.Second)
	f.Check(context.Background(), "k")
	if got := f.lastLogNs.Load(); got != firstLog {
		t.Fatalf("lastLogNs advanced early to %d, want %d", got, firstLog)
	}

	// At >= 10s, lastLogNs advances to new timestamp.
	now = now.Add(5 * time.Second)
	f.Check(context.Background(), "k")
	if got := f.lastLogNs.Load(); got != now.UnixNano() {
		t.Fatalf("lastLogNs = %d after 10s, want %d", got, now.UnixNano())
	}
}

func TestRedisBurstAndDenial(t *testing.T) {
	client, prefix := newTestRedisClient(t)
	l := NewRedis(client, prefix, rate.Limit(1), 3).SetTimeout(time.Second)
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		res, err := l.CheckWithErr(ctx, "user-a")
		if err != nil {
			t.Fatalf("req %d: CheckWithErr error: %v", i+1, err)
		}
		if !res.Allowed {
			t.Fatalf("req %d: Allowed = false, want true", i+1)
		}
		if res.Limit != 3 {
			t.Errorf("req %d: Limit = %d, want 3", i+1, res.Limit)
		}
		wantRem := 2 - i
		if res.Remaining != wantRem {
			t.Errorf("req %d: Remaining = %d, want %d", i+1, res.Remaining, wantRem)
		}
		if res.RetryAfter != 0 {
			t.Errorf("req %d: RetryAfter = %v, want 0", i+1, res.RetryAfter)
		}
		if res.ResetAt.IsZero() {
			t.Errorf("req %d: ResetAt is zero", i+1)
		}
	}

	denied, err := l.CheckWithErr(ctx, "user-a")
	if err != nil {
		t.Fatalf("4th req: CheckWithErr error: %v", err)
	}
	if denied.Allowed {
		t.Fatal("4th req: Allowed = true, want false")
	}
	if denied.Remaining != 0 {
		t.Errorf("4th req: Remaining = %d, want 0", denied.Remaining)
	}
	if denied.RetryAfter <= 0 || denied.RetryAfter > time.Second {
		t.Errorf("4th req: RetryAfter = %v, want in (0, 1s]", denied.RetryAfter)
	}
	if !denied.ResetAt.After(time.Now().Add(-time.Second)) {
		t.Errorf("4th req: ResetAt = %v looks stale", denied.ResetAt)
	}
}

func TestRedisRefillOverTime(t *testing.T) {
	client, prefix := newTestRedisClient(t)
	// 10 tokens/sec => 1 token every 100ms, burst 2.
	l := NewRedis(client, prefix, rate.Limit(10), 2).SetTimeout(time.Second)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		res, err := l.CheckWithErr(ctx, "refill-client")
		if err != nil || !res.Allowed {
			t.Fatalf("burst req %d: res=%+v err=%v", i+1, res, err)
		}
	}

	denied, err := l.CheckWithErr(ctx, "refill-client")
	if err != nil {
		t.Fatalf("denied req err: %v", err)
	}
	if denied.Allowed {
		t.Fatal("3rd req allowed, want denied")
	}
	if denied.RetryAfter <= 0 {
		t.Fatalf("denied RetryAfter = %v, want > 0", denied.RetryAfter)
	}

	time.Sleep(denied.RetryAfter + 50*time.Millisecond)

	allowed, err := l.CheckWithErr(ctx, "refill-client")
	if err != nil {
		t.Fatalf("after refill err: %v", err)
	}
	if !allowed.Allowed {
		t.Errorf("after refill: Allowed = false (RetryAfter=%v), want true", allowed.RetryAfter)
	}
}

func TestRedisIndependentClients(t *testing.T) {
	client, prefix := newTestRedisClient(t)
	l := NewRedis(client, prefix, rate.Limit(1), 1).SetTimeout(time.Second)
	ctx := context.Background()

	if res, err := l.CheckWithErr(ctx, "client-1"); err != nil || !res.Allowed {
		t.Fatalf("client-1 1st: res=%+v err=%v", res, err)
	}
	if res, err := l.CheckWithErr(ctx, "client-1"); err != nil || res.Allowed {
		t.Fatalf("client-1 2nd: res=%+v err=%v, want denied", res, err)
	}
	if res, err := l.CheckWithErr(ctx, "client-2"); err != nil || !res.Allowed {
		t.Fatalf("client-2 1st: res=%+v err=%v, want allowed", res, err)
	}
}

func TestRedisPrefixIsolation(t *testing.T) {
	client, prefix := newTestRedisClient(t)
	l1 := NewRedis(client, prefix+":svcA", rate.Limit(1), 1).SetTimeout(time.Second)
	l2 := NewRedis(client, prefix+":svcB", rate.Limit(1), 1).SetTimeout(time.Second)
	ctx := context.Background()

	if res, err := l1.CheckWithErr(ctx, "same-ip"); err != nil || !res.Allowed {
		t.Fatalf("l1 1st: res=%+v err=%v", res, err)
	}
	if res, err := l1.CheckWithErr(ctx, "same-ip"); err != nil || res.Allowed {
		t.Fatalf("l1 2nd: res=%+v err=%v, want denied", res, err)
	}
	if res, err := l2.CheckWithErr(ctx, "same-ip"); err != nil || !res.Allowed {
		t.Fatalf("l2 1st: res=%+v err=%v, want allowed due to prefix isolation", res, err)
	}
}

func TestRedisFailoverHealthyPrimary(t *testing.T) {
	client, prefix := newTestRedisClient(t)
	primary := NewRedisPerMinute(client, prefix, 2).SetTimeout(time.Second)
	fallback := NewPerMinute(2)
	var m Metrics
	f := NewFailover(primary, fallback, &m)

	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if res := f.Check(ctx, "healthy-ip"); !res.Allowed {
			t.Fatalf("req %d denied, want allowed", i+1)
		}
	}
	if res := f.Check(ctx, "healthy-ip"); res.Allowed {
		t.Fatal("req 3 allowed, want denied")
	}
	_, _, fallbacks := m.Snapshot()
	if fallbacks != 0 {
		t.Errorf("fallbacks = %d, want 0 when primary is healthy", fallbacks)
	}
	if fallback.Len() != 0 {
		t.Errorf("fallback.Len() = %d, want 0 when primary handles all checks", fallback.Len())
	}
}
