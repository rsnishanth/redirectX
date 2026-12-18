package ratelimit

import (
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
