package admin

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"labkit.local/apps/api/internal/service/submissions"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	p1    = submissions.ProblemRef{LabID: "perflab", ProblemID: "p1"}
	p2    = submissions.ProblemRef{LabID: "perflab", ProblemID: "p2"}
	other = submissions.ProblemRef{LabID: "otherlab", ProblemID: "p1"}

	sub1 = uuid.MustParse("11111111-1111-7111-8111-111111111111") // p1, user 7
	sub2 = uuid.MustParse("22222222-2222-7222-8222-222222222222") // p1, user 8
	sub3 = uuid.MustParse("33333333-3333-7333-8333-333333333333") // p2, user 7
	sub4 = uuid.MustParse("44444444-4444-7444-8444-444444444444") // p2, user 9
	sub5 = uuid.MustParse("55555555-5555-7555-8555-555555555555") // otherlab/p1, user 8
)

// handedIn is adminSubmission's submission time as exports show it.
var handedIn = time.Date(2026, 3, 31, 10, 30, 0, 0, time.UTC).In(submissions.DefaultQuotaLocation())

func TestExportRankingUsesLatestLeaderboardState(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.ExportRanking(context.Background(), p1)
	if err != nil {
		t.Fatalf("ExportRanking() error = %v", err)
	}

	wantColumns := []string{"student_id", "rank", "nickname", "track", "late", "submitted_at", "runtime_ms", "latency_ms"}
	if !reflect.DeepEqual(result.Columns, wantColumns) {
		t.Fatalf("columns = %#v, want %#v", result.Columns, wantColumns)
	}
	if got := result.Filename; got != "perflab-p1-ranking.csv" {
		t.Fatalf("filename = %q, want %q", got, "perflab-p1-ranking.csv")
	}
	if result.LabID != "perflab" || result.ProblemID != "p1" {
		t.Fatalf("result ref = %q/%q, want perflab/p1", result.LabID, result.ProblemID)
	}
	want := []ExportRankingRow{
		{StudentID: "20260001", Rank: 1, Nickname: "Ada", Track: "runtime_ms", SubmittedAt: handedIn, Scores: []string{"120", "31"}},
		{StudentID: "20260002", Rank: 2, Nickname: "Bob", Track: "latency_ms", SubmittedAt: handedIn, Scores: []string{"90", "44"}},
	}
	if !reflect.DeepEqual(result.Rows, want) {
		t.Fatalf("rows = %#v, want %#v", result.Rows, want)
	}
}

func TestExportRankingForPickEnabledUsesDeclaredTrackMetric(t *testing.T) {
	repo := newAdminTestRepo(t)
	repo.setLab(t, strings.Replace(perfLabTOML, `id = "latency_ms"
sort = "asc"`, `id = "latency_ms"
sort = "desc"`, 1))
	repo.scores[sub2] = []sqlc.Scores{
		{SubmissionID: sub2, MetricID: "runtime_ms", Value: 90},
		{SubmissionID: sub2, MetricID: "latency_ms", Value: 150},
	}
	svc := NewService(repo)

	result, err := svc.ExportRanking(context.Background(), p1)
	if err != nil {
		t.Fatalf("ExportRanking() error = %v", err)
	}

	if got := result.Rows[0].StudentID; got != "20260002" {
		t.Fatalf("first row student_id = %q, want %q", got, "20260002")
	}
	if got := result.Rows[0].Rank; got != 1 {
		t.Fatalf("first row rank = %d, want 1", got)
	}
	if got := result.Rows[1].StudentID; got != "20260001" {
		t.Fatalf("second row student_id = %q, want %q", got, "20260001")
	}
}

func TestExportRankingOnlyIncludesTheRequestedProblem(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.ExportRanking(context.Background(), p2)
	if err != nil {
		t.Fatalf("ExportRanking() error = %v", err)
	}

	if got := result.Filename; got != "perflab-p2-ranking.csv" {
		t.Fatalf("filename = %q, want %q", got, "perflab-p2-ranking.csv")
	}
	if want := []string{"student_id", "rank", "nickname", "track", "late", "submitted_at", "speedup"}; !reflect.DeepEqual(result.Columns, want) {
		t.Fatalf("columns = %#v, want %#v", result.Columns, want)
	}
	// User 9 has a blank users.nickname; user 8 is only on p1 and otherlab.
	want := []ExportRankingRow{
		{StudentID: "20260009", Rank: 1, Nickname: "匿名", Track: "", SubmittedAt: handedIn, Scores: []string{"3"}},
		{StudentID: "20260001", Rank: 2, Nickname: "Ada", Track: "", SubmittedAt: handedIn, Scores: []string{"2.5"}},
	}
	if !reflect.DeepEqual(result.Rows, want) {
		t.Fatalf("rows = %#v, want %#v", result.Rows, want)
	}
}

func TestReevaluateCreatesFreshJobsForCurrentLeaderboardState(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.Reevaluate(context.Background(), p1)
	if err != nil {
		t.Fatalf("Reevaluate() error = %v", err)
	}

	if result.LabID != "perflab" || result.ProblemID != "p1" {
		t.Fatalf("result ref = %q/%q, want perflab/p1", result.LabID, result.ProblemID)
	}
	if got := result.JobsCreated; got != 2 {
		t.Fatalf("jobs created = %d, want 2", got)
	}
	if repo.tx == nil {
		t.Fatal("transaction was not started")
	}
	if repo.tx.commitCalls != 1 {
		t.Fatalf("commit calls = %d, want 1", repo.tx.commitCalls)
	}
	if repo.tx.rollbackCalls != 0 {
		t.Fatalf("rollback calls = %d, want 0", repo.tx.rollbackCalls)
	}
	if repo.listLeaderboardCalls != 0 {
		t.Fatalf("repository leaderboard calls = %d, want 0 before tx snapshot", repo.listLeaderboardCalls)
	}
	if repo.tx.listLeaderboardCalls != 1 {
		t.Fatalf("tx leaderboard calls = %d, want 1", repo.tx.listLeaderboardCalls)
	}
	if got := len(repo.tx.createdJobs); got != 2 {
		t.Fatalf("created jobs = %d, want 2", got)
	}
	created := repo.tx.createdFreeSubmissions
	if got := len(created); got != 2 {
		t.Fatalf("created submissions = %d, want 2", got)
	}
	if created[0].ArtifactKey != "perflab/p1/7/1111.tar.gz" || created[1].ArtifactKey != "perflab/p1/8/2222.tar.gz" {
		t.Fatalf("artifact keys = %q, %q, want p1's submissions", created[0].ArtifactKey, created[1].ArtifactKey)
	}
	for i, c := range created {
		if c.LabID != "perflab" || c.ProblemID != "p1" {
			t.Fatalf("created[%d] ref = %q/%q, want perflab/p1", i, c.LabID, c.ProblemID)
		}
		if c.Status != "queued" {
			t.Fatalf("created[%d] status = %q, want %q", i, c.Status, "queued")
		}
	}
}

// addLate gives user 7 a late p2 result better than the whole board.
func (r *adminTestRepo) addLate() uuid.UUID {
	id := uuid.MustParse("66666666-6666-7666-8666-666666666666")
	submission := adminSubmission(id, 7, "perflab", "p2", "perflab/p2/7/6666.tar.gz")
	submission.Late = true
	r.submissions[id] = submission
	r.scores[id] = []sqlc.Scores{{SubmissionID: id, MetricID: "speedup", Value: 9}}
	r.leaderboard = append(r.leaderboard, sqlc.Leaderboard{UserID: 7, LabID: "perflab", ProblemID: "p2", SubmissionID: id, Late: true, UpdatedAt: timestamptz("2026-05-02T00:00:00Z")})
	return id
}

func TestExportRankingListsLateResultsAfterTheRanking(t *testing.T) {
	repo := newAdminTestRepo(t)
	repo.addLate()

	result, err := NewService(repo).ExportRanking(context.Background(), p2)
	if err != nil {
		t.Fatalf("ExportRanking() error = %v", err)
	}
	want := []ExportRankingRow{
		{StudentID: "20260009", Rank: 1, Nickname: "匿名", SubmittedAt: handedIn, Scores: []string{"3"}},
		{StudentID: "20260001", Rank: 2, Nickname: "Ada", SubmittedAt: handedIn, Scores: []string{"2.5"}},
		{StudentID: "20260001", Nickname: "Ada", Late: true, SubmittedAt: handedIn, Scores: []string{"9"}},
	}
	if !reflect.DeepEqual(result.Rows, want) {
		t.Fatalf("rows = %#v, want %#v", result.Rows, want)
	}
}

func TestReevaluateKeepsLatenessAndSubmissionTime(t *testing.T) {
	repo := newAdminTestRepo(t)
	repo.addLate()

	if _, err := NewService(repo).Reevaluate(context.Background(), p2); err != nil {
		t.Fatalf("Reevaluate() error = %v", err)
	}
	late := 0
	for _, c := range repo.tx.createdFreeSubmissions {
		if !c.SubmittedAt.Time.Equal(handedIn) {
			t.Fatalf("%s submitted at %v, want the original %v", c.ArtifactKey, c.SubmittedAt.Time, handedIn)
		}
		if c.Late {
			late++
			if c.ArtifactKey != "perflab/p2/7/6666.tar.gz" {
				t.Fatalf("%s re-evaluated as late, want on time", c.ArtifactKey)
			}
		}
	}
	if len(repo.tx.createdFreeSubmissions) != 3 || late != 1 {
		t.Fatalf("created %d submissions, %d late, want 3 and 1", len(repo.tx.createdFreeSubmissions), late)
	}
}

func TestReevaluateOnlyTouchesTheRequestedProblem(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.Reevaluate(context.Background(), p2)
	if err != nil {
		t.Fatalf("Reevaluate() error = %v", err)
	}
	if result.ProblemID != "p2" || result.JobsCreated != 2 {
		t.Fatalf("result = %+v, want 2 jobs on p2", result)
	}
	if want := []submissions.ProblemRef{p2}; !reflect.DeepEqual(repo.tx.leaderboardRefs, want) {
		t.Fatalf("tx leaderboard refs = %v, want %v", repo.tx.leaderboardRefs, want)
	}
	for i, c := range repo.tx.createdFreeSubmissions {
		if c.LabID != "perflab" || c.ProblemID != "p2" {
			t.Fatalf("created[%d] ref = %q/%q, want perflab/p2", i, c.LabID, c.ProblemID)
		}
	}
	if got := repo.tx.createdFreeSubmissions[1].UserID; got != 9 {
		t.Fatalf("created[1] user = %d, want 9", got)
	}
}

func TestReevaluateSubmissionsHaveFreeQuotaState(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	_, err := svc.Reevaluate(context.Background(), p1)
	if err != nil {
		t.Fatalf("Reevaluate() error = %v", err)
	}
	if len(repo.tx.createdFreeSubmissions) != 2 {
		t.Fatalf("created free submissions = %d, want 2", len(repo.tx.createdFreeSubmissions))
	}
	if len(repo.tx.createdSubmissions) != 0 {
		t.Fatalf("charged submissions = %d, want 0 (reeval must not use charged quota)", len(repo.tx.createdSubmissions))
	}
}

// A stored manifest that no longer decodes now fails the operation instead of
// being skipped: the problem must be resolved before anything is touched.
func TestReevaluateRejectsMalformedManifest(t *testing.T) {
	repo := newAdminTestRepo(t)
	lab := repo.labs["perflab"]
	lab.Manifest = json.RawMessage(`{"broken":`)
	repo.labs["perflab"] = lab
	svc := NewService(repo)

	if _, err := svc.Reevaluate(context.Background(), p1); err == nil {
		t.Fatal("Reevaluate() error = nil, want manifest decode error")
	}
	if repo.tx != nil {
		t.Fatal("transaction started despite malformed manifest")
	}
}

func TestQueueStatusReturnsRecentJobs(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.QueueStatus(context.Background(), p1)
	if err != nil {
		t.Fatalf("QueueStatus() error = %v", err)
	}

	if result.LabID != "perflab" || result.ProblemID != "p1" {
		t.Fatalf("result ref = %q/%q, want perflab/p1", result.LabID, result.ProblemID)
	}
	if len(result.Jobs) != 2 {
		t.Fatalf("len(jobs) = %d, want 2", len(result.Jobs))
	}
	if got := result.Jobs[0].Status; got != "running" {
		t.Fatalf("first job status = %q, want %q", got, "running")
	}
	if got := result.Jobs[1].Status; got != "queued" {
		t.Fatalf("second job status = %q, want %q", got, "queued")
	}
	if want := []submissions.ProblemRef{p1}; !reflect.DeepEqual(repo.queueRefs, want) {
		t.Fatalf("queue refs = %v, want %v", repo.queueRefs, want)
	}
	if repo.queueLimit != recentQueueLimit {
		t.Fatalf("queue limit = %d, want %d", repo.queueLimit, recentQueueLimit)
	}
}

func TestQueueStatusOnlyListsTheRequestedProblem(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.QueueStatus(context.Background(), p2)
	if err != nil {
		t.Fatalf("QueueStatus() error = %v", err)
	}
	if len(result.Jobs) != 1 || result.Jobs[0].ID != "dddddddd-dddd-7ddd-8ddd-dddddddddddd" {
		t.Fatalf("jobs = %#v, want only p2's job", result.Jobs)
	}
}

func TestQueueStatusOrdersByRecentActivity(t *testing.T) {
	repo := newAdminTestRepo(t)
	repo.queueJobs = []sqlc.ListRecentEvaluationJobsByProblemRow{
		{
			ID:           uuid.MustParse("bbbbbbbb-bbbb-7bbb-8bbb-bbbbbbbbbbbb"),
			SubmissionID: sub2,
			UserID:       8,
			LabID:        "perflab",
			ProblemID:    "p1",
			Status:       "queued",
			Attempts:     1,
			AvailableAt:  timestamptz("2026-03-31T12:10:00Z"),
			CreatedAt:    timestamptz("2026-03-31T12:00:00Z"),
			UpdatedAt:    timestamptz("2026-03-31T12:30:00Z"),
		},
		{
			ID:           uuid.MustParse("aaaaaaaa-aaaa-7aaa-8aaa-aaaaaaaaaaaa"),
			SubmissionID: sub1,
			UserID:       7,
			LabID:        "perflab",
			ProblemID:    "p1",
			Status:       "running",
			Attempts:     1,
			AvailableAt:  timestamptz("2026-03-31T12:00:00Z"),
			StartedAt:    timestamptz("2026-03-31T12:01:00Z"),
			CreatedAt:    timestamptz("2026-03-31T12:00:00Z"),
			UpdatedAt:    timestamptz("2026-03-31T12:05:00Z"),
		},
	}
	svc := NewService(repo)

	result, err := svc.QueueStatus(context.Background(), p1)
	if err != nil {
		t.Fatalf("QueueStatus() error = %v", err)
	}

	if got := result.Jobs[0].ID; got != "bbbbbbbb-bbbb-7bbb-8bbb-bbbbbbbbbbbb" {
		t.Fatalf("first job id = %q, want %q", got, "bbbbbbbb-bbbb-7bbb-8bbb-bbbbbbbbbbbb")
	}
	if got := result.Jobs[1].ID; got != "aaaaaaaa-aaaa-7aaa-8aaa-aaaaaaaaaaaa" {
		t.Fatalf("second job id = %q, want %q", got, "aaaaaaaa-aaaa-7aaa-8aaa-aaaaaaaaaaaa")
	}
}

func TestQueueStatusRejectsMalformedManifest(t *testing.T) {
	repo := newAdminTestRepo(t)
	lab := repo.labs["perflab"]
	lab.Manifest = json.RawMessage(`{"broken":`)
	repo.labs["perflab"] = lab
	svc := NewService(repo)

	if _, err := svc.QueueStatus(context.Background(), p1); err == nil {
		t.Fatal("QueueStatus() error = nil, want manifest decode error")
	}
	if len(repo.queueRefs) != 0 {
		t.Fatalf("queue refs = %v, want none for malformed manifest", repo.queueRefs)
	}
}

func TestResetQuotaMarksChargingSubmissionsAsAdminReset(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.ResetQuota(context.Background(), p2)
	if err != nil {
		t.Fatalf("ResetQuota() error = %v", err)
	}
	if result.RowsAffected != 6 {
		t.Fatalf("RowsAffected = %d, want 6 (p2's charged rows)", result.RowsAffected)
	}
	if want := []submissions.ProblemRef{p2}; !reflect.DeepEqual(repo.resetQuotaRefs, want) {
		t.Fatalf("AdminResetProblemQuotaToday refs = %v, want %v", repo.resetQuotaRefs, want)
	}
}

func TestAdjustBonusQuotaReportsAffectedAndParticipants(t *testing.T) {
	repo := newAdminTestRepo(t)
	repo.bonusAffected = 40
	svc := NewService(repo)

	result, err := svc.AdjustBonusQuota(context.Background(), p1, 5, false)
	if err != nil {
		t.Fatalf("AdjustBonusQuota() error = %v", err)
	}
	if result.UsersAffected != 40 {
		t.Fatalf("UsersAffected = %d, want 40", result.UsersAffected)
	}
	if result.ProblemParticipants != 42 {
		t.Fatalf("ProblemParticipants = %d, want 42 (p1's participants)", result.ProblemParticipants)
	}
	if result.Delta != 5 || result.LabID != "perflab" || result.ProblemID != "p1" {
		t.Fatalf("result = %+v, want delta=5 on perflab/p1", result)
	}
	if want := []bonusCall{{ref: p1, delta: 5}}; !reflect.DeepEqual(repo.bonusCalls, want) {
		t.Fatalf("bonus calls = %+v, want %+v", repo.bonusCalls, want)
	}
	if want := []submissions.ProblemRef{p1}; !reflect.DeepEqual(repo.participantRefs, want) {
		t.Fatalf("participant refs = %v, want %v", repo.participantRefs, want)
	}
}

func TestAdjustBonusQuotaDryRunDoesNotWrite(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	result, err := svc.AdjustBonusQuota(context.Background(), p2, 2, true)
	if err != nil {
		t.Fatalf("AdjustBonusQuota() error = %v", err)
	}
	if !result.DryRun || result.UsersAffected != 3 || result.ProblemParticipants != 3 {
		t.Fatalf("result = %+v, want dry run reporting p2's 3 participants", result)
	}
	if len(repo.bonusCalls) != 0 {
		t.Fatalf("bonus calls = %+v, want none on dry run", repo.bonusCalls)
	}
}

func TestAdjustBonusQuotaRejectsZeroDelta(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	_, err := svc.AdjustBonusQuota(context.Background(), p1, 0, false)
	if err == nil {
		t.Fatal("AdjustBonusQuota() error = nil, want non-zero delta error")
	}
}

func TestAdjustBonusQuotaReturnsErrLabNotFound(t *testing.T) {
	repo := newAdminTestRepo(t)
	svc := NewService(repo)

	_, err := svc.AdjustBonusQuota(context.Background(), submissions.ProblemRef{LabID: "missing", ProblemID: "p1"}, 1, false)
	if !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("AdjustBonusQuota() error = %v, want ErrLabNotFound", err)
	}
}

func TestResetBonusQuotaZerosOutProblem(t *testing.T) {
	repo := newAdminTestRepo(t)
	repo.bonusAffected = 7
	svc := NewService(repo)

	result, err := svc.ResetBonusQuota(context.Background(), p2, false)
	if err != nil {
		t.Fatalf("ResetBonusQuota() error = %v", err)
	}
	if !result.Reset || result.UsersAffected != 7 || result.ProblemID != "p2" {
		t.Fatalf("ResetBonusQuota result = %+v, want reset=true affected=7 on p2", result)
	}
	if want := []bonusCall{{ref: p2, reset: true}}; !reflect.DeepEqual(repo.bonusCalls, want) {
		t.Fatalf("bonus calls = %+v, want %+v", repo.bonusCalls, want)
	}
}

func TestOperationsRejectUnknownProblemWithoutTouchingData(t *testing.T) {
	ctx := context.Background()
	unknown := []submissions.ProblemRef{
		{LabID: "perflab", ProblemID: "p9"},
		{LabID: "perflab", ProblemID: "perflab"}, // the lab id is not a problem id
		{LabID: "otherlab", ProblemID: "p2"},     // p2 exists, but in another lab
	}
	ops := map[string]func(*Service, submissions.ProblemRef) error{
		"ExportRanking": func(s *Service, r submissions.ProblemRef) error { _, err := s.ExportRanking(ctx, r); return err },
		"Reevaluate":    func(s *Service, r submissions.ProblemRef) error { _, err := s.Reevaluate(ctx, r); return err },
		"QueueStatus":   func(s *Service, r submissions.ProblemRef) error { _, err := s.QueueStatus(ctx, r); return err },
		"ResetQuota":    func(s *Service, r submissions.ProblemRef) error { _, err := s.ResetQuota(ctx, r); return err },
		"AdjustBonusQuota": func(s *Service, r submissions.ProblemRef) error {
			_, err := s.AdjustBonusQuota(ctx, r, 1, false)
			return err
		},
		"ResetBonusQuota": func(s *Service, r submissions.ProblemRef) error {
			_, err := s.ResetBonusQuota(ctx, r, false)
			return err
		},
	}
	for name, op := range ops {
		for _, r := range unknown {
			repo := newAdminTestRepo(t)
			if err := op(NewService(repo), r); !errors.Is(err, ErrProblemNotFound) {
				t.Fatalf("%s(%v) error = %v, want ErrProblemNotFound", name, r, err)
			}
			if repo.tx != nil || repo.listLeaderboardCalls != 0 || len(repo.queueRefs) != 0 ||
				len(repo.resetQuotaRefs) != 0 || len(repo.participantRefs) != 0 || len(repo.bonusCalls) != 0 {
				t.Fatalf("%s(%v) touched data for an unknown problem: %+v", name, r, repo)
			}
		}
	}
}

const perfLabTOML = `
[lab]
id = "perflab"
name = "Perf Lab"

[schedule]
visible = 2026-03-30T00:00:00Z
open = 2026-03-31T00:00:00Z
close = 2026-04-30T00:00:00Z

[[problem]]
id = "p1"
name = "Sorting"
[problem.submit]
files = ["main.c"]
[problem.eval]
image = "ghcr.io/labkit/p1:1"
[problem.quota]
daily = 3
free = ["build_failed"]
[[problem.metric]]
id = "runtime_ms"
sort = "desc"
[[problem.metric]]
id = "latency_ms"
sort = "asc"
[problem.board]
rank_by = "runtime_ms"
pick = true

[[problem]]
id = "p2"
name = "Range Query"
[problem.submit]
files = ["query.c"]
[problem.eval]
image = "ghcr.io/labkit/p2:1"
[problem.quota]
daily = 5
[[problem.metric]]
id = "speedup"
sort = "desc"
`

const otherLabTOML = `
[lab]
id = "otherlab"
name = "Other Lab"

[schedule]
visible = 2026-03-30T00:00:00Z
open = 2026-03-31T00:00:00Z
close = 2026-04-30T00:00:00Z

[[problem]]
id = "p1"
name = "Same Problem Id"
[problem.submit]
files = ["main.c"]
[problem.eval]
image = "ghcr.io/labkit/other:1"
[problem.quota]
daily = 3
[[problem.metric]]
id = "runtime_ms"
sort = "desc"
[[problem.metric]]
id = "latency_ms"
sort = "asc"
[problem.board]
rank_by = "runtime_ms"
pick = true
`

type bonusCall struct {
	ref   submissions.ProblemRef
	delta int
	reset bool
}

type adminTestRepo struct {
	labs                 map[string]sqlc.Labs
	problems             map[string][]sqlc.Problems
	leaderboard          []sqlc.Leaderboard
	submissions          map[uuid.UUID]sqlc.Submissions
	scores               map[uuid.UUID][]sqlc.Scores
	profiles             []sqlc.ProblemProfiles
	users                map[int64]sqlc.Users
	queueJobs            []sqlc.ListRecentEvaluationJobsByProblemRow
	participants         map[submissions.ProblemRef]int64
	chargedToday         map[submissions.ProblemRef]int64
	bonusAffected        int64
	tx                   *adminTestTx
	listLeaderboardCalls int
	queueRefs            []submissions.ProblemRef
	queueLimit           int32
	resetQuotaRefs       []submissions.ProblemRef
	participantRefs      []submissions.ProblemRef
	bonusCalls           []bonusCall
}

func newAdminTestRepo(t *testing.T) *adminTestRepo {
	t.Helper()

	r := &adminTestRepo{
		labs:     map[string]sqlc.Labs{},
		problems: map[string][]sqlc.Problems{},
		leaderboard: []sqlc.Leaderboard{
			{UserID: 7, LabID: "perflab", ProblemID: "p1", SubmissionID: sub1, UpdatedAt: timestamptz("2026-03-31T12:00:00Z")},
			{UserID: 8, LabID: "perflab", ProblemID: "p1", SubmissionID: sub2, UpdatedAt: timestamptz("2026-03-31T12:05:00Z")},
			{UserID: 7, LabID: "perflab", ProblemID: "p2", SubmissionID: sub3, UpdatedAt: timestamptz("2026-03-31T12:10:00Z")},
			{UserID: 9, LabID: "perflab", ProblemID: "p2", SubmissionID: sub4, UpdatedAt: timestamptz("2026-03-31T12:15:00Z")},
			{UserID: 8, LabID: "otherlab", ProblemID: "p1", SubmissionID: sub5, UpdatedAt: timestamptz("2026-03-31T12:20:00Z")},
		},
		submissions: map[uuid.UUID]sqlc.Submissions{
			sub1: adminSubmission(sub1, 7, "perflab", "p1", "perflab/p1/7/1111.tar.gz"),
			sub2: adminSubmission(sub2, 8, "perflab", "p1", "perflab/p1/8/2222.tar.gz"),
			sub3: adminSubmission(sub3, 7, "perflab", "p2", "perflab/p2/7/3333.tar.gz"),
			sub4: adminSubmission(sub4, 9, "perflab", "p2", "perflab/p2/9/4444.tar.gz"),
			sub5: adminSubmission(sub5, 8, "otherlab", "p1", "otherlab/p1/8/5555.tar.gz"),
		},
		scores: map[uuid.UUID][]sqlc.Scores{
			sub1: {
				{SubmissionID: sub1, MetricID: "runtime_ms", Value: 120},
				{SubmissionID: sub1, MetricID: "latency_ms", Value: 31},
			},
			sub2: {
				{SubmissionID: sub2, MetricID: "runtime_ms", Value: 90},
				{SubmissionID: sub2, MetricID: "latency_ms", Value: 44},
			},
			sub3: {{SubmissionID: sub3, MetricID: "speedup", Value: 2.5}},
			sub4: {{SubmissionID: sub4, MetricID: "speedup", Value: 3}},
			sub5: {
				{SubmissionID: sub5, MetricID: "runtime_ms", Value: 500},
				{SubmissionID: sub5, MetricID: "latency_ms", Value: 1},
			},
		},
		// The p2 and otherlab rows come last, so an unfiltered lookup would
		// overwrite the p1 tracks and show up in the p1 export.
		profiles: []sqlc.ProblemProfiles{
			{UserID: 7, LabID: "perflab", ProblemID: "p1", Track: pgtype.Text{String: "runtime_ms", Valid: true}},
			{UserID: 8, LabID: "perflab", ProblemID: "p1", Track: pgtype.Text{String: "latency_ms", Valid: true}},
			{UserID: 8, LabID: "perflab", ProblemID: "p2", Track: pgtype.Text{String: "speedup", Valid: true}},
			{UserID: 7, LabID: "otherlab", ProblemID: "p1", Track: pgtype.Text{String: "latency_ms", Valid: true}},
		},
		users: map[int64]sqlc.Users{
			7: {ID: 7, StudentID: "20260001", Nickname: "Ada", CreatedAt: timestamptz("2026-03-01T00:00:00Z")},
			8: {ID: 8, StudentID: "20260002", Nickname: "Bob", CreatedAt: timestamptz("2026-03-01T00:00:00Z")},
			9: {ID: 9, StudentID: "20260009", Nickname: "  ", CreatedAt: timestamptz("2026-03-01T00:00:00Z")},
		},
		queueJobs: []sqlc.ListRecentEvaluationJobsByProblemRow{
			{
				ID:           uuid.MustParse("aaaaaaaa-aaaa-7aaa-8aaa-aaaaaaaaaaaa"),
				SubmissionID: sub1,
				UserID:       7,
				LabID:        "perflab",
				ProblemID:    "p1",
				Status:       "running",
				Attempts:     1,
				AvailableAt:  timestamptz("2026-03-31T12:00:00Z"),
				StartedAt:    timestamptz("2026-03-31T12:01:00Z"),
				CreatedAt:    timestamptz("2026-03-31T12:00:00Z"),
				UpdatedAt:    timestamptz("2026-03-31T12:01:00Z"),
			},
			{
				ID:           uuid.MustParse("dddddddd-dddd-7ddd-8ddd-dddddddddddd"),
				SubmissionID: sub4,
				UserID:       9,
				LabID:        "perflab",
				ProblemID:    "p2",
				Status:       "queued",
				AvailableAt:  timestamptz("2026-03-31T12:05:00Z"),
				CreatedAt:    timestamptz("2026-03-31T12:05:00Z"),
				UpdatedAt:    timestamptz("2026-03-31T12:05:00Z"),
			},
			{
				ID:           uuid.MustParse("bbbbbbbb-bbbb-7bbb-8bbb-bbbbbbbbbbbb"),
				SubmissionID: sub2,
				UserID:       8,
				LabID:        "perflab",
				ProblemID:    "p1",
				Status:       "queued",
				AvailableAt:  timestamptz("2026-03-31T12:10:00Z"),
				CreatedAt:    timestamptz("2026-03-31T12:10:00Z"),
				UpdatedAt:    timestamptz("2026-03-31T12:10:00Z"),
			},
			{
				ID:           uuid.MustParse("eeeeeeee-eeee-7eee-8eee-eeeeeeeeeeee"),
				SubmissionID: sub5,
				UserID:       8,
				LabID:        "otherlab",
				ProblemID:    "p1",
				Status:       "queued",
				AvailableAt:  timestamptz("2026-03-31T12:20:00Z"),
				CreatedAt:    timestamptz("2026-03-31T12:20:00Z"),
				UpdatedAt:    timestamptz("2026-03-31T12:20:00Z"),
			},
		},
		participants: map[submissions.ProblemRef]int64{p1: 42, p2: 3, other: 11},
		chargedToday: map[submissions.ProblemRef]int64{p1: 4, p2: 6, other: 9},
	}
	r.setLab(t, perfLabTOML)
	r.setLab(t, otherLabTOML)
	return r
}

func adminSubmission(id uuid.UUID, userID int64, labID, problemID, artifactKey string) sqlc.Submissions {
	return sqlc.Submissions{
		ID:          id,
		UserID:      userID,
		LabID:       labID,
		ProblemID:   problemID,
		KeyID:       pgtype.Int8{Int64: userID + 4, Valid: true},
		ArtifactKey: artifactKey,
		ContentHash: "hash-" + id.String()[:4],
		Status:      "done",
		Source:      "cli",
		CreatedAt:   timestamptz("2026-03-31T11:00:00Z"),
		SubmittedAt: timestamptz("2026-03-31T10:30:00Z"),
	}
}

// setLab stores a lab manifest the way the labs service does: the header on
// the lab row, each problem on its own row.
func (r *adminTestRepo) setLab(t *testing.T, doc string) {
	t.Helper()
	m, err := manifest.ParseLab([]byte(doc))
	if err != nil {
		t.Fatalf("parse lab: %v", err)
	}
	header, err := json.Marshal(m.Header())
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	r.labs[m.Lab.ID] = sqlc.Labs{ID: m.Lab.ID, Name: m.Lab.Name, Manifest: header}
	problems := make([]sqlc.Problems, 0, len(m.Problems))
	for i, p := range m.Problems {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal problem %q: %v", p.ID, err)
		}
		problems = append(problems, sqlc.Problems{LabID: m.Lab.ID, ID: p.ID, Name: p.Name, Manifest: raw, Position: int32(i)})
	}
	r.problems[m.Lab.ID] = problems
}

func timestamptz(iso string) pgtype.Timestamptz {
	ts, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		panic(err)
	}
	return pgtype.Timestamptz{Time: ts, Valid: true}
}

func (r *adminTestRepo) leaderboardFor(ref submissions.ProblemRef) []sqlc.Leaderboard {
	var out []sqlc.Leaderboard
	for _, row := range r.leaderboard {
		if row.LabID == ref.LabID && row.ProblemID == ref.ProblemID {
			out = append(out, row)
		}
	}
	return out
}

func (r *adminTestRepo) GetLab(_ context.Context, labID string) (sqlc.Labs, error) {
	lab, ok := r.labs[labID]
	if !ok {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return lab, nil
}

func (r *adminTestRepo) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	return append([]sqlc.Problems(nil), r.problems[labID]...), nil
}

func (r *adminTestRepo) GetSubmission(_ context.Context, id uuid.UUID) (sqlc.Submissions, error) {
	submission, ok := r.submissions[id]
	if !ok {
		return sqlc.Submissions{}, pgx.ErrNoRows
	}
	return submission, nil
}

func (r *adminTestRepo) GetUserByID(_ context.Context, userID int64) (sqlc.Users, error) {
	user, ok := r.users[userID]
	if !ok {
		return sqlc.Users{}, pgx.ErrNoRows
	}
	return user, nil
}

func (r *adminTestRepo) ListLeaderboardByProblem(_ context.Context, ref submissions.ProblemRef) ([]sqlc.Leaderboard, error) {
	r.listLeaderboardCalls++
	return r.leaderboardFor(ref), nil
}

func (r *adminTestRepo) ListProblemProfilesByProblem(_ context.Context, ref submissions.ProblemRef) ([]sqlc.ProblemProfiles, error) {
	var out []sqlc.ProblemProfiles
	for _, profile := range r.profiles {
		if profile.LabID == ref.LabID && profile.ProblemID == ref.ProblemID {
			out = append(out, profile)
		}
	}
	return out, nil
}

func (r *adminTestRepo) ListScoresByProblem(_ context.Context, ref submissions.ProblemRef) ([]sqlc.Scores, error) {
	var out []sqlc.Scores
	for _, row := range r.leaderboardFor(ref) {
		out = append(out, r.scores[row.SubmissionID]...)
	}
	return out, nil
}

func (r *adminTestRepo) ListSubmittedAtByProblem(_ context.Context, ref submissions.ProblemRef) ([]sqlc.ListSubmittedAtByProblemRow, error) {
	var out []sqlc.ListSubmittedAtByProblemRow
	for _, row := range r.leaderboardFor(ref) {
		out = append(out, sqlc.ListSubmittedAtByProblemRow{ID: row.SubmissionID, SubmittedAt: r.submissions[row.SubmissionID].SubmittedAt})
	}
	return out, nil
}

func (r *adminTestRepo) ListRecentEvaluationJobsByProblem(_ context.Context, ref submissions.ProblemRef, limit int32) ([]sqlc.ListRecentEvaluationJobsByProblemRow, error) {
	r.queueRefs = append(r.queueRefs, ref)
	r.queueLimit = limit
	var out []sqlc.ListRecentEvaluationJobsByProblemRow
	for _, job := range r.queueJobs {
		if job.LabID == ref.LabID && job.ProblemID == ref.ProblemID {
			out = append(out, job)
		}
	}
	return out, nil
}

func (r *adminTestRepo) AdminResetProblemQuotaToday(_ context.Context, ref submissions.ProblemRef, _ time.Time) (int64, error) {
	r.resetQuotaRefs = append(r.resetQuotaRefs, ref)
	return r.chargedToday[ref], nil
}

func (r *adminTestRepo) CountProblemParticipants(_ context.Context, ref submissions.ProblemRef) (int64, error) {
	r.participantRefs = append(r.participantRefs, ref)
	return r.participants[ref], nil
}

func (r *adminTestRepo) AdjustBonusQuotaForProblem(_ context.Context, ref submissions.ProblemRef, delta int) (int64, error) {
	r.bonusCalls = append(r.bonusCalls, bonusCall{ref: ref, delta: delta})
	return r.bonusAffected, nil
}

func (r *adminTestRepo) ResetBonusQuotaForProblem(_ context.Context, ref submissions.ProblemRef) (int64, error) {
	r.bonusCalls = append(r.bonusCalls, bonusCall{ref: ref, reset: true})
	return r.bonusAffected, nil
}

func (r *adminTestRepo) BeginTx(context.Context) (Tx, error) {
	r.tx = &adminTestTx{repo: r}
	return r.tx, nil
}

type adminTestTx struct {
	repo                   *adminTestRepo
	createdSubmissions     []sqlc.CreateSubmissionParams // kept to detect accidental use
	createdFreeSubmissions []sqlc.CreateFreeSubmissionParams
	createdJobs            []uuid.UUID
	commitCalls            int
	rollbackCalls          int
	listLeaderboardCalls   int
	leaderboardRefs        []submissions.ProblemRef
}

func (tx *adminTestTx) ListLeaderboardByProblem(_ context.Context, ref submissions.ProblemRef) ([]sqlc.Leaderboard, error) {
	tx.listLeaderboardCalls++
	tx.leaderboardRefs = append(tx.leaderboardRefs, ref)
	return tx.repo.leaderboardFor(ref), nil
}

func (tx *adminTestTx) CreateFreeSubmission(_ context.Context, arg sqlc.CreateFreeSubmissionParams) (sqlc.Submissions, error) {
	tx.createdFreeSubmissions = append(tx.createdFreeSubmissions, arg)
	return sqlc.Submissions{
		ID:          uuid.New(),
		UserID:      arg.UserID,
		LabID:       arg.LabID,
		ProblemID:   arg.ProblemID,
		KeyID:       arg.KeyID,
		ArtifactKey: arg.ArtifactKey,
		ContentHash: arg.ContentHash,
		Status:      arg.Status,
	}, nil
}

func (tx *adminTestTx) CreateEvaluationJob(_ context.Context, submissionID uuid.UUID) (sqlc.EvaluationJobs, error) {
	tx.createdJobs = append(tx.createdJobs, submissionID)
	return sqlc.EvaluationJobs{SubmissionID: submissionID}, nil
}

func (tx *adminTestTx) Commit(context.Context) error {
	tx.commitCalls++
	return nil
}

func (tx *adminTestTx) Rollback(context.Context) error {
	tx.rollbackCalls++
	return nil
}
