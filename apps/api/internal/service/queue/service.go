// Package queue tells students where their pending submissions stand: how
// many evaluations are ahead, roughly how long the wait is, and what a
// running evaluation has reported.
package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/evaluator"
	"labkit.local/packages/go/jobs"
)

// minSamples is how many scored evaluations of a problem it takes before
// their median is shown as its typical duration. With fewer, an estimate
// would mislead more than it helps, so none is given.
const minSamples = 3

type Repository interface {
	ListPendingEvaluationJobs(context.Context) ([]sqlc.ListPendingEvaluationJobsRow, error)
	ListTypicalEvaluationSeconds(context.Context) ([]sqlc.ListTypicalEvaluationSecondsRow, error)
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return sqlc.New(pool)
}

type Service struct {
	repo  Repository
	slots int
	now   func() time.Time
}

// NewService builds the service for a worker that runs slots evaluations
// at a time.
func NewService(repo Repository, slots int) *Service {
	if slots < 1 {
		panic(fmt.Sprintf("queue: slots = %d, want at least 1", slots))
	}
	return &Service{repo: repo, slots: slots, now: time.Now}
}

func (s *Service) SetNow(now func() time.Time) { s.now = now }

// Progress is where one pending submission stands. Estimates are omitted,
// not zero, when there is too little history to make them.
type Progress struct {
	// State is "queued" or "running".
	State string `json:"state"`
	// Attempt is the evaluation run this is (queued: the next one); above
	// one, earlier runs hit system errors.
	Attempt     int `json:"attempt"`
	MaxAttempts int `json:"max_attempts"`
	// Ahead counts the evaluations that start or finish before this one
	// starts: those running and those queued earlier. Queued only.
	Ahead *int `json:"ahead,omitempty"`
	// WaitSeconds estimates the time until this evaluation starts. Queued only.
	WaitSeconds *int `json:"wait_seconds,omitempty"`
	// ElapsedSeconds is how long this run has been going. Running only.
	ElapsedSeconds *int `json:"elapsed_seconds,omitempty"`
	// TypicalSeconds is how long an evaluation of this problem usually takes.
	TypicalSeconds *int `json:"typical_seconds,omitempty"`
	// Steps and Exclusive are what the evaluator has reported. Running only.
	Steps     []evaluator.Step         `json:"steps,omitempty"`
	Exclusive evaluator.ExclusiveState `json:"exclusive,omitempty"`
}

// Summary describes the queue as a whole.
type Summary struct {
	Queued  int `json:"queued"`
	Running int `json:"running"`
	// WaitSeconds estimates how long a submission made now waits to start.
	WaitSeconds *int `json:"wait_seconds,omitempty"`
}

// Snapshot is the queue at one moment. Take one per request.
type Snapshot struct {
	pending []sqlc.ListPendingEvaluationJobsRow
	typical map[problemKey]float64
	slots   int
	now     time.Time
}

type problemKey struct{ lab, problem string }

func (s *Service) Snapshot(ctx context.Context) (*Snapshot, error) {
	pending, err := s.repo.ListPendingEvaluationJobs(ctx)
	if err != nil {
		return nil, err
	}
	stats, err := s.repo.ListTypicalEvaluationSeconds(ctx)
	if err != nil {
		return nil, err
	}
	typical := make(map[problemKey]float64, len(stats))
	for _, row := range stats {
		if row.Samples >= minSamples {
			typical[problemKey{row.LabID, row.ProblemID}] = row.MedianSeconds
		}
	}
	return &Snapshot{pending: pending, typical: typical, slots: s.slots, now: s.now()}, nil
}

// Progress returns where submissionID stands, or nil when it is not
// pending (finished, or not yet visible to the worker's queue).
func (sn *Snapshot) Progress(submissionID uuid.UUID) (*Progress, error) {
	index := -1
	for i, job := range sn.pending {
		if job.SubmissionID == submissionID {
			index = i
		}
	}
	if index < 0 {
		return nil, nil
	}
	job := sn.pending[index]
	out := &Progress{State: job.Status, MaxAttempts: jobs.MaxAttempts, TypicalSeconds: sn.typicalSeconds(job)}
	switch job.Status {
	case jobs.StatusQueued:
		out.Attempt = int(job.Attempts) + 1
		ahead := 0
		var before []sqlc.ListPendingEvaluationJobsRow
		for i, other := range sn.pending {
			if other.Status == jobs.StatusRunning || i < index {
				ahead++
				before = append(before, other)
			}
		}
		out.Ahead = &ahead
		out.WaitSeconds = sn.wait(before)
	case jobs.StatusRunning:
		out.Attempt = int(job.Attempts)
		if job.StartedAt.Valid {
			elapsed := int(sn.now.Sub(job.StartedAt.Time).Seconds())
			out.ElapsedSeconds = &elapsed
		}
		if len(job.Progress) > 0 {
			var reported evaluator.Progress
			if err := json.Unmarshal(job.Progress, &reported); err != nil {
				return nil, fmt.Errorf("decode progress of submission %s: %w", submissionID, err)
			}
			out.Steps = reported.Steps
			out.Exclusive = reported.Exclusive
		}
	default:
		return nil, fmt.Errorf("pending job of submission %s has status %q", submissionID, job.Status)
	}
	return out, nil
}

// Summary describes the whole queue, with the wait a new submission faces.
func (sn *Snapshot) Summary() Summary {
	var out Summary
	for _, job := range sn.pending {
		if job.Status == jobs.StatusRunning {
			out.Running++
		} else {
			out.Queued++
		}
	}
	out.WaitSeconds = sn.wait(sn.pending)
	return out
}

func (sn *Snapshot) typicalSeconds(job sqlc.ListPendingEvaluationJobsRow) *int {
	seconds, ok := sn.typical[problemKey{job.LabID, job.ProblemID}]
	if !ok {
		return nil
	}
	rounded := int(math.Round(seconds))
	return &rounded
}

// wait estimates how long until the evaluations in before have left a slot
// free: their remaining work spread over the slots. A running evaluation
// past its typical duration counts as nearly done. Without a typical
// duration for every one of them there is no estimate.
func (sn *Snapshot) wait(before []sqlc.ListPendingEvaluationJobsRow) *int {
	if len(before) < sn.slots {
		zero := 0
		return &zero
	}
	total := 0.0
	for _, job := range before {
		seconds, ok := sn.typical[problemKey{job.LabID, job.ProblemID}]
		if !ok {
			return nil
		}
		if job.Status == jobs.StatusRunning && job.StartedAt.Valid {
			seconds = math.Max(seconds-sn.now.Sub(job.StartedAt.Time).Seconds(), 0)
		}
		total += seconds
	}
	estimate := int(math.Round(total / float64(sn.slots)))
	return &estimate
}
