package queue

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/evaluator"
)

type fakeRepo struct {
	pending []sqlc.ListPendingEvaluationJobsRow
	typical []sqlc.ListTypicalEvaluationSecondsRow
}

func (r fakeRepo) ListPendingEvaluationJobs(context.Context) ([]sqlc.ListPendingEvaluationJobsRow, error) {
	return r.pending, nil
}

func (r fakeRepo) ListTypicalEvaluationSeconds(context.Context) ([]sqlc.ListTypicalEvaluationSecondsRow, error) {
	return r.typical, nil
}

var now = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func job(problem, status string, attempts int32, startedAgo time.Duration, progress string) sqlc.ListPendingEvaluationJobsRow {
	row := sqlc.ListPendingEvaluationJobsRow{
		SubmissionID: uuid.New(),
		LabID:        "perflab",
		ProblemID:    problem,
		Status:       status,
		Attempts:     attempts,
	}
	if status == "running" {
		row.StartedAt = pgtype.Timestamptz{Time: now.Add(-startedAgo), Valid: true}
	}
	if progress != "" {
		row.Progress = []byte(progress)
	}
	return row
}

func snapshot(t *testing.T, slots int, repo fakeRepo) *Snapshot {
	t.Helper()
	s := NewService(repo, slots)
	s.SetNow(func() time.Time { return now })
	sn, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	return sn
}

func typical(problem string, seconds float64, samples int64) sqlc.ListTypicalEvaluationSecondsRow {
	return sqlc.ListTypicalEvaluationSecondsRow{LabID: "perflab", ProblemID: problem, MedianSeconds: seconds, Samples: samples}
}

func TestQueuedSubmissionCountsWhatIsAheadAndEstimatesTheWait(t *testing.T) {
	running := job("p2", "running", 1, 10*time.Second, `{"steps":[{"id":"check","title":"正确性检查","total":48,"done":13,"state":"running"}]}`)
	earlier := job("w1", "queued", 0, 0, "")
	mine := job("p2", "queued", 1, 0, "")
	later := job("p1", "queued", 0, 0, "")
	sn := snapshot(t, 1, fakeRepo{
		pending: []sqlc.ListPendingEvaluationJobsRow{running, earlier, mine, later},
		typical: []sqlc.ListTypicalEvaluationSecondsRow{typical("p2", 28, 20), typical("w1", 7, 5), typical("p1", 27, 3)},
	})

	p, err := sn.Progress(mine.SubmissionID)
	if err != nil {
		t.Fatalf("Progress() error = %v", err)
	}
	if p.State != "queued" || p.Attempt != 2 || p.MaxAttempts != 3 {
		t.Fatalf("progress = %+v, want queued attempt 2 of 3", p)
	}
	// The running p2 has 18 s left, then w1 takes 7 s.
	if p.Ahead == nil || *p.Ahead != 2 || p.WaitSeconds == nil || *p.WaitSeconds != 25 {
		t.Fatalf("ahead %v wait %v, want 2 and 25", deref(p.Ahead), deref(p.WaitSeconds))
	}
	if p.TypicalSeconds == nil || *p.TypicalSeconds != 28 {
		t.Fatalf("typical = %v, want 28", deref(p.TypicalSeconds))
	}

	r, err := sn.Progress(running.SubmissionID)
	if err != nil {
		t.Fatalf("Progress(running) error = %v", err)
	}
	if r.State != "running" || r.Attempt != 1 || r.ElapsedSeconds == nil || *r.ElapsedSeconds != 10 || r.Ahead != nil {
		t.Fatalf("running progress = %+v", r)
	}
	if len(r.Steps) != 1 || r.Steps[0].Done != 13 || r.Steps[0].State != evaluator.StepRunning {
		t.Fatalf("running steps = %+v", r.Steps)
	}

	summary := sn.Summary()
	if summary.Queued != 3 || summary.Running != 1 || summary.WaitSeconds == nil || *summary.WaitSeconds != 18+7+28+27 {
		t.Fatalf("summary = %+v wait %v", summary, deref(summary.WaitSeconds))
	}
}

func TestEstimatesNeedEnoughHistory(t *testing.T) {
	running := job("p3", "running", 1, 5*time.Second, "")
	mine := job("w1", "queued", 0, 0, "")
	sn := snapshot(t, 1, fakeRepo{
		pending: []sqlc.ListPendingEvaluationJobsRow{running, mine},
		// p3 has too few scored runs to estimate; w1 has none at all.
		typical: []sqlc.ListTypicalEvaluationSecondsRow{typical("p3", 30, 2)},
	})
	p, err := sn.Progress(mine.SubmissionID)
	if err != nil {
		t.Fatalf("Progress() error = %v", err)
	}
	if p.Ahead == nil || *p.Ahead != 1 || p.WaitSeconds != nil || p.TypicalSeconds != nil {
		t.Fatalf("progress = %+v, want one ahead and no estimates", p)
	}
}

func TestAFreeSlotMeansNoWait(t *testing.T) {
	running := job("p3", "running", 1, 5*time.Second, "")
	mine := job("w1", "queued", 0, 0, "")
	sn := snapshot(t, 2, fakeRepo{pending: []sqlc.ListPendingEvaluationJobsRow{running, mine}})
	p, err := sn.Progress(mine.SubmissionID)
	if err != nil {
		t.Fatalf("Progress() error = %v", err)
	}
	if p.WaitSeconds == nil || *p.WaitSeconds != 0 {
		t.Fatalf("wait = %v, want 0 with a free slot", deref(p.WaitSeconds))
	}
}

func TestOverdueRunningEvaluationCountsAsNearlyDone(t *testing.T) {
	running := job("w1", "running", 1, 40*time.Second, "")
	mine := job("w1", "queued", 0, 0, "")
	sn := snapshot(t, 1, fakeRepo{
		pending: []sqlc.ListPendingEvaluationJobsRow{running, mine},
		typical: []sqlc.ListTypicalEvaluationSecondsRow{typical("w1", 7, 9)},
	})
	p, _ := sn.Progress(mine.SubmissionID)
	if p.WaitSeconds == nil || *p.WaitSeconds != 0 {
		t.Fatalf("wait = %v, want 0", deref(p.WaitSeconds))
	}
}

func TestFinishedSubmissionHasNoProgress(t *testing.T) {
	sn := snapshot(t, 1, fakeRepo{})
	p, err := sn.Progress(uuid.New())
	if err != nil || p != nil {
		t.Fatalf("Progress() = %+v, %v; want nil", p, err)
	}
}

func deref(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestTheExclusiveSectionBoundsTheWaitWithSeveralSlots(t *testing.T) {
	// Three slots, but every p2 evaluation holds the section for 20 of its
	// 28 seconds: three ahead take at least 60 s, not 28.
	held := job("p2", "running", 1, 10*time.Second, `{"exclusive":"held","exclusive_since":"`+now.Add(-5*time.Second).Format(time.RFC3339)+`"}`)
	waiting := job("p2", "running", 1, 8*time.Second, `{"exclusive":"waiting"}`)
	queued := job("p2", "queued", 0, 0, "")
	mine := job("p2", "queued", 0, 0, "")
	sn := snapshot(t, 3, fakeRepo{
		pending: []sqlc.ListPendingEvaluationJobsRow{held, waiting, queued, mine},
		typical: []sqlc.ListTypicalEvaluationSecondsRow{{LabID: "perflab", ProblemID: "p2", MedianSeconds: 28, MedianExclusiveSeconds: 20, Samples: 9}},
	})
	p, err := sn.Progress(mine.SubmissionID)
	if err != nil {
		t.Fatalf("Progress() error = %v", err)
	}
	// Section time left: 15 (held 5 of 20) + 20 + 20 = 55; slot work is
	// (18 + 20 + 28) / 3 = 22. The section bounds it.
	if p.WaitSeconds == nil || *p.WaitSeconds != 55 {
		t.Fatalf("wait = %v, want 55", deref(p.WaitSeconds))
	}

	w, err := sn.Progress(waiting.SubmissionID)
	if err != nil {
		t.Fatalf("Progress(waiting) error = %v", err)
	}
	if w.Exclusive != evaluator.ExclusiveWaiting || w.ExclusiveAhead == nil || *w.ExclusiveAhead != 1 {
		t.Fatalf("waiting progress = %+v ahead %v, want one ahead for the section", w, deref(w.ExclusiveAhead))
	}
	if h, _ := sn.Progress(held.SubmissionID); h.ExclusiveAhead != nil {
		t.Fatalf("holder has exclusive_ahead %v", deref(h.ExclusiveAhead))
	}
}

type countingRepo struct {
	fakeRepo
	typicalCalls int
}

func (r *countingRepo) ListTypicalEvaluationSeconds(ctx context.Context) ([]sqlc.ListTypicalEvaluationSecondsRow, error) {
	r.typicalCalls++
	return r.fakeRepo.ListTypicalEvaluationSeconds(ctx)
}

func TestTypicalDurationsAreReusedForAWhile(t *testing.T) {
	repo := &countingRepo{}
	s := NewService(repo, 1)
	clock := now
	s.SetNow(func() time.Time { return clock })
	for i := 0; i < 3; i++ {
		if _, err := s.Snapshot(context.Background()); err != nil {
			t.Fatalf("Snapshot() error = %v", err)
		}
		clock = clock.Add(2 * time.Second)
	}
	if repo.typicalCalls != 1 {
		t.Fatalf("typical read %d times within the TTL, want 1", repo.typicalCalls)
	}
	clock = clock.Add(typicalTTL)
	if _, err := s.Snapshot(context.Background()); err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if repo.typicalCalls != 2 {
		t.Fatalf("typical read %d times, want a fresh read after the TTL", repo.typicalCalls)
	}
}

func TestTimeWaitingForTheSectionIsNotCountedAsWork(t *testing.T) {
	// Running for 30 s, 20 of them waiting for the section: 10 s of a
	// typical 28 done, 18 left.
	running := job("p2", "running", 1, 30*time.Second, `{"exclusive":"held","exclusive_since":"`+now.Format(time.RFC3339)+`","exclusive_wait_seconds":20}`)
	mine := job("p2", "queued", 0, 0, "")
	sn := snapshot(t, 1, fakeRepo{
		pending: []sqlc.ListPendingEvaluationJobsRow{running, mine},
		typical: []sqlc.ListTypicalEvaluationSecondsRow{{LabID: "perflab", ProblemID: "p2", MedianSeconds: 28, MedianExclusiveSeconds: 0, Samples: 5}},
	})
	p, _ := sn.Progress(mine.SubmissionID)
	if p.WaitSeconds == nil || *p.WaitSeconds != 18 {
		t.Fatalf("wait = %v, want 18", deref(p.WaitSeconds))
	}
}
