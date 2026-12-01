package personal

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	queuesvc "labkit.local/apps/api/internal/service/queue"
)

var (
	testNow = time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)

	p1    = submissionsvc.ProblemRef{LabID: "perflab", ProblemID: "p1"}
	p2    = submissionsvc.ProblemRef{LabID: "perflab", ProblemID: "p2"}
	other = submissionsvc.ProblemRef{LabID: "otherlab", ProblemID: "p1"}

	subP1Done    = uuid.MustParse("11111111-1111-7111-8111-111111111111") // user 7, p1
	subP1Queued  = uuid.MustParse("22222222-2222-7222-8222-222222222222") // user 7, p1
	subP2Done    = uuid.MustParse("33333333-3333-7333-8333-333333333333") // user 7, p2
	subP2Queued  = uuid.MustParse("44444444-4444-7444-8444-444444444444") // user 7, p2
	subOtherLab  = uuid.MustParse("55555555-5555-7555-8555-555555555555") // user 7, otherlab/p1
	subOtherUser = uuid.MustParse("66666666-6666-7666-8666-666666666666") // user 8, p1
)

func TestGetProfileReturnsNicknameKeysAndRecentActivity(t *testing.T) {
	now := time.Date(2026, 4, 9, 12, 0, 0, 0, time.UTC)
	repo := newPersonalTestRepo(t)
	repo.user = sqlc.Users{
		ID:        7,
		StudentID: "s123",
		Nickname:  "Aki",
		CreatedAt: pgtype.Timestamptz{Time: now.Add(-24 * time.Hour), Valid: true},
	}
	repo.keys = []sqlc.UserKeys{
		{
			ID:         11,
			UserID:     7,
			PublicKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKey device",
			DeviceName: "Laptop",
			CreatedAt:  pgtype.Timestamptz{Time: now.Add(-2 * time.Hour), Valid: true},
		},
	}
	repo.recent = []sqlc.Submissions{
		{
			ID:        subP1Done,
			UserID:    7,
			LabID:     "perflab",
			ProblemID: "p1",
			Status:    "done",
			CreatedAt: pgtype.Timestamptz{Time: now.Add(-30 * time.Minute), Valid: true},
		},
		{
			ID:        subP2Done,
			UserID:    7,
			LabID:     "perflab",
			ProblemID: "p2",
			Status:    "done",
			CreatedAt: pgtype.Timestamptz{Time: now.Add(-60 * time.Minute), Valid: true},
		},
		{
			ID:        subOtherLab,
			UserID:    7,
			LabID:     "otherlab",
			ProblemID: "p1",
			Status:    "queued",
			CreatedAt: pgtype.Timestamptz{Time: now.Add(-90 * time.Minute), Valid: true},
		},
	}

	svc := NewService(repo)
	svc.SetNow(func() time.Time { return now })

	got, err := svc.GetProfile(context.Background(), 7)
	if err != nil {
		t.Fatalf("GetProfile() error = %v", err)
	}
	if got.UserID != 7 {
		t.Fatalf("UserID = %d, want %d", got.UserID, 7)
	}
	if got.StudentID != "s123" {
		t.Fatalf("StudentID = %q, want %q", got.StudentID, "s123")
	}
	if got.Nickname != "Aki" {
		t.Fatalf("Nickname = %q, want %q", got.Nickname, "Aki")
	}
	if len(got.Keys) != 1 || got.Keys[0].ID != 11 || got.Keys[0].DeviceName != "Laptop" {
		t.Fatalf("Keys = %#v, want one key with id=11 deviceName=Laptop", got.Keys)
	}
	if len(got.RecentActivity) != 3 {
		t.Fatalf("RecentActivity = %#v, want three recent submissions", got.RecentActivity)
	}
	for i, wantProblem := range []string{"p1", "p2", "p1"} {
		if a := got.RecentActivity[i]; a.ID == uuid.Nil || a.LabID == "" || a.ProblemID != wantProblem {
			t.Fatalf("RecentActivity[%d] = %#v, want problem %q", i, a, wantProblem)
		}
	}
	if want := []string{"perflab", "otherlab"}; !reflect.DeepEqual(got.RecentLabs, want) {
		t.Fatalf("RecentLabs = %#v, want %#v (unique, in order)", got.RecentLabs, want)
	}
}

func TestUpdateUserProfileUpdatesNicknameWithoutLabID(t *testing.T) {
	repo := newPersonalTestRepo(t)
	repo.user = sqlc.Users{ID: 7, StudentID: "s123", Nickname: "Old"}

	svc := NewService(repo)
	svc.SetNow(func() time.Time { return testNow })

	_, err := svc.UpdateUserProfile(context.Background(), 7, "  New Nick  ")
	if err != nil {
		t.Fatalf("UpdateUserProfile() error = %v", err)
	}
	if repo.updatedNickname != "New Nick" {
		t.Fatalf("updated nickname = %q, want %q", repo.updatedNickname, "New Nick")
	}
}

func TestGetSubmissionDetailReturnsFinalStatusAndResult(t *testing.T) {
	repo := newPersonalTestRepo(t)
	svc := newTestService(repo)

	got, err := svc.GetSubmissionDetail(context.Background(), 7, p1, subP1Done)
	if err != nil {
		t.Fatalf("GetSubmissionDetail() error = %v", err)
	}
	if got.ID != subP1Done {
		t.Fatalf("ID = %v, want %v", got.ID, subP1Done)
	}
	if got.Status != "done" {
		t.Fatalf("Status = %q, want %q", got.Status, "done")
	}
	if got.Verdict != "scored" {
		t.Fatalf("Verdict = %q, want %q", got.Verdict, "scored")
	}
	if got.Message != "all good" {
		t.Fatalf("Message = %q, want %q", got.Message, "all good")
	}
	if want := testNow.Add(10 * time.Minute); got.FinishedAt == nil || !got.FinishedAt.Equal(want) {
		t.Fatalf("FinishedAt = %v, want %v", got.FinishedAt, want)
	}
	if got.CreatedAt != testNow {
		t.Fatalf("CreatedAt = %v, want %v", got.CreatedAt, testNow)
	}
	if got.LabID != "perflab" || got.ProblemID != "p1" {
		t.Fatalf("ref = %q/%q, want perflab/p1", got.LabID, got.ProblemID)
	}
	if got.KeyID == nil || *got.KeyID != 11 {
		t.Fatalf("KeyID = %v, want %d", got.KeyID, 11)
	}
	if got.ArtifactKey != "perflab/p1/7/a.tar.gz" {
		t.Fatalf("ArtifactKey = %q, want %q", got.ArtifactKey, "perflab/p1/7/a.tar.gz")
	}
	if got.ContentHash != "hash-a" {
		t.Fatalf("ContentHash = %q, want %q", got.ContentHash, "hash-a")
	}
	if string(got.Detail) != `{"format":"markdown","content":"great"}` {
		t.Fatalf("Detail = %s, want %s", string(got.Detail), `{"format":"markdown","content":"great"}`)
	}
	if len(got.Scores) != 2 {
		t.Fatalf("len(Scores) = %d, want 2", len(got.Scores))
	}
	if got.Scores[0].MetricID != "latency" || got.Scores[1].MetricID != "throughput" {
		t.Fatalf("Scores = %#v, want latency then throughput", got.Scores)
	}
	// p1 has daily=3; the two p1 submissions count, p2's two do not.
	if got.Quota == nil || got.Quota.Daily != 3 || got.Quota.Used != 2 || got.Quota.Left != 1 {
		t.Fatalf("Quota = %#v, want daily=3 used=2 left=1", got.Quota)
	}
}

func TestGetSubmissionDetailUsesTheRequestedProblemsQuota(t *testing.T) {
	repo := newPersonalTestRepo(t)
	svc := newTestService(repo)

	got, err := svc.GetSubmissionDetail(context.Background(), 7, p2, subP2Done)
	if err != nil {
		t.Fatalf("GetSubmissionDetail() error = %v", err)
	}
	if got.ProblemID != "p2" {
		t.Fatalf("ProblemID = %q, want p2", got.ProblemID)
	}
	if got.Quota == nil || got.Quota.Daily != 5 || got.Quota.Used != 2 || got.Quota.Left != 3 {
		t.Fatalf("Quota = %#v, want daily=5 used=2 left=3", got.Quota)
	}
}

func TestGetSubmissionDetailRejectsSubmissionOutsideTheRequest(t *testing.T) {
	cases := []struct {
		name string
		user int64
		ref  submissionsvc.ProblemRef
		id   uuid.UUID
	}{
		{"other problem of the same lab", 7, p1, subP2Done},
		{"same problem id in another lab", 7, p1, subOtherLab},
		{"other user's submission", 7, p1, subOtherUser},
		{"unknown submission", 7, p1, uuid.MustParse("99999999-9999-7999-8999-999999999999")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newTestService(newPersonalTestRepo(t))
			_, err := svc.GetSubmissionDetail(context.Background(), tc.user, tc.ref, tc.id)
			if !errors.Is(err, ErrSubmissionNotFound) {
				t.Fatalf("GetSubmissionDetail() error = %v, want ErrSubmissionNotFound", err)
			}
		})
	}
}

func TestListSubmissionHistoryReturnsQuotaSummary(t *testing.T) {
	repo := newPersonalTestRepo(t)
	svc := newTestService(repo)

	got, err := svc.ListSubmissionHistory(context.Background(), 7, p1)
	if err != nil {
		t.Fatalf("ListSubmissionHistory() error = %v", err)
	}
	if got.Quota == nil {
		t.Fatal("Quota = nil, want summary")
	}
	if got.Quota.Daily != 3 || got.Quota.Used != 2 || got.Quota.Left != 1 {
		t.Fatalf("Quota = %#v, want daily=3 used=2 left=1", got.Quota)
	}
	if len(got.Submissions) != 2 {
		t.Fatalf("len(Submissions) = %d, want 2", len(got.Submissions))
	}
}

func TestListSubmissionHistoryOnlyIncludesTheRequestedProblem(t *testing.T) {
	repo := newPersonalTestRepo(t)
	svc := newTestService(repo)

	gotP1, err := svc.ListSubmissionHistory(context.Background(), 7, p1)
	if err != nil {
		t.Fatalf("ListSubmissionHistory(p1) error = %v", err)
	}
	if ids := historyIDs(gotP1); !reflect.DeepEqual(ids, []uuid.UUID{subP1Done, subP1Queued}) {
		t.Fatalf("p1 history = %v, want only user 7's p1 submissions", ids)
	}
	if want := []Score{{MetricID: "latency", Value: 1.45}, {MetricID: "throughput", Value: 1.82}}; !reflect.DeepEqual(gotP1.Submissions[0].Scores, want) {
		t.Fatalf("p1 scores = %#v, want %#v", gotP1.Submissions[0].Scores, want)
	}
	if gotP1.Submissions[1].Scores != nil {
		t.Fatalf("queued p1 scores = %#v, want none", gotP1.Submissions[1].Scores)
	}
	if gotP1.Submissions[0].Progress != nil {
		t.Fatalf("finished p1 progress = %#v, want none", gotP1.Submissions[0].Progress)
	}
	// The queued p2 submission was made first, so it is ahead.
	if p := gotP1.Submissions[1].Progress; p == nil || p.State != "queued" || p.Ahead == nil || *p.Ahead != 1 || p.Attempt != 1 {
		t.Fatalf("queued p1 progress = %#v, want queued with one ahead", p)
	}

	gotP2, err := svc.ListSubmissionHistory(context.Background(), 7, p2)
	if err != nil {
		t.Fatalf("ListSubmissionHistory(p2) error = %v", err)
	}
	if ids := historyIDs(gotP2); !reflect.DeepEqual(ids, []uuid.UUID{subP2Done, subP2Queued}) {
		t.Fatalf("p2 history = %v, want only user 7's p2 submissions", ids)
	}
	if want := []Score{{MetricID: "speedup", Value: 2}}; !reflect.DeepEqual(gotP2.Submissions[0].Scores, want) {
		t.Fatalf("p2 scores = %#v, want %#v", gotP2.Submissions[0].Scores, want)
	}
	if gotP2.Quota == nil || gotP2.Quota.Daily != 5 || gotP2.Quota.Used != 2 {
		t.Fatalf("p2 Quota = %#v, want daily=5 used=2", gotP2.Quota)
	}
}

func TestUpdateTrackStoresChoiceForTheRequestedProblem(t *testing.T) {
	repo := newPersonalTestRepo(t)
	svc := newTestService(repo)

	got, err := svc.UpdateTrack(context.Background(), 7, p1, " latency ")
	if err != nil {
		t.Fatalf("UpdateTrack() error = %v", err)
	}
	want := TrackChoice{LabID: "perflab", ProblemID: "p1", Track: "latency", Pick: true}
	if got != want {
		t.Fatalf("UpdateTrack() = %#v, want %#v", got, want)
	}
	wantArgs := []sqlc.UpsertProblemProfileTrackParams{{
		UserID: 7, LabID: "perflab", ProblemID: "p1", Track: pgtype.Text{String: "latency", Valid: true},
	}}
	if !reflect.DeepEqual(repo.trackUpserts, wantArgs) {
		t.Fatalf("track upserts = %#v, want %#v", repo.trackUpserts, wantArgs)
	}
}

func TestUpdateTrackValidatesAgainstTheRequestedProblem(t *testing.T) {
	cases := []struct {
		name  string
		ref   submissionsvc.ProblemRef
		track string
		want  error
	}{
		{"metric of another problem", p1, "speedup", ErrInvalidTrack},
		{"empty track", p1, "  ", ErrInvalidTrack},
		{"pick disabled on this problem", p2, "speedup", ErrTrackSelectionDisabled},
		{"unknown problem", submissionsvc.ProblemRef{LabID: "perflab", ProblemID: "p9"}, "latency", ErrProblemNotFound},
		{"lab id is not a problem id", submissionsvc.ProblemRef{LabID: "perflab", ProblemID: "perflab"}, "latency", ErrProblemNotFound},
		{"unknown lab", submissionsvc.ProblemRef{LabID: "missing", ProblemID: "p1"}, "latency", ErrLabNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newPersonalTestRepo(t)
			_, err := newTestService(repo).UpdateTrack(context.Background(), 7, tc.ref, tc.track)
			if !errors.Is(err, tc.want) {
				t.Fatalf("UpdateTrack() error = %v, want %v", err, tc.want)
			}
			if len(repo.trackUpserts) != 0 {
				t.Fatalf("track upserts = %#v, want none", repo.trackUpserts)
			}
		})
	}
}

func TestProblemScopedCallsRejectUnknownProblem(t *testing.T) {
	ctx := context.Background()
	unknown := submissionsvc.ProblemRef{LabID: "perflab", ProblemID: "p9"}
	svc := newTestService(newPersonalTestRepo(t))

	if _, err := svc.ListSubmissionHistory(ctx, 7, unknown); !errors.Is(err, ErrProblemNotFound) {
		t.Fatalf("ListSubmissionHistory() error = %v, want ErrProblemNotFound", err)
	}
	if _, err := svc.GetSubmissionDetail(ctx, 7, unknown, subP1Done); !errors.Is(err, ErrProblemNotFound) {
		t.Fatalf("GetSubmissionDetail() error = %v, want ErrProblemNotFound", err)
	}
	if _, err := svc.ListSubmissionHistory(ctx, 7, submissionsvc.ProblemRef{LabID: "missing", ProblemID: "p1"}); !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("ListSubmissionHistory(missing lab) error = %v, want ErrLabNotFound", err)
	}
}

func historyIDs(h HistoryResponse) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(h.Submissions))
	for _, item := range h.Submissions {
		ids = append(ids, item.ID)
	}
	return ids
}

func newTestService(repo *personalTestRepo) *Service {
	svc := NewService(repo)
	svc.SetNow(func() time.Time { return testNow })
	svc.SetQueue(queuesvc.NewService(testQueue{pending: []sqlc.ListPendingEvaluationJobsRow{
		{SubmissionID: subP2Queued, LabID: "perflab", ProblemID: "p2", Status: "queued"},
		{SubmissionID: subP1Queued, LabID: "perflab", ProblemID: "p1", Status: "queued"},
	}}, 1))
	return svc
}

// testQueue lists the pending jobs it was given and no history.
type testQueue struct {
	pending []sqlc.ListPendingEvaluationJobsRow
}

func (q testQueue) ListPendingEvaluationJobs(context.Context) ([]sqlc.ListPendingEvaluationJobsRow, error) {
	return q.pending, nil
}

func (q testQueue) ListTypicalEvaluationSeconds(context.Context) ([]sqlc.ListTypicalEvaluationSecondsRow, error) {
	return nil, nil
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
files = ["main.py"]
[problem.eval]
image = "ghcr.io/labkit/p1:1"
[problem.quota]
daily = 3
[[problem.metric]]
id = "throughput"
sort = "desc"
[[problem.metric]]
id = "latency"
sort = "asc"
[problem.board]
rank_by = "throughput"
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
files = ["main.py"]
[problem.eval]
image = "ghcr.io/labkit/other:1"
[problem.quota]
daily = 9
[[problem.metric]]
id = "throughput"
sort = "desc"
`

// personalTestRepo is an in-memory store that applies the same user, lab and
// problem filters as the SQL queries.
type personalTestRepo struct {
	labs            map[string]sqlc.Labs
	problems        map[string][]sqlc.Problems
	submissions     []sqlc.Submissions // newest first, as the queries order them
	scores          map[uuid.UUID][]sqlc.Scores
	user            sqlc.Users
	keys            []sqlc.UserKeys
	recent          []sqlc.Submissions
	updatedNickname string
	trackUpserts    []sqlc.UpsertProblemProfileTrackParams
}

func newPersonalTestRepo(t *testing.T) *personalTestRepo {
	t.Helper()
	charged := func(id uuid.UUID, userID int64, ref submissionsvc.ProblemRef, status, quotaState string, createdAt time.Time) sqlc.Submissions {
		return sqlc.Submissions{
			ID:         id,
			UserID:     userID,
			LabID:      ref.LabID,
			ProblemID:  ref.ProblemID,
			Status:     status,
			QuotaState: quotaState,
			CreatedAt:  pgtype.Timestamptz{Time: createdAt, Valid: true},
		}
	}
	done := charged(subP1Done, 7, p1, "done", "charged", testNow)
	done.KeyID = pgtype.Int8{Int64: 11, Valid: true}
	done.Verdict = pgtype.Text{String: "scored", Valid: true}
	done.Message = pgtype.Text{String: "all good", Valid: true}
	done.Detail = []byte(`{"format":"markdown","content":"great"}`)
	done.ContentHash = "hash-a"
	done.ArtifactKey = "perflab/p1/7/a.tar.gz"
	done.FinishedAt = pgtype.Timestamptz{Time: testNow.Add(10 * time.Minute), Valid: true}

	r := &personalTestRepo{
		labs:     map[string]sqlc.Labs{},
		problems: map[string][]sqlc.Problems{},
		submissions: []sqlc.Submissions{
			done,
			charged(subP2Done, 7, p2, "done", "charged", testNow.Add(-10*time.Minute)),
			charged(subOtherLab, 7, other, "done", "charged", testNow.Add(-20*time.Minute)),
			charged(subOtherUser, 8, p1, "done", "charged", testNow.Add(-30*time.Minute)),
			charged(subP1Queued, 7, p1, "queued", "pending", testNow.Add(-time.Hour)),
			charged(subP2Queued, 7, p2, "queued", "pending", testNow.Add(-2*time.Hour)),
		},
		scores: map[uuid.UUID][]sqlc.Scores{
			subP1Done: {
				{SubmissionID: subP1Done, MetricID: "latency", Value: 1.45},
				{SubmissionID: subP1Done, MetricID: "throughput", Value: 1.82},
			},
			subP2Done:    {{SubmissionID: subP2Done, MetricID: "speedup", Value: 2}},
			subOtherLab:  {{SubmissionID: subOtherLab, MetricID: "throughput", Value: 9}},
			subOtherUser: {{SubmissionID: subOtherUser, MetricID: "throughput", Value: 8}},
		},
	}
	for _, doc := range []string{perfLabTOML, otherLabTOML} {
		r.setLab(t, doc)
	}
	return r
}

// setLab stores a lab manifest the way the labs service does: the header on
// the lab row, each problem on its own row.
func (r *personalTestRepo) setLab(t *testing.T, doc string) {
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

func (r *personalTestRepo) submissionsFor(userID int64, labID, problemID string) []sqlc.Submissions {
	var out []sqlc.Submissions
	for _, row := range r.submissions {
		if row.UserID == userID && row.LabID == labID && row.ProblemID == problemID {
			out = append(out, row)
		}
	}
	return out
}

func (r *personalTestRepo) GetLab(_ context.Context, labID string) (sqlc.Labs, error) {
	lab, ok := r.labs[labID]
	if !ok {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return lab, nil
}

func (r *personalTestRepo) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	return append([]sqlc.Problems(nil), r.problems[labID]...), nil
}

func (r *personalTestRepo) ListSubmissionsByUserProblem(_ context.Context, arg sqlc.ListSubmissionsByUserProblemParams) ([]sqlc.Submissions, error) {
	return r.submissionsFor(arg.UserID, arg.LabID, arg.ProblemID), nil
}

func (r *personalTestRepo) ListScoresByUserProblem(_ context.Context, arg sqlc.ListScoresByUserProblemParams) ([]sqlc.Scores, error) {
	var out []sqlc.Scores
	for _, row := range r.submissionsFor(arg.UserID, arg.LabID, arg.ProblemID) {
		out = append(out, r.scores[row.ID]...)
	}
	return out, nil
}

func (r *personalTestRepo) GetSubmission(_ context.Context, id uuid.UUID) (sqlc.Submissions, error) {
	for _, row := range r.submissions {
		if row.ID == id {
			return row, nil
		}
	}
	return sqlc.Submissions{}, pgx.ErrNoRows
}

func (r *personalTestRepo) ListScoresBySubmission(_ context.Context, id uuid.UUID) ([]sqlc.Scores, error) {
	return append([]sqlc.Scores(nil), r.scores[id]...), nil
}

func (r *personalTestRepo) UpsertProblemProfileTrack(_ context.Context, arg sqlc.UpsertProblemProfileTrackParams) (sqlc.ProblemProfiles, error) {
	r.trackUpserts = append(r.trackUpserts, arg)
	return sqlc.ProblemProfiles{UserID: arg.UserID, LabID: arg.LabID, ProblemID: arg.ProblemID, Track: arg.Track}, nil
}

func (r *personalTestRepo) GetUserKeyByFingerprint(context.Context, string) (sqlc.UserKeys, error) {
	return sqlc.UserKeys{}, pgx.ErrNoRows
}

func (r *personalTestRepo) ReserveNonce(context.Context, string) (bool, error) {
	return true, nil
}

func (r *personalTestRepo) ListUserKeys(context.Context, int64) ([]sqlc.UserKeys, error) {
	return append([]sqlc.UserKeys(nil), r.keys...), nil
}

func (r *personalTestRepo) DeleteUserKey(context.Context, sqlc.DeleteUserKeyParams) error {
	return nil
}

func (r *personalTestRepo) GetUserProfileByID(context.Context, int64) (sqlc.Users, error) {
	if r.user.ID == 0 {
		return sqlc.Users{}, pgx.ErrNoRows
	}
	return r.user, nil
}

func (r *personalTestRepo) UpdateUserNickname(_ context.Context, params sqlc.UpdateUserNicknameParams) (sqlc.Users, error) {
	r.updatedNickname = params.Nickname
	r.user.Nickname = params.Nickname
	return r.user, nil
}

func (r *personalTestRepo) ListRecentSubmissionsByUser(context.Context, sqlc.ListRecentSubmissionsByUserParams) ([]sqlc.Submissions, error) {
	return append([]sqlc.Submissions(nil), r.recent...), nil
}

var _ Repository = (*personalTestRepo)(nil)
