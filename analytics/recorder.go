package analytics

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

const (
	// DefaultBuffer is the default channel capacity.
	DefaultBuffer = 10000
	// BatchSize is the number of queued clicks that triggers a flush.
	BatchSize = 500
	// FlushInterval is the longest a click waits after the first queued click.
	FlushInterval = time.Second

	defaultWriteTimeout   = 5 * time.Second
	finalFlushTimeout     = 5 * time.Second
	defaultMaxRetries     = 3
	defaultRetryBaseDelay = 100 * time.Millisecond
)

// Recorder queues clicks in memory and writes them in batches.
type Recorder struct {
	ch             chan Click
	writer         ClickWriter
	interval       time.Duration
	writeTimeout   time.Duration
	maxRetries     int
	retryBaseDelay time.Duration

	recorded atomic.Int64
	dropped  atomic.Int64
	written  atomic.Int64
	failed   atomic.Int64
}

// NewRecorder returns a Recorder with the given buffer capacity (DefaultBuffer if <= 0).
func NewRecorder(w ClickWriter, buffer int) *Recorder {
	if buffer <= 0 {
		buffer = DefaultBuffer
	}
	return &Recorder{
		ch:             make(chan Click, buffer),
		writer:         w,
		interval:       FlushInterval,
		writeTimeout:   defaultWriteTimeout,
		maxRetries:     defaultMaxRetries,
		retryBaseDelay: defaultRetryBaseDelay,
	}
}

// Record queues c without blocking. If the buffer is full, the click is dropped and counted.
func (r *Recorder) Record(c Click) {
	select {
	case r.ch <- c:
		r.recorded.Add(1)
	default:
		r.dropped.Add(1)
	}
}

// Recorded returns the number of clicks enqueued into the buffer.
func (r *Recorder) Recorded() int64 { return r.recorded.Load() }

// Dropped returns the number of clicks dropped because the buffer was full.
func (r *Recorder) Dropped() int64 { return r.dropped.Load() }

// Written returns the number of clicks successfully persisted by the writer.
func (r *Recorder) Written() int64 { return r.written.Load() }

// Failed returns the number of clicks whose batch failed all write attempts.
func (r *Recorder) Failed() int64 { return r.failed.Load() }

// QueueLen returns the current number of clicks queued in the buffer.
func (r *Recorder) QueueLen() int { return len(r.ch) }

// Run collects clicks and flushes at BatchSize clicks or one interval after the
// first queued click. When ctx is cancelled it finishes any in-flight write,
// drains the channel, flushes the rest, and returns. Call Run once.
func (r *Recorder) Run(ctx context.Context) {
	batch := make([]Click, 0, BatchSize)
	timer := time.NewTimer(r.interval)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	timerOn := false

	flush := func() {
		if timerOn {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timerOn = false
		}
		if len(batch) == 0 {
			return
		}
		timeout := r.writeTimeout
		if timeout <= 0 {
			timeout = defaultWriteTimeout
		}
		wctx, cancel := context.WithTimeout(context.Background(), timeout)
		r.write(wctx, batch)
		cancel()
		batch = batch[:0]
	}

	shutdown := func() {
		r.drain(batch)
		slog.Info("analytics stopped",
			"recorded", r.Recorded(),
			"written", r.Written(),
			"dropped", r.Dropped(),
			"failed", r.Failed(),
		)
	}

	for {
		if ctx.Err() != nil {
			shutdown()
			return
		}
		select {
		case c := <-r.ch:
			batch = append(batch, c)
			if len(batch) == 1 {
				timer.Reset(r.interval)
				timerOn = true
			}
			if len(batch) >= BatchSize {
				flush()
			}
		case <-timer.C:
			timerOn = false
			flush()
		case <-ctx.Done():
			shutdown()
			return
		}
	}
}

// drain moves everything left in the channel into batches and writes them
// with a fresh context, since the shutdown context is already cancelled.
func (r *Recorder) drain(batch []Click) {
	fctx, cancel := context.WithTimeout(context.Background(), finalFlushTimeout)
	defer cancel()
	for {
		select {
		case c := <-r.ch:
			batch = append(batch, c)
			if len(batch) >= BatchSize {
				r.write(fctx, batch)
				batch = batch[:0]
			}
		default:
			if len(batch) > 0 {
				r.write(fctx, batch)
			}
			return
		}
	}
}

func (r *Recorder) write(wctx context.Context, batch []Click) {
	if len(batch) == 0 {
		return
	}
	attempts := r.maxRetries
	if attempts < 1 {
		attempts = 1
	}
	delay := r.retryBaseDelay
	var lastErr error
	attemptsMade := 0

	for attempt := 0; attempt < attempts; attempt++ {
		if err := wctx.Err(); err != nil {
			lastErr = err
			break
		}
		attemptsMade++
		err := r.writer.WriteBatch(wctx, batch)
		if err == nil {
			r.written.Add(int64(len(batch)))
			return
		}
		lastErr = err
		if attempt == attempts-1 {
			break
		}
		if wctx.Err() != nil {
			break
		}
		slog.Warn("click batch write failed, retrying",
			"error", err,
			"clicks", len(batch),
			"attempt", attemptsMade,
			"max_attempts", attempts,
			"backoff", delay,
		)
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-wctx.Done():
				timer.Stop()
				r.failed.Add(int64(len(batch)))
				slog.Error("click batch write aborted during retry backoff",
					"error", wctx.Err(),
					"last_error", lastErr,
					"clicks", len(batch),
					"attempts", attemptsMade,
				)
				return
			}
			delay *= 2
		}
	}

	r.failed.Add(int64(len(batch)))
	slog.Error("click batch write failed",
		"error", lastErr,
		"clicks", len(batch),
		"attempts", attemptsMade,
	)
}
