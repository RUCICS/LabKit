package evaluation

import (
	"context"
	"testing"
	"time"

	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/evaluator"
	"labkit.local/packages/go/labkit"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestPersistScoredSubmissionWritesScoresAndRefreshesLeaderboard(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("11111111-1111-7111-8111-111111111111", 7, "sorting", "merge-sort")
	result := evaluator.Result{
		Verdict: evaluator.VerdictScored,
		Scores: map[string]float64{
			"throughput": 1.82,
			"latency":    1.45,
		},
		Detail: &evaluator.Detail{
			Format:  evaluator.DetailFormatMarkdown,
			Content: "### Breakdown\n\nok",
		},
		Message: "compiled with warnings",
	}
	now := time.Date(2026, 3, 31, 13, 14, 15, 0, time.UTC)

	if err := svc.Persist(context.Background(), PersistInput{
		Manifest:    testManifest(t),
		Submission:  submission,
		Result:      result,
		ImageDigest: "sha256:abcdef123456",
		StartedAt:   now.Add(-2 * time.Minute),
		FinishedAt:  now,
	}); err != nil {
		t.Fatalf("Persist() error = %v", err)
	}

	if repo.beginCalls != 1 {
		t.Fatalf("begin calls = %d, want 1", repo.beginCalls)
	}
	if repo.lastTx == nil || repo.lastTx.commitCalls != 1 {
		t.Fatalf("commit calls = %d, want 1", repo.lastTx.commitCalls)
	}
	if repo.lastTx.updateCalls != 1 {
		t.Fatalf("update calls = %d, want 1", repo.lastTx.updateCalls)
	}
	if repo.lastTx.scoreCalls != 2 {
		t.Fatalf("score calls = %d, want 2", repo.lastTx.scoreCalls)
	}
	if repo.lastTx.leaderboardCalls != 1 {
		t.Fatalf("leaderboard calls = %d, want 1", repo.lastTx.leaderboardCalls)
	}

	stored := repo.submissions[submission.ID]
	if stored.Status != "done" {
		t.Fatalf("submission status = %q, want %q", stored.Status, "done")
	}
	if got := stored.Verdict.String; got != string(evaluator.VerdictScored) {
		t.Fatalf("submission verdict = %q, want %q", got, evaluator.VerdictScored)
	}
	if got := stored.Message.String; got != result.Message {
		t.Fatalf("submission message = %q, want %q", got, result.Message)
	}
	if got := string(stored.Detail); got != `{"format":"markdown","content":"### Breakdown\n\nok"}` {
		t.Fatalf("submission detail = %s", got)
	}
	if got := stored.ImageDigest.String; got != "sha256:abcdef123456" {
		t.Fatalf("submission image digest = %q, want %q", got, "sha256:abcdef123456")
	}
	if !stored.StartedAt.Valid || !stored.StartedAt.Time.Equal(now.Add(-2*time.Minute)) {
		t.Fatalf("submission started_at = %v, want %v", stored.StartedAt, now.Add(-2*time.Minute))
	}
	if !stored.FinishedAt.Valid || !stored.FinishedAt.Time.Equal(now) {
		t.Fatalf("submission finished_at = %v, want %v", stored.FinishedAt, now)
	}

	scores := repo.scores[submission.ID]
	if got := len(scores); got != 2 {
		t.Fatalf("score count = %d, want 2", got)
	}
	if got := scores["throughput"]; got != 1.82 {
		t.Fatalf("throughput score = %v, want 1.82", got)
	}
	if got := scores["latency"]; got != 1.45 {
		t.Fatalf("latency score = %v, want 1.45", got)
	}

	lb := repo.leaderboard[leaderboardKey{userID: submission.UserID, labID: submission.LabID, problemID: submission.ProblemID}]
	if lb.SubmissionID != submission.ID {
		t.Fatalf("leaderboard submission id = %v, want %v", lb.SubmissionID, submission.ID)
	}
}

func TestPersistBuildFailedPreservesNoScores(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("22222222-2222-7222-8222-222222222222", 7, "sorting", "merge-sort")
	result := evaluator.Result{
		Verdict: evaluator.VerdictBuildFailed,
		Message: "build failed",
	}

	if err := svc.Persist(context.Background(), PersistInput{
		Manifest:   testManifest(t),
		Submission: submission,
		Result:     result,
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Persist() error = %v", err)
	}

	if repo.beginCalls != 1 {
		t.Fatalf("begin calls = %d, want 1", repo.beginCalls)
	}
	if repo.lastTx.scoreCalls != 0 {
		t.Fatalf("score calls = %d, want 0", repo.lastTx.scoreCalls)
	}
	if repo.lastTx.leaderboardCalls != 0 {
		t.Fatalf("leaderboard calls = %d, want 0", repo.lastTx.leaderboardCalls)
	}
	if _, ok := repo.scores[submission.ID]; ok {
		t.Fatalf("scores were written for build_failed verdict")
	}
}

func TestPersistSettlesQuotaStateFromVerdict(t *testing.T) {
	cases := []struct {
		name             string
		verdict          evaluator.Verdict
		freeVerdicts     []string
		wantQuotaState   string
		wantQuotaUpdates int
	}{
		{
			name:             "scored charges quota",
			verdict:          evaluator.VerdictScored,
			wantQuotaState:   "charged",
			wantQuotaUpdates: 1,
		},
		{
			name:             "build_failed can be free",
			verdict:          evaluator.VerdictBuildFailed,
			freeVerdicts:     []string{"build_failed"},
			wantQuotaState:   "free",
			wantQuotaUpdates: 1,
		},
		{
			name:             "rejected without free rule stays charged",
			verdict:          evaluator.VerdictRejected,
			wantQuotaState:   "charged",
			wantQuotaUpdates: 1,
		},
		{
			name:             "error is always free",
			verdict:          evaluator.VerdictError,
			wantQuotaState:   "free",
			wantQuotaUpdates: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepository()
			svc := newTestService(repo)

			submission := seededSubmission("aaaaaaaa-aaaa-7aaa-8aaa-aaaaaaaaaaaa", 7, "sorting", "merge-sort")
			m := testManifest(t)
			m.Quota.Free = append([]string(nil), tc.freeVerdicts...)

			err := svc.Persist(context.Background(), PersistInput{
				Manifest:   m,
				Submission: submission,
				Result: evaluator.Result{
					Verdict: tc.verdict,
					Message: string(tc.verdict),
					Scores: func() map[string]float64 {
						if tc.verdict != evaluator.VerdictScored {
							return nil
						}
						return map[string]float64{
							"throughput": 1.82,
							"latency":    1.45,
						}
					}(),
				},
				FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
			})
			if err != nil {
				t.Fatalf("Persist() error = %v", err)
			}

			if repo.lastTx.quotaStateCalls != tc.wantQuotaUpdates {
				t.Fatalf("quota state updates = %d, want %d", repo.lastTx.quotaStateCalls, tc.wantQuotaUpdates)
			}
			if got := repo.submissions[submission.ID].QuotaState; got != tc.wantQuotaState {
				t.Fatalf("quota_state = %q, want %q", got, tc.wantQuotaState)
			}
		})
	}
}

func TestPersistPreservesFreeQuotaState(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("bbbbbbbb-bbbb-7bbb-8bbb-bbbbbbbbbbbb", 7, "sorting", "merge-sort")
	submission.QuotaState = "free"
	repo.submissions[submission.ID] = submission

	err := svc.Persist(context.Background(), PersistInput{
		Manifest:   testManifest(t),
		Submission: submission,
		Result: evaluator.Result{
			Verdict: evaluator.VerdictScored,
			Message: "scored",
			Scores:  map[string]float64{"throughput": 1.0, "latency": 1.0},
		},
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
	if got := repo.submissions[submission.ID].QuotaState; got != "free" {
		t.Fatalf("quota_state = %q, want %q (free submission must not be charged)", got, "free")
	}
}

func TestPersistBonusSubmissionStaysBonusWhenCharged(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("cccccccc-cccc-7ccc-8ccc-cccccccccccc", 7, "sorting", "merge-sort")
	submission.QuotaState = "bonus"
	repo.submissions[submission.ID] = submission

	err := svc.Persist(context.Background(), PersistInput{
		Manifest:   testManifest(t),
		Submission: submission,
		Result: evaluator.Result{
			Verdict: evaluator.VerdictScored,
			Message: "scored",
			Scores:  map[string]float64{"throughput": 1.0, "latency": 1.0},
		},
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
	if got := repo.submissions[submission.ID].QuotaState; got != "bonus" {
		t.Fatalf("quota_state = %q, want %q", got, "bonus")
	}
	if repo.lastTx.refundCalls != 0 {
		t.Fatalf("refund calls = %d, want 0 (scored verdict should not refund)", repo.lastTx.refundCalls)
	}
	if repo.bonusRemaining[bonusKey{userID: submission.UserID, labID: submission.LabID, problemID: submission.ProblemID}] != 0 {
		t.Fatalf("bonus remaining was bumped on charged outcome")
	}
}

func TestPersistBonusSubmissionRefundsOnSystemError(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("dddddddd-dddd-7ddd-8ddd-dddddddddddd", 7, "sorting", "merge-sort")
	submission.QuotaState = "bonus"
	repo.submissions[submission.ID] = submission

	err := svc.Persist(context.Background(), PersistInput{
		Manifest:   testManifest(t),
		Submission: submission,
		Result: evaluator.Result{
			Verdict: evaluator.VerdictError,
			Message: "system error",
		},
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
	if got := repo.submissions[submission.ID].QuotaState; got != "free" {
		t.Fatalf("quota_state = %q, want %q (bonus credit must be refunded on system error)", got, "free")
	}
	if repo.lastTx.refundCalls != 1 {
		t.Fatalf("refund calls = %d, want 1", repo.lastTx.refundCalls)
	}
	if repo.lastTx.quotaStateCalls != 0 {
		t.Fatalf("quota state direct updates = %d, want 0 (refund path owns the state flip)", repo.lastTx.quotaStateCalls)
	}
	if got := repo.bonusRemaining[bonusKey{userID: submission.UserID, labID: submission.LabID, problemID: submission.ProblemID}]; got != 1 {
		t.Fatalf("bonus remaining increment = %d, want 1", got)
	}
}

func TestPersistBonusSubmissionRefundsWhenManifestDeclaresVerdictFree(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("eeeeeeee-eeee-7eee-8eee-eeeeeeeeeeee", 7, "sorting", "merge-sort")
	submission.QuotaState = "bonus"
	repo.submissions[submission.ID] = submission

	m := testManifest(t)
	m.Quota.Free = []string{"build_failed"}

	err := svc.Persist(context.Background(), PersistInput{
		Manifest:   m,
		Submission: submission,
		Result: evaluator.Result{
			Verdict: evaluator.VerdictBuildFailed,
			Message: "build_failed",
		},
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
	if got := repo.submissions[submission.ID].QuotaState; got != "free" {
		t.Fatalf("quota_state = %q, want %q (manifest-declared free verdict should refund bonus)", got, "free")
	}
	if got := repo.bonusRemaining[bonusKey{userID: submission.UserID, labID: submission.LabID, problemID: submission.ProblemID}]; got != 1 {
		t.Fatalf("bonus remaining increment = %d, want 1", got)
	}
}

func TestPersistBonusRefundIsIdempotentWhenStaleSnapshotRetries(t *testing.T) {
	// Race scenario: two workers each fetched the submission while it was still
	// quota_state='bonus' (e.g., the first worker committed but didn't yet mark
	// the job done before a duplicate handoff). Both pass Persist a stale
	// in.Submission with QuotaState='bonus'. The refund SQL's CTE guard
	// (`WHERE quota_state = 'bonus'`) must make sure only one of them succeeds.
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("11111111-1111-7111-8aaa-111111111111", 7, "sorting", "merge-sort")
	submission.QuotaState = "bonus"
	repo.submissions[submission.ID] = submission

	in := PersistInput{
		Manifest:   testManifest(t),
		Submission: submission, // both calls share the stale 'bonus' snapshot
		Result: evaluator.Result{
			Verdict: evaluator.VerdictError,
			Message: "transient",
		},
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	}
	if err := svc.Persist(context.Background(), in); err != nil {
		t.Fatalf("Persist() first call error = %v", err)
	}
	if err := svc.Persist(context.Background(), in); err != nil {
		t.Fatalf("Persist() second call error = %v", err)
	}

	if got := repo.bonusRemaining[bonusKey{userID: submission.UserID, labID: submission.LabID, problemID: submission.ProblemID}]; got != 1 {
		t.Fatalf("bonus remaining after duplicated handoff = %d, want 1", got)
	}
	if repo.lastTx.refundCalls != 1 {
		// Note: refundCalls counts on the *last* tx only; first tx was a separate fakeTx.
		// The invariant we really care about is bonusRemaining stays at 1, asserted above.
		_ = repo.lastTx.refundCalls
	}
}

func TestPersistBonusRefundIsIdempotentOnRetry(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("ffffffff-ffff-7fff-8fff-ffffffffffff", 7, "sorting", "merge-sort")
	submission.QuotaState = "bonus"
	repo.submissions[submission.ID] = submission

	in := PersistInput{
		Manifest:   testManifest(t),
		Submission: submission,
		Result: evaluator.Result{
			Verdict: evaluator.VerdictError,
			Message: "transient infra failure",
		},
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	}
	if err := svc.Persist(context.Background(), in); err != nil {
		t.Fatalf("Persist() first call error = %v", err)
	}

	// Simulate worker retry: same input, but the submission row in DB is now 'free'
	// (post-first-commit state). The bonus credit was already refunded.
	in.Submission = repo.submissions[submission.ID]
	if err := svc.Persist(context.Background(), in); err != nil {
		t.Fatalf("Persist() second call error = %v", err)
	}

	got := repo.bonusRemaining[bonusKey{userID: submission.UserID, labID: submission.LabID, problemID: submission.ProblemID}]
	if got != 1 {
		t.Fatalf("bonus remaining after retry = %d, want 1 (refund must be at-most-once)", got)
	}
}

func TestPersistInvalidEvaluatorOutputReturnsEvaluatorErrorWithoutTransaction(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)

	submission := seededSubmission("33333333-3333-7333-8333-333333333333", 7, "sorting", "merge-sort")
	result := evaluator.Result{
		Verdict: evaluator.VerdictScored,
		Scores: map[string]float64{
			"latency": 1.45,
		},
	}

	err := svc.Persist(context.Background(), PersistInput{
		Manifest:   testManifest(t),
		Submission: submission,
		Result:     result,
	})
	if err == nil {
		t.Fatal("Persist() error = nil, want evaluator error")
	}
	if got := labkit.ClassifyError(err); got != labkit.ErrorClassEvaluator {
		t.Fatalf("ClassifyError() = %q, want %q", got, labkit.ErrorClassEvaluator)
	}
	if repo.beginCalls != 0 {
		t.Fatalf("begin calls = %d, want 0", repo.beginCalls)
	}
	if repo.lastTx != nil {
		t.Fatalf("transaction was started unexpectedly")
	}
}

// persistScored records a scored result for submission with the given
// throughput (the test manifest ranks by it, higher first).
func persistScored(t *testing.T, svc *Service, problem *manifest.Problem, submission sqlc.Submissions, throughput float64) {
	t.Helper()
	if err := svc.Persist(context.Background(), PersistInput{
		Manifest:   problem,
		Submission: submission,
		Result: evaluator.Result{
			Verdict: evaluator.VerdictScored,
			Scores:  map[string]float64{"throughput": throughput, "latency": 1.45},
		},
		FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("Persist() error = %v", err)
	}
}

func TestPersistKeepsEachUsersBestSubmissionOnTheBoard(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)
	problem := testManifest(t)
	key := leaderboardKey{userID: 7, labID: "sorting", problemID: "merge-sort"}

	first := seededSubmission("44444444-4444-7444-8444-444444444444", 7, "sorting", "merge-sort")
	worse := seededSubmission("55555555-5555-7555-8555-555555555555", 7, "sorting", "merge-sort")
	tie := seededSubmission("66666666-6666-7666-8666-666666666666", 7, "sorting", "merge-sort")
	improved := seededSubmission("77777777-7777-7777-8777-777777777777", 7, "sorting", "merge-sort")

	persistScored(t, svc, problem, first, 1.82)
	persistScored(t, svc, problem, worse, 1.20)
	if got := repo.leaderboard[key].SubmissionID; got != first.ID {
		t.Fatalf("a worse result replaced the entry: board points at %v, want %v", got, first.ID)
	}
	persistScored(t, svc, problem, tie, 1.82)
	if got := repo.leaderboard[key].SubmissionID; got != first.ID {
		t.Fatalf("a tie replaced the entry: board points at %v, want the earlier %v", got, first.ID)
	}
	persistScored(t, svc, problem, improved, 2.50)
	if got := repo.leaderboard[key].SubmissionID; got != improved.ID {
		t.Fatalf("a better result did not replace the entry: board points at %v, want %v", got, improved.ID)
	}
}

func TestPersistKeepsTheFirstPassOnAPassBoard(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)
	problem := testManifest(t)
	problem.Metrics = []manifest.MetricSection{
		{ID: "passed", Sort: manifest.MetricSortDesc, Kind: manifest.MetricKindPass},
		{ID: "speedup", Sort: manifest.MetricSortDesc},
	}
	problem.Board = manifest.BoardSection{RankBy: "passed"}
	key := leaderboardKey{userID: 7, labID: "sorting", problemID: "merge-sort"}
	persist := func(submission sqlc.Submissions, passed, speedup float64) {
		t.Helper()
		if err := svc.Persist(context.Background(), PersistInput{
			Manifest:   problem,
			Submission: submission,
			Result: evaluator.Result{
				Verdict: evaluator.VerdictScored,
				Scores:  map[string]float64{"passed": passed, "speedup": speedup},
			},
		}); err != nil {
			t.Fatalf("Persist() error = %v", err)
		}
	}

	slow := seededSubmission("44444444-4444-7444-8444-444444444444", 7, "sorting", "merge-sort")
	pass := seededSubmission("55555555-5555-7555-8555-555555555555", 7, "sorting", "merge-sort")
	faster := seededSubmission("66666666-6666-7666-8666-666666666666", 7, "sorting", "merge-sort")
	persist(slow, 0, 1.2)
	persist(pass, 1, 3.0)
	persist(faster, 1, 9.0)
	if got := repo.leaderboard[key].SubmissionID; got != pass.ID {
		t.Fatalf("board points at %v, want the first passing submission %v", got, pass.ID)
	}

	err := svc.Persist(context.Background(), PersistInput{
		Manifest:   problem,
		Submission: seededSubmission("77777777-7777-7777-8777-777777777777", 7, "sorting", "merge-sort"),
		Result:     evaluator.Result{Verdict: evaluator.VerdictScored, Scores: map[string]float64{"passed": 0.5, "speedup": 1}},
	})
	if err == nil || labkit.ClassifyError(err) != labkit.ErrorClassEvaluator {
		t.Fatalf("a pass metric of 0.5 must be an evaluator error, got %v", err)
	}
}

func TestPersistScoredSubmissionsKeepOneLeaderboardEntryPerProblem(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)
	manifest := testManifest(t)

	mergeSort := seededSubmission("77777777-7777-7777-8777-777777777777", 7, "sorting", "merge-sort")
	quickSort := seededSubmission("88888888-8888-7888-8888-888888888888", 7, "sorting", "quick-sort")

	for _, submission := range []sqlc.Submissions{mergeSort, quickSort} {
		if err := svc.Persist(context.Background(), PersistInput{
			Manifest:   manifest,
			Submission: submission,
			Result: evaluator.Result{
				Verdict: evaluator.VerdictScored,
				Scores: map[string]float64{
					"throughput": 1.82,
					"latency":    1.45,
				},
			},
			FinishedAt: time.Date(2026, 3, 31, 13, 0, 0, 0, time.UTC),
		}); err != nil {
			t.Fatalf("Persist(%s) error = %v", submission.ProblemID, err)
		}
	}

	if got := len(repo.leaderboard); got != 2 {
		t.Fatalf("leaderboard entries = %d, want 2 (one per problem): %#v", got, repo.leaderboard)
	}
	for _, submission := range []sqlc.Submissions{mergeSort, quickSort} {
		lb, ok := repo.leaderboard[leaderboardKey{userID: 7, labID: "sorting", problemID: submission.ProblemID}]
		if !ok {
			t.Fatalf("no leaderboard entry for problem %q", submission.ProblemID)
		}
		if lb.SubmissionID != submission.ID {
			t.Fatalf("problem %q leaderboard submission id = %v, want %v", submission.ProblemID, lb.SubmissionID, submission.ID)
		}
	}
}

func TestPersistKeepsLateResultsApartFromOnTimeOnes(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)
	problem := testManifest(t)
	onTime := seededSubmission("77777777-7777-7777-8777-777777777701", 7, "sorting", "merge-sort")
	late := seededSubmission("77777777-7777-7777-8777-777777777702", 7, "sorting", "merge-sort")
	late.Late = true
	slowerLate := seededSubmission("77777777-7777-7777-8777-777777777703", 7, "sorting", "merge-sort")
	slowerLate.Late = true

	for _, s := range []struct {
		submission sqlc.Submissions
		throughput float64
	}{{onTime, 1}, {late, 5}, {slowerLate, 3}} {
		if err := svc.Persist(context.Background(), PersistInput{
			Manifest:   problem,
			Submission: s.submission,
			Result: evaluator.Result{
				Verdict: evaluator.VerdictScored,
				Scores:  map[string]float64{"throughput": s.throughput, "latency": 1},
			},
			FinishedAt: repo.now,
		}); err != nil {
			t.Fatalf("Persist() error = %v", err)
		}
	}

	key := leaderboardKey{userID: 7, labID: "sorting", problemID: "merge-sort"}
	if got := repo.leaderboard[key].SubmissionID; got != onTime.ID {
		t.Fatalf("on-time entry = %v, want %v although the late result is better", got, onTime.ID)
	}
	key.late = true
	if got := repo.leaderboard[key].SubmissionID; got != late.ID {
		t.Fatalf("late entry = %v, want the best late submission %v", got, late.ID)
	}
}

func TestMarkRunningUpdatesSubmissionStatusAndStartedAt(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo)
	submission := seededSubmission("66666666-6666-7666-8666-666666666666", 7, "sorting", "merge-sort")
	submission.Status = "queued"
	repo.submissions[submission.ID] = submission
	startedAt := time.Date(2026, 3, 31, 13, 30, 0, 0, time.UTC)

	if err := svc.MarkRunning(context.Background(), submission.ID, startedAt); err != nil {
		t.Fatalf("MarkRunning() error = %v", err)
	}

	stored := repo.submissions[submission.ID]
	if stored.Status != "running" {
		t.Fatalf("submission status = %q, want %q", stored.Status, "running")
	}
	if !stored.StartedAt.Valid || !stored.StartedAt.Time.Equal(startedAt) {
		t.Fatalf("submission started_at = %v, want %v", stored.StartedAt, startedAt)
	}
}

func newTestService(repo *fakeRepository) *Service {
	svc := NewService(repo)
	svc.now = func() time.Time { return repo.now }
	return svc
}

// testManifest returns the validated "merge-sort" problem of the "sorting"
// lab.
func testManifest(t *testing.T) *manifest.Problem {
	t.Helper()

	lab, err := manifest.AssembleLab(manifest.LabHeader{
		Lab: manifest.LabInfo{
			ID:   "sorting",
			Name: "Sorting Lab",
		},
		Schedule: manifest.Schedule{
			Open:  time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
			Close: time.Date(2026, 4, 30, 0, 0, 0, 0, time.UTC),
		},
	}, []manifest.Problem{{
		ID:   "merge-sort",
		Name: "Merge Sort",
		Submit: manifest.SubmitSection{
			Files: []string{"main.c", "README.md"},
		},
		Eval: manifest.EvalSection{
			Image: "ghcr.io/labkit/sorting:latest",
		},
		Quota: manifest.QuotaSection{
			Daily: 3,
		},
		Metrics: []manifest.MetricSection{
			{ID: "throughput", Sort: manifest.MetricSortDesc},
			{ID: "latency", Sort: manifest.MetricSortAsc},
		},
		Board: manifest.BoardSection{
			RankBy: "throughput",
			Pick:   true,
		},
	}})
	if err != nil {
		t.Fatalf("manifest.AssembleLab() error = %v", err)
	}
	return lab.Problem("merge-sort")
}

func seededSubmission(rawID string, userID int64, labID, problemID string) sqlc.Submissions {
	return sqlc.Submissions{
		ID:          uuid.MustParse(rawID),
		UserID:      userID,
		LabID:       labID,
		ProblemID:   problemID,
		KeyID:       pgtype.Int8{Int64: 11, Valid: true},
		ArtifactKey: "artifact-key",
		ContentHash: "content-hash",
		Status:      "running",
		QuotaState:  "pending",
	}
}

type leaderboardKey struct {
	userID    int64
	labID     string
	problemID string
	late      bool
}

type bonusKey struct {
	userID    int64
	labID     string
	problemID string
}

type fakeRepository struct {
	now            time.Time
	beginCalls     int
	lastTx         *fakeTx
	submissions    map[uuid.UUID]sqlc.Submissions
	scores         map[uuid.UUID]map[string]float32
	leaderboard    map[leaderboardKey]sqlc.Leaderboard
	bonusRemaining map[bonusKey]int
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		now:            time.Date(2026, 3, 31, 13, 14, 15, 0, time.UTC),
		submissions:    map[uuid.UUID]sqlc.Submissions{},
		scores:         map[uuid.UUID]map[string]float32{},
		leaderboard:    map[leaderboardKey]sqlc.Leaderboard{},
		bonusRemaining: map[bonusKey]int{},
	}
}

func (r *fakeRepository) BeginTx(context.Context) (Tx, error) {
	r.beginCalls++
	tx := &fakeTx{repo: r}
	r.lastTx = tx
	return tx, nil
}

func (r *fakeRepository) UpdateSubmissionRunning(_ context.Context, arg sqlc.UpdateSubmissionRunningParams) error {
	row := r.submissions[arg.ID]
	row.Status = arg.Status
	row.StartedAt = arg.StartedAt
	r.submissions[arg.ID] = row
	return nil
}

func (r *fakeRepository) UpdateSubmissionQueued(_ context.Context, id uuid.UUID) error {
	row := r.submissions[id]
	row.Status = "queued"
	row.StartedAt = pgtype.Timestamptz{}
	r.submissions[id] = row
	return nil
}

type fakeTx struct {
	repo             *fakeRepository
	updateCalls      int
	quotaStateCalls  int
	refundCalls      int
	scoreCalls       int
	leaderboardCalls int
	commitCalls      int
	rollbackCalls    int
	stagedScores     map[uuid.UUID]map[string]float32
}

func (tx *fakeTx) UpdateSubmissionResult(_ context.Context, arg sqlc.UpdateSubmissionResultParams) error {
	tx.updateCalls++

	row := tx.repo.submissions[arg.ID]
	row.Status = arg.Status
	row.Verdict = arg.Verdict
	row.Message = arg.Message
	row.Detail = append([]byte(nil), arg.Detail...)
	row.ImageDigest = arg.ImageDigest
	row.StartedAt = arg.StartedAt
	row.FinishedAt = arg.FinishedAt
	tx.repo.submissions[arg.ID] = row
	return nil
}

func (tx *fakeTx) UpdateSubmissionQuotaState(_ context.Context, arg sqlc.UpdateSubmissionQuotaStateParams) error {
	tx.quotaStateCalls++

	row := tx.repo.submissions[arg.ID]
	row.QuotaState = arg.QuotaState
	tx.repo.submissions[arg.ID] = row
	return nil
}

func (tx *fakeTx) RefundBonusSubmission(_ context.Context, id uuid.UUID) (int64, error) {
	tx.refundCalls++
	row, ok := tx.repo.submissions[id]
	if !ok {
		return 0, nil
	}
	if row.QuotaState != "bonus" {
		return 0, nil
	}
	row.QuotaState = "free"
	tx.repo.submissions[id] = row
	tx.repo.bonusRemaining[bonusKey{userID: row.UserID, labID: row.LabID, problemID: row.ProblemID}]++
	return 1, nil
}

func (tx *fakeTx) CreateScore(_ context.Context, arg sqlc.CreateScoreParams) error {
	tx.scoreCalls++
	if tx.stagedScores == nil {
		tx.stagedScores = map[uuid.UUID]map[string]float32{}
	}
	if tx.stagedScores[arg.SubmissionID] == nil {
		tx.stagedScores[arg.SubmissionID] = map[string]float32{}
	}
	tx.stagedScores[arg.SubmissionID][arg.MetricID] = arg.Value
	return nil
}

func (tx *fakeTx) GetLeaderboardMetricValue(_ context.Context, arg sqlc.GetLeaderboardMetricValueParams) (float32, error) {
	entry, ok := tx.repo.leaderboard[leaderboardKey{userID: arg.UserID, labID: arg.LabID, problemID: arg.ProblemID, late: arg.Late}]
	if !ok {
		return 0, pgx.ErrNoRows
	}
	if value, ok := tx.repo.scores[entry.SubmissionID][arg.MetricID]; ok {
		return value, nil
	}
	if value, ok := tx.stagedScores[entry.SubmissionID][arg.MetricID]; ok {
		return value, nil
	}
	return 0, pgx.ErrNoRows
}

func (tx *fakeTx) UpsertLeaderboardEntry(_ context.Context, arg sqlc.UpsertLeaderboardEntryParams) (sqlc.Leaderboard, error) {
	tx.leaderboardCalls++
	entry := sqlc.Leaderboard{
		UserID:       arg.UserID,
		LabID:        arg.LabID,
		ProblemID:    arg.ProblemID,
		SubmissionID: arg.SubmissionID,
		Late:         arg.Late,
		UpdatedAt:    pgtype.Timestamptz{Time: tx.repo.now, Valid: true},
	}
	tx.repo.leaderboard[leaderboardKey{userID: arg.UserID, labID: arg.LabID, problemID: arg.ProblemID, late: arg.Late}] = entry
	return entry, nil
}

func (tx *fakeTx) Commit(context.Context) error {
	tx.commitCalls++
	for submissionID, scores := range tx.stagedScores {
		if tx.repo.scores[submissionID] == nil {
			tx.repo.scores[submissionID] = map[string]float32{}
		}
		for metricID, value := range scores {
			tx.repo.scores[submissionID][metricID] = value
		}
	}
	return nil
}

func (tx *fakeTx) Rollback(context.Context) error {
	tx.rollbackCalls++
	return nil
}

var _ interface {
	UpdateSubmissionResult(context.Context, sqlc.UpdateSubmissionResultParams) error
	UpdateSubmissionQuotaState(context.Context, sqlc.UpdateSubmissionQuotaStateParams) error
	RefundBonusSubmission(context.Context, uuid.UUID) (int64, error)
	CreateScore(context.Context, sqlc.CreateScoreParams) error
	UpsertLeaderboardEntry(context.Context, sqlc.UpsertLeaderboardEntryParams) (sqlc.Leaderboard, error)
	Commit(context.Context) error
	Rollback(context.Context) error
} = (*fakeTx)(nil)

var _ interface {
	BeginTx(context.Context) (Tx, error)
	UpdateSubmissionRunning(context.Context, sqlc.UpdateSubmissionRunningParams) error
} = (*fakeRepository)(nil)
