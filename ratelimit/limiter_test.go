package ratelimit

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// newTestLimiter allows a burst of 3 and refills 1 token per second on a fake clock.
func newTestLimiter() (*Limiter, *time.Time) {
	l := New(1, 3)
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }
	return l, &now
}

func TestAllowUpToBurst(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d denied, want allowed", i+1)
		}
	}
}

func TestDeniedAfterBurst(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 3; i++ {
		l.Allow("a")
	}
	ok, retry := l.Allow("a")
	if ok {
		t.Fatal("4th request allowed, want denied")
	}
	if retry <= 0 || retry > time.Second {
		t.Errorf("retryAfter = %v, want in (0, 1s]", retry)
	}
}

func TestRefill(t *testing.T) {
	l, now := newTestLimiter()
	for i := 0; i < 4; i++ {
		l.Allow("a")
	}
	*now = now.Add(time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Error("request after refill denied")
	}
}

func TestClientsIndependent(t *testing.T) {
	l, _ := newTestLimiter()
	for i := 0; i < 4; i++ {
		l.Allow("a")
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Error("client b denied because of client a")
	}
}

func TestCleanupRemovesIdle(t *testing.T) {
	l, now := newTestLimiter()
	l.Allow("old")
	*now = now.Add(11 * time.Minute)
	l.Allow("fresh")

	if removed := l.Cleanup(10 * time.Minute); removed != 1 {
		t.Errorf("removed = %d, want 1", removed)
	}
	if l.Len() != 1 {
		t.Errorf("Len = %d, want 1", l.Len())
	}
}

func TestConcurrentAllow(t *testing.T) {
	l := New(0, 100) // no refill: exactly 100 requests may pass
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for g := 0; g < 20; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if ok, _ := l.Allow("shared"); ok {
					allowed.Add(1)
				}
				l.Allow("other")
				l.Cleanup(time.Hour)
			}
		}()
	}
	wg.Wait()
	if got := allowed.Load(); got != 100 {
		t.Errorf("allowed = %d, want 100", got)
	}
}

func TestCheckResultFields(t *testing.T) {
	l, now := newTestLimiter()
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		res := l.Check(ctx, "client")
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
		wantReset := now.Add(time.Duration(i+1) * time.Second)
		if !res.ResetAt.Equal(wantReset) {
			t.Errorf("req %d: ResetAt = %v, want %v", i+1, res.ResetAt, wantReset)
		}
	}

	denied := l.Check(ctx, "client")
	if denied.Allowed {
		t.Fatal("4th req: Allowed = true, want false")
	}
	if denied.Limit != 3 {
		t.Errorf("denied Limit = %d, want 3", denied.Limit)
	}
	if denied.Remaining != 0 {
		t.Errorf("denied Remaining = %d, want 0", denied.Remaining)
	}
	if denied.RetryAfter != time.Second {
		t.Errorf("denied RetryAfter = %v, want 1s", denied.RetryAfter)
	}
	if !denied.ResetAt.Equal(now.Add(time.Second)) {
		t.Errorf("denied ResetAt = %v, want %v", denied.ResetAt, now.Add(time.Second))
	}

	// Half-second advance: still denied, RetryAfter = 500ms.
	*now = now.Add(500 * time.Millisecond)
	half := l.Check(ctx, "client")
	if half.Allowed {
		t.Fatal("half-second req allowed, want denied")
	}
	if half.RetryAfter != 500*time.Millisecond {
		t.Errorf("half RetryAfter = %v, want 500ms", half.RetryAfter)
	}
	if !half.ResetAt.Equal(now.Add(500 * time.Millisecond)) {
		t.Errorf("half ResetAt = %v, want %v", half.ResetAt, now.Add(500*time.Millisecond))
	}

	// Another half-second: 1 token available again.
	*now = now.Add(500 * time.Millisecond)
	okRes := l.Check(ctx, "client")
	if !okRes.Allowed || okRes.Remaining != 0 || okRes.RetryAfter != 0 {
		t.Errorf("refilled res = %+v, want Allowed=true Remaining=0 RetryAfter=0", okRes)
	}
}

func TestCheckZeroRefillRate(t *testing.T) {
	l := New(0, 2)
	now := time.Unix(1_000_000, 0)
	l.now = func() time.Time { return now }

	r1 := l.Check(context.Background(), "k")
	if !r1.Allowed || r1.Limit != 2 || r1.Remaining != 1 || !r1.ResetAt.Equal(now.Add(time.Second)) {
		t.Errorf("r1 = %+v", r1)
	}
	r2 := l.Check(context.Background(), "k")
	if !r2.Allowed || r2.Remaining != 0 {
		t.Errorf("r2 = %+v", r2)
	}
	r3 := l.Check(context.Background(), "k")
	if r3.Allowed || r3.Remaining != 0 || r3.RetryAfter != time.Second {
		t.Errorf("r3 = %+v, want denied with 1s RetryAfter", r3)
	}
}

// keysInShard returns n distinct keys that all hash to targetShard.
func keysInShard(targetShard, n int) []string {
	keys := make([]string, 0, n)
	for i := 0; len(keys) < n; i++ {
		k := fmt.Sprintf("key-%d", i)
		if shardIndex(k) == targetShard {
			keys = append(keys, k)
		}
	}
	return keys
}

func TestSetMaxClientsBoundedEviction(t *testing.T) {
	// Global spoofed-IP flood must never exceed configured maxClients.
	l := New(1, 3).SetMaxClients(128)
	for i := 0; i < 2000; i++ {
		l.Allow(fmt.Sprintf("198.51.100.%d:%d", i%256, i))
	}
	if got := l.Len(); got > 128 {
		t.Fatalf("Len = %d, want <= 128", got)
	}

	// Minimum 1 per shard when max < numShards.
	lMin := New(1, 3).SetMaxClients(10)
	for i := 0; i < 500; i++ {
		lMin.Allow(fmt.Sprintf("ip-%d", i))
	}
	if got := lMin.Len(); got > numShards {
		t.Fatalf("min-cap Len = %d, want <= %d", got, numShards)
	}
}

func TestSetMaxClientsPrunesIdleThenOldest(t *testing.T) {
	// Cap of 128 => 2 entries per shard.
	l, now := newTestLimiter()
	l.SetMaxClients(128)
	keys := keysInShard(0, 4)

	// Insert keys[0] at t=0, keys[1] at t=1s, then refresh keys[0] at t=2s.
	l.Allow(keys[0])
	*now = now.Add(time.Second)
	l.Allow(keys[1])
	*now = now.Add(time.Second)
	l.Allow(keys[0]) // keys[0] is now newer than keys[1]

	// Inserting keys[2] into full shard 0 must evict keys[1] (oldest lastSeen), keeping keys[0].
	*now = now.Add(time.Second)
	l.Allow(keys[2])

	s := &l.shards[0]
	s.mu.Lock()
	_, has0 := s.clients[keys[0]]
	_, has1 := s.clients[keys[1]]
	_, has2 := s.clients[keys[2]]
	shardLen := len(s.clients)
	s.mu.Unlock()

	if shardLen != 2 {
		t.Fatalf("shardLen = %d, want 2", shardLen)
	}
	if !has0 || has1 || !has2 {
		t.Fatalf("shard contents: has0=%v has1=%v has2=%v, want true/false/true", has0, has1, has2)
	}

	// Advance past maxIdle (10m) so both keys[0] and keys[2] become idle;
	// inserting keys[3] should prune all idle entries in shard 0 first.
	*now = now.Add(11 * time.Minute)
	l.Allow(keys[3])

	s.mu.Lock()
	shardLen = len(s.clients)
	_, has3 := s.clients[keys[3]]
	s.mu.Unlock()
	if shardLen != 1 || !has3 {
		t.Fatalf("after idle prune: shardLen=%d has3=%v, want 1 and true", shardLen, has3)
	}
}

func TestHighConcurrencySharding(t *testing.T) {
	const (
		goroutines = 32
		keysPerG   = 25
		burst      = 5
		maxClients = 512
	)
	l := New(0, burst).SetMaxClients(maxClients)

	var wg sync.WaitGroup
	var totalAllowed atomic.Int64

	// Phase 1: contention across many distinct keys (within capacity so each key allows exactly burst).
	const distinctKeys = 64
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < distinctKeys; i++ {
				key := fmt.Sprintf("client-%d", (i+id)%distinctKeys)
				if res := l.Check(context.Background(), key); res.Allowed {
					totalAllowed.Add(1)
				}
			}
		}(g)
	}
	wg.Wait()

	if got, want := totalAllowed.Load(), int64(distinctKeys*burst); got != want {
		t.Errorf("totalAllowed = %d, want %d", got, want)
	}

	// Phase 2: flood with spoofed keys alongside concurrent Cleanup and Len under -race.
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < keysPerG*4; i++ {
				l.Check(context.Background(), fmt.Sprintf("flood-%d-%d", id, i))
				if i%10 == 0 {
					_ = l.Len()
					l.Cleanup(time.Hour)
				}
			}
		}(g)
	}
	wg.Wait()

	if got := l.Len(); got > maxClients {
		t.Errorf("Len after flood = %d, want <= %d", got, maxClients)
	}
}
