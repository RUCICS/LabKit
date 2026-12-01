// Package queue tells students where their pending submissions stand: how
// many evaluations are ahead, roughly how long the wait is, and what a
// running evaluation has reported.
package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sync"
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

	// The typical durations change only as evaluations finish, but every
	// poll of a pending submission reads them; they are kept this long.
	mu        sync.Mutex
	typical   map[problemKey]typicalSeconds
	typicalAt time.Time
}

// typicalTTL is how long the typical durations are reused.
const typicalTTL = 10 * time.Second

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
	// ExclusiveAhead counts the evaluations holding or due the exclusive
	// section before this one, while it waits for it.
	ExclusiveAhead *int `json:"exclusive_ahead,omitempty"`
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
	pending  []sqlc.ListPendingEvaluationJobsRow
	reported []*evaluator.Progress // per pending job; nil when it reported nothing
	typical  map[problemKey]typicalSeconds
	slots    int
	now      time.Time
}

// typicalSeconds is how long a problem's evaluations usually take, and how
// much of that they hold the exclusive section.
type typicalSeconds struct {
	total, exclusive float64
}

type problemKey struct{ lab, problem string }

func (s *Service) Snapshot(ctx context.Context) (*Snapshot, error) {
	pending, err := s.repo.ListPendingEvaluationJobs(ctx)
	if err != nil {
		return nil, err
	}
	typical, err := s.typicalSeconds(ctx)
	if err != nil {
		return nil, err
	}
	reported := make([]*evaluator.Progress, len(pending))
	for i, job := range pending {
		if len(job.Progress) == 0 {
			continue
		}
		var p evaluator.Progress
		if err := json.Unmarshal(job.Progress, &p); err != nil {
			return nil, fmt.Errorf("decode progress of submission %s: %w", job.SubmissionID, err)
		}
		reported[i] = &p
	}
	return &Snapshot{pending: pending, reported: reported, typical: typical, slots: s.slots, now: s.now()}, nil
}

func (s *Service) typicalSeconds(ctx context.Context) (map[problemKey]typicalSeconds, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.typical != nil && now.Sub(s.typicalAt) < typicalTTL {
		return s.typical, nil
	}
	stats, err := s.repo.ListTypicalEvaluationSeconds(ctx)
	if err != nil {
		return nil, err
	}
	typical := make(map[problemKey]typicalSeconds, len(stats))
	for _, row := range stats {
		if row.Samples >= minSamples {
			typical[problemKey{row.LabID, row.ProblemID}] = typicalSeconds{total: row.MedianSeconds, exclusive: row.MedianExclusiveSeconds}
		}
	}
	s.typical, s.typicalAt = typical, now
	return typical, nil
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
		var before []int
		for i, other := range sn.pending {
			if other.Status == jobs.StatusRunning || i < index {
				ahead++
				before = append(before, i)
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
		if reported := sn.reported[index]; reported != nil {
			out.Steps = reported.Steps
			out.Exclusive = reported.Exclusive
			if reported.Exclusive == evaluator.ExclusiveWaiting {
				ahead := 0
				for i, other := range sn.reported {
					if other == nil || i == index {
						continue
					}
					if other.Exclusive == evaluator.ExclusiveHeld || (other.Exclusive == evaluator.ExclusiveWaiting && i < index) {
						ahead++
					}
				}
				out.ExclusiveAhead = &ahead
			}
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
	all := make([]int, len(sn.pending))
	for i := range all {
		all[i] = i
	}
	out.WaitSeconds = sn.wait(all)
	return out
}

func (sn *Snapshot) typicalSeconds(job sqlc.ListPendingEvaluationJobsRow) *int {
	seconds, ok := sn.typical[problemKey{job.LabID, job.ProblemID}]
	if !ok {
		return nil
	}
	rounded := int(math.Round(seconds.total))
	return &rounded
}

// wait roughly estimates how long until the pending jobs at the given
// indexes are out of the way. Their remaining work is spread over the
// slots, but the exclusive section serves one evaluation at a time, so its
// remaining hold time bounds the wait from below; the larger of the two is
// the estimate. A running evaluation past its typical duration counts as
// nearly done. Without a typical duration for every job there is none.
func (sn *Snapshot) wait(before []int) *int {
	if len(before) < sn.slots {
		zero := 0
		return &zero
	}
	total, exclusive := 0.0, 0.0
	for _, i := range before {
		job := sn.pending[i]
		seconds, ok := sn.typical[problemKey{job.LabID, job.ProblemID}]
		if !ok {
			return nil
		}
		remaining, held := seconds.total, seconds.exclusive
		p := sn.reported[i]
		if job.Status == jobs.StatusRunning && job.StartedAt.Valid {
			// Typical durations leave out the wait for the section, so
			// the time this evaluation spent waiting does not count as work.
			worked := sn.now.Sub(job.StartedAt.Time).Seconds()
			if p != nil {
				worked -= p.ExclusiveWaitSeconds
				if p.Exclusive == evaluator.ExclusiveWaiting && p.ExclusiveSince != nil {
					worked -= sn.now.Sub(*p.ExclusiveSince).Seconds()
				}
			}
			remaining = math.Max(remaining-worked, 0)
		}
		if p != nil {
			sofar := p.ExclusiveSeconds
			if p.Exclusive == evaluator.ExclusiveHeld && p.ExclusiveSince != nil {
				sofar += sn.now.Sub(*p.ExclusiveSince).Seconds()
			}
			held = math.Max(held-sofar, 0)
		}
		total += remaining
		exclusive += held
	}
	estimate := int(math.Round(math.Max(total/float64(sn.slots), exclusive)))
	return &estimate
}
