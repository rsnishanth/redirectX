package analytics

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"
)

type fakeWriter struct {
	mu      sync.Mutex
	batches [][]Click
	notify  chan struct{}
}

func newFakeWriter() *fakeWriter { return &fakeWriter{notify: make(chan struct{}, 1000)} }

func (f *fakeWriter) WriteBatch(_ context.Context, clicks []Click) error {
	f.mu.Lock()
	f.batches = append(f.batches, append([]Click(nil), clicks...))
	f.mu.Unlock()
	f.notify <- struct{}{}
	return nil
}

func (f *fakeWriter) sizes() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	var s []int
	for _, b := range f.batches {
		s = append(s, len(b))
	}
	return s
}

func (f *fakeWriter) total() int {
	n := 0
	for _, s := range f.sizes() {
		n += s
	}
	return n
}

func (f *fakeWriter) waitBatch(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case <-f.notify:
	case <-time.After(d):
		t.Fatal("timed out waiting for a batch")
	}
}

func start(r *Recorder) (cancel func()) {
	ctx, c := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	return func() { c(); <-done }
}

func TestRecordNeverBlocksWhenFull(t *testing.T) {
	r := NewRecorder(newFakeWriter(), 10) // Run not started: nothing drains
	done := make(chan struct{})
	go func() {
		for i := 0; i < 25; i++ {
			r.Record(Click{Code: "x"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Record blocked")
	}
	if got := r.Dropped(); got != 15 {
		t.Errorf("Dropped = %d, want 15", got)
	}
}

func TestBatchFlushesAtSize(t *testing.T) {
	w := newFakeWriter()
	r := NewRecorder(w, 2000)
	r.interval = time.Hour // only the size trigger can flush
	stop := start(r)
	defer stop()
	for i := 0; i < BatchSize; i++ {
		r.Record(Click{Code: "x"})
	}
	w.waitBatch(t, 2*time.Second)
	if s := w.sizes(); len(s) != 1 || s[0] != BatchSize {
		t.Errorf("batches = %v, want [%d]", s, BatchSize)
	}
}

func TestPartialBatchFlushesAfterInterval(t *testing.T) {
	w := newFakeWriter()
	r := NewRecorder(w, 100)
	r.interval = 50 * time.Millisecond
	stop := start(r)
	defer stop()
	for i := 0; i < 3; i++ {
		r.Record(Click{Code: "x"})
	}
	w.waitBatch(t, 2*time.Second)
	if s := w.sizes(); len(s) != 1 || s[0] != 3 {
		t.Errorf("batches = %v, want [3]", s)
	}
}

func TestCancelFlushesEverything(t *testing.T) {
	w := newFakeWriter()
	r := NewRecorder(w, 5000)
	r.interval = time.Hour
	for i := 0; i < 1234; i++ { // queued before Run starts
		r.Record(Click{Code: strconv.Itoa(i)})
	}
	stop := start(r)
	stop() // returns only after Run has finished
	if got := w.total(); got != 1234 {
		t.Errorf("flushed %d, want 1234", got)
	}
}

func TestConcurrentProducers(t *testing.T) {
	w := newFakeWriter()
	r := NewRecorder(w, 100000)
	r.interval = 10 * time.Millisecond
	stop := start(r)
	const producers, each = 8, 1000
	var wg sync.WaitGroup
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				r.Record(Click{Code: "x"})
			}
		}()
	}
	wg.Wait()
	stop()
	if got := w.total() + int(r.Dropped()); got != producers*each {
		t.Errorf("written+dropped = %d, want %d", got, producers*each)
	}
	if r.Dropped() != 0 {
		t.Errorf("Dropped = %d, want 0", r.Dropped())
	}
}
