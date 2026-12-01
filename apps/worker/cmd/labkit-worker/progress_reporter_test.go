package main

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"labkit.local/packages/go/evaluator"
)

type recordingProgressStore struct {
	mu     sync.Mutex
	writes [][]byte
	wrote  chan struct{}
}

func (s *recordingProgressStore) UpdateProgress(_ context.Context, _ uuid.UUID, _ string, body []byte) error {
	s.mu.Lock()
	s.writes = append(s.writes, body)
	s.mu.Unlock()
	s.wrote <- struct{}{}
	return nil
}

func TestProgressReporterWritesTheLatestProgressAtMostOncePerInterval(t *testing.T) {
	store := &recordingProgressStore{wrote: make(chan struct{}, 16)}
	r := startProgressReporter(context.Background(), store, uuid.New(), "worker-1", 200*time.Millisecond)

	step := func(done int) evaluator.Progress {
		return evaluator.Progress{Steps: []evaluator.Step{{ID: "check", Title: "正确性检查", Total: 10, Done: done, State: evaluator.StepRunning}}}
	}
	r.report(step(1))
	<-store.wrote
	// Within the interval: only the last of these may be written, after it.
	start := time.Now()
	for done := 2; done <= 9; done++ {
		r.report(step(done))
	}
	<-store.wrote
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("second write after %v, want about the interval", elapsed)
	}
	r.stop()

	if len(store.writes) != 2 {
		t.Fatalf("writes = %d, want 2", len(store.writes))
	}
	var last evaluator.Progress
	if err := json.Unmarshal(store.writes[1], &last); err != nil {
		t.Fatalf("decode write: %v", err)
	}
	if last.Steps[0].Done != 9 {
		t.Fatalf("second write done = %d, want the latest (9)", last.Steps[0].Done)
	}
}

func TestProgressReporterWritesThePendingProgressWhenStopped(t *testing.T) {
	store := &recordingProgressStore{wrote: make(chan struct{}, 16)}
	r := startProgressReporter(context.Background(), store, uuid.New(), "worker-1", time.Hour)
	r.report(evaluator.Progress{ExclusiveSeconds: 1})
	<-store.wrote
	// Inside the interval: held back until stop.
	r.report(evaluator.Progress{ExclusiveSeconds: 12.5})
	r.stop()

	if len(store.writes) != 2 {
		t.Fatalf("writes = %d, want the pending one written on stop", len(store.writes))
	}
	var last evaluator.Progress
	if err := json.Unmarshal(store.writes[1], &last); err != nil {
		t.Fatalf("decode write: %v", err)
	}
	if last.ExclusiveSeconds != 12.5 {
		t.Fatalf("final write = %+v", last)
	}
}
