package main

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	"labkit.local/packages/go/evaluator"
)

type progressStore interface {
	UpdateProgress(context.Context, uuid.UUID, string, []byte) error
}

// progressReporter keeps a job's stored progress current without turning
// every control message into a database write: it writes the latest
// progress, then waits at least the interval before the next write.
type progressReporter struct {
	mu     sync.Mutex
	latest *evaluator.Progress
	wake   chan struct{}
	quit   chan struct{}
	done   chan struct{}
}

func startProgressReporter(ctx context.Context, store progressStore, jobID uuid.UUID, workerID string, interval time.Duration) *progressReporter {
	r := &progressReporter{
		wake: make(chan struct{}, 1),
		quit: make(chan struct{}),
		done: make(chan struct{}),
	}
	go r.run(ctx, store, jobID, workerID, interval)
	return r
}

// report records p as the latest progress. It never blocks.
func (r *progressReporter) report(p evaluator.Progress) {
	r.mu.Lock()
	r.latest = &p
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// stop ends the reporter after writing any progress not yet written: the
// final progress records how long the job held the exclusive section,
// which wait estimates are drawn from.
func (r *progressReporter) stop() {
	close(r.quit)
	<-r.done
}

func (r *progressReporter) run(ctx context.Context, store progressStore, jobID uuid.UUID, workerID string, interval time.Duration) {
	defer close(r.done)
	write := func() {
		r.mu.Lock()
		p := r.latest
		r.latest = nil
		r.mu.Unlock()
		if p == nil {
			return
		}
		body, err := json.Marshal(p)
		if err != nil {
			panic(err) // Progress holds only strings, numbers and times
		}
		// Progress serves display and estimates only: a failed write must
		// not fail the evaluation, and the next report overwrites it.
		if err := store.UpdateProgress(ctx, jobID, workerID, body); err != nil {
			log.Printf("labkit worker %q: store progress of job %s: %v", workerID, jobID, err)
		}
	}
	for {
		select {
		case <-r.quit:
			write()
			return
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		write()
		select {
		case <-r.quit:
			write()
			return
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
