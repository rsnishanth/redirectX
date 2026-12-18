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

	finalFlushTimeout = 5 * time.Second
)

// Recorder queues clicks in memory and writes them in batches.
type Recorder struct {
	ch       chan Click
	writer   ClickWriter
	interval time.Duration
	dropped  atomic.Int64
}

// NewRecorder returns a Recorder with the given buffer capacity (DefaultBuffer if <= 0).
func NewRecorder(w ClickWriter, buffer int) *Recorder {
	if buffer <= 0 {
		buffer = DefaultBuffer
	}
	return &Recorder{ch: make(chan Click, buffer), writer: w, interval: FlushInterval}
}

// Record queues c without blocking. If the buffer is full, the click is dropped and counted.
func (r *Recorder) Record(c Click) {
	select {
	case r.ch <- c:
	default:
		r.dropped.Add(1)
	}
}

// Dropped returns the number of clicks dropped because the buffer was full.
func (r *Recorder) Dropped() int64 { return r.dropped.Load() }

// Run collects clicks and flushes at BatchSize clicks or one interval after the
// first queued click. When ctx is cancelled it drains the channel, flushes the
// rest, and returns. Call Run once.
func (r *Recorder) Run(ctx context.Context) {
	batch := make([]Click, 0, BatchSize)
	timer := time.NewTimer(r.interval)
	if !timer.Stop() {
		<-timer.C
	}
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
		r.write(ctx, batch)
		batch = batch[:0]
	}

	for {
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
			r.drain(batch)
			slog.Info("analytics stopped", "dropped", r.Dropped())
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

func (r *Recorder) write(ctx context.Context, batch []Click) {
	if err := r.writer.WriteBatch(ctx, batch); err != nil {
		slog.Error("click batch write failed", "error", err, "clicks", len(batch))
	}
}
