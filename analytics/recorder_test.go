package analytics

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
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

type flakyWriter struct {
	mu           sync.Mutex
	failAttempts int // fail while call number <= failAttempts; < 0 fails forever
	calls        int
	batches      [][]Click
	notify       chan struct{}
}

func (f *flakyWriter) WriteBatch(_ context.Context, clicks []Click) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failAttempts < 0 || f.calls <= f.failAttempts {
		return errors.New("transient db error")
	}
	f.batches = append(f.batches, append([]Click(nil), clicks...))
	if f.notify != nil {
		select {
		case f.notify <- struct{}{}:
		default:
		}
	}
	return nil
}

func (f *flakyWriter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *flakyWriter) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, b := range f.batches {
		n += len(b)
	}
	return n
}

func TestRetrySucceedsOnTransientError(t *testing.T) {
	w := &flakyWriter{failAttempts: 2, notify: make(chan struct{}, 10)}
	r := NewRecorder(w, 2000)
	r.interval = time.Hour
	r.retryBaseDelay = time.Millisecond

	stop := start(r)
	for i := 0; i < BatchSize; i++ {
		r.Record(Click{Code: strconv.Itoa(i)})
	}

	select {
	case <-w.notify:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for retried batch to succeed")
	}
	stop()

	if got := w.callCount(); got != 3 {
		t.Errorf("calls = %d, want 3", got)
	}
	if got := w.total(); got != BatchSize {
		t.Errorf("stored clicks = %d, want %d", got, BatchSize)
	}
	if got := r.Written(); got != BatchSize {
		t.Errorf("Written = %d, want %d", got, BatchSize)
	}
	if got := r.Failed(); got != 0 {
		t.Errorf("Failed = %d, want 0", got)
	}
}

func TestPermanentFailureCountsFailed(t *testing.T) {
	w := &flakyWriter{failAttempts: -1}
	r := NewRecorder(w, 2000)
	r.interval = time.Hour
	r.retryBaseDelay = time.Millisecond

	for i := 0; i < BatchSize; i++ {
		r.Record(Click{Code: strconv.Itoa(i)})
	}
	stop := start(r)
	stop()

	if got := w.callCount(); got != 3 {
		t.Errorf("calls = %d, want 3", got)
	}
	if got := r.Failed(); got != BatchSize {
		t.Errorf("Failed = %d, want %d", got, BatchSize)
	}
	if got := r.Written(); got != 0 {
		t.Errorf("Written = %d, want 0", got)
	}
}

func TestRetryRespectsWriteTimeoutDuringBackoff(t *testing.T) {
	w := &flakyWriter{failAttempts: -1}
	r := NewRecorder(w, 100)
	r.interval = 10 * time.Millisecond
	r.writeTimeout = 40 * time.Millisecond
	r.retryBaseDelay = 5 * time.Second

	startTime := time.Now()
	stop := start(r)
	for i := 0; i < 5; i++ {
		r.Record(Click{Code: "x"})
	}
	// Wait until the normal flush triggers and fails on writeTimeout.
	deadline := time.Now().Add(2 * time.Second)
	for r.Failed() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	stop()

	if elapsed := time.Since(startTime); elapsed >= time.Second {
		t.Errorf("write took %v, expected backoff to abort on writeTimeout", elapsed)
	}
	if got := w.callCount(); got != 1 {
		t.Errorf("calls = %d, want 1", got)
	}
	if got := r.Failed(); got != 5 {
		t.Errorf("Failed = %d, want 5", got)
	}
	if got := r.Written(); got != 0 {
		t.Errorf("Written = %d, want 0", got)
	}
}

type blockingWriter struct {
	mu           sync.Mutex
	calls        int
	batches      [][]Click
	batch1CtxErr error
	inFlight     chan struct{}
	release      chan struct{}
}

func (b *blockingWriter) WriteBatch(ctx context.Context, clicks []Click) error {
	b.mu.Lock()
	b.calls++
	call := b.calls
	b.mu.Unlock()

	if call == 1 {
		close(b.inFlight)
		<-b.release
		b.mu.Lock()
		b.batch1CtxErr = ctx.Err()
		b.mu.Unlock()
	}

	b.mu.Lock()
	b.batches = append(b.batches, append([]Click(nil), clicks...))
	b.mu.Unlock()
	return nil
}

func (b *blockingWriter) stats() (calls, total int, batch1Err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, batch := range b.batches {
		total += len(batch)
	}
	return b.calls, total, b.batch1CtxErr
}

func TestCancelDuringInFlightWriteDoesNotAbortBatch(t *testing.T) {
	w := &blockingWriter{
		inFlight: make(chan struct{}),
		release:  make(chan struct{}),
	}
	r := NewRecorder(w, 2000)
	r.interval = time.Hour

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Run(ctx)
	}()

	for i := 0; i < BatchSize; i++ {
		r.Record(Click{Code: "b1-" + strconv.Itoa(i)})
	}

	select {
	case <-w.inFlight:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for batch 1 write to start")
	}

	const extra = 25
	for i := 0; i < extra; i++ {
		r.Record(Click{Code: "b2-" + strconv.Itoa(i)})
	}

	// Cancel Run's context while batch 1 is still in-flight.
	cancel()

	// Release batch 1; its write context must remain active (ctx.Err() == nil).
	close(w.release)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Run to finish draining")
	}

	calls, total, batch1Err := w.stats()
	if batch1Err != nil {
		t.Errorf("batch 1 ctx.Err() = %v, want nil", batch1Err)
	}
	if calls != 2 {
		t.Errorf("WriteBatch calls = %d, want 2", calls)
	}
	if total != BatchSize+extra {
		t.Errorf("total written clicks = %d, want %d", total, BatchSize+extra)
	}
	if got := r.Written(); got != BatchSize+extra {
		t.Errorf("Written = %d, want %d", got, BatchSize+extra)
	}
	if got := r.Failed(); got != 0 {
		t.Errorf("Failed = %d, want 0", got)
	}
	if got := r.Recorded(); got != BatchSize+extra {
		t.Errorf("Recorded = %d, want %d", got, BatchSize+extra)
	}
	if got := r.QueueLen(); got != 0 {
		t.Errorf("QueueLen = %d, want 0", got)
	}
}

type scriptedWriter struct {
	failAfter atomic.Int32 // succeed while call <= failAfter; fail afterward
	calls     atomic.Int32
	notify    chan struct{}
}

func (s *scriptedWriter) WriteBatch(_ context.Context, _ []Click) error {
	c := s.calls.Add(1)
	if c <= s.failAfter.Load() {
		select {
		case s.notify <- struct{}{}:
		default:
		}
		return nil
	}
	return errors.New("permanent failure")
}

func TestCountersAndQueueLen(t *testing.T) {
	w := &scriptedWriter{notify: make(chan struct{}, 10)}
	w.failAfter.Store(1) // first WriteBatch succeeds; subsequent ones fail

	r := NewRecorder(w, 5)
	r.interval = 20 * time.Millisecond
	r.retryBaseDelay = time.Millisecond

	if r.QueueLen() != 0 || r.Recorded() != 0 || r.Dropped() != 0 || r.Written() != 0 || r.Failed() != 0 {
		t.Fatalf("initial counters non-zero: queue=%d recorded=%d dropped=%d written=%d failed=%d",
			r.QueueLen(), r.Recorded(), r.Dropped(), r.Written(), r.Failed())
	}

	// Fill buffer (5) and drop 3 while Run is not started.
	for i := 0; i < 8; i++ {
		r.Record(Click{Code: "x"})
	}
	if got := r.QueueLen(); got != 5 {
		t.Errorf("QueueLen = %d, want 5", got)
	}
	if got := r.Recorded(); got != 5 {
		t.Errorf("Recorded = %d, want 5", got)
	}
	if got := r.Dropped(); got != 3 {
		t.Errorf("Dropped = %d, want 3", got)
	}

	// Start Run; the 5 queued clicks flush and succeed.
	stop := start(r)
	select {
	case <-w.notify:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first batch")
	}

	// Wait briefly for Written() to reflect the completed batch (WriteBatch signals before r.written.Add).
	deadline := time.Now().Add(2 * time.Second)
	for r.Written() != 5 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := r.Written(); got != 5 {
		t.Errorf("Written after batch 1 = %d, want 5", got)
	}
	if got := r.QueueLen(); got != 0 {
		t.Errorf("QueueLen after batch 1 = %d, want 0", got)
	}

	// Enqueue 4 more clicks; writer now fails permanently so all 4 count as failed.
	for i := 0; i < 4; i++ {
		r.Record(Click{Code: "y"})
	}
	stop()

	if got := r.Recorded(); got != 9 {
		t.Errorf("Recorded = %d, want 9", got)
	}
	if got := r.Dropped(); got != 3 {
		t.Errorf("Dropped = %d, want 3", got)
	}
	if got := r.Written(); got != 5 {
		t.Errorf("Written = %d, want 5", got)
	}
	if got := r.Failed(); got != 4 {
		t.Errorf("Failed = %d, want 4", got)
	}
	if got := r.QueueLen(); got != 0 {
		t.Errorf("QueueLen after stop = %d, want 0", got)
	}
}
