package leaderboard

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"testing"
	"time"

	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var testNow = time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)

func ref(labID, problemID string) submissionsvc.ProblemRef {
	return submissionsvc.ProblemRef{LabID: labID, ProblemID: problemID}
}

func TestGetBoardDefaultsToRankByAndOrdersDescending(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("perflab", "p1"), "", 0)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}

	if board.LabID != "perflab" || board.ProblemID != "p1" {
		t.Fatalf("board ref = %q/%q, want perflab/p1", board.LabID, board.ProblemID)
	}
	if got := board.SelectedMetric; got != "runtime_ms" {
		t.Fatalf("selected metric = %q, want %q", got, "runtime_ms")
	}
	// Bob and Cara tie on 88; Cara reached it first, so she ranks higher.
	assertNicknames(t, board, "Ada", "Cara", "Bob")
	if board.Rows[0].Track != "" {
		t.Fatalf("track column = %q, want empty when pick is disabled", board.Rows[0].Track)
	}
	if repo.descCalls != 1 {
		t.Fatalf("desc leaderboard calls = %d, want 1", repo.descCalls)
	}
	if repo.scoreCalls != 1 {
		t.Fatalf("batched score calls = %d, want 1", repo.scoreCalls)
	}
	if repo.profileCalls != 1 {
		t.Fatalf("profile calls = %d, want 1", repo.profileCalls)
	}
}

func TestGetBoardOrdersBySelectedMetricAscending(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("perflab", "p1"), "latency_ms", 0)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}

	if got := board.SelectedMetric; got != "latency_ms" {
		t.Fatalf("selected metric = %q, want %q", got, "latency_ms")
	}
	assertNicknames(t, board, "Cara", "Bob", "Ada")
	if board.Rows[0].Scores[0].MetricID != "runtime_ms" {
		t.Fatalf("scores are not preserved in manifest order: got %q", board.Rows[0].Scores[0].MetricID)
	}
	if repo.ascCalls != 1 {
		t.Fatalf("asc leaderboard calls = %d, want 1", repo.ascCalls)
	}
	if repo.scoreCalls != 1 {
		t.Fatalf("batched score calls = %d, want 1", repo.scoreCalls)
	}
}

func TestGetBoardBreaksTiesByUserID(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("perflab", "tie"), "", 0)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}

	assertNicknames(t, board, "Alpha", "Beta")
}

func TestGetBoardShowsTrackWhenPickEnabled(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("perflab", "p2"), "", 0)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}

	if got := board.Rows[0].Track; got != "throughput" {
		t.Fatalf("track = %q, want %q", got, "throughput")
	}
}

func TestGetBoardQuotaSummaryMarksCurrentUserRow(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("perflab", "p1"), "", 2)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}

	if !board.Rows[2].CurrentUser {
		t.Fatalf("board row %#v, want current user row flagged", board.Rows[2])
	}
	if board.Rows[0].CurrentUser {
		t.Fatalf("board row %#v, want non-current user row unflagged", board.Rows[0])
	}
	if board.Quota == nil {
		t.Fatal("Quota = nil, want summary for signed viewer")
	}
	if board.Quota.Daily != 3 || board.Quota.Used != 1 || board.Quota.Left != 2 {
		t.Fatalf("Quota = %#v, want daily=3 used=1 left=2", board.Quota)
	}
}

func TestGetBoardQuotaIsPerProblem(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("perflab", "p2"), "", 2)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}
	if board.Quota == nil || board.Quota.Daily != 5 || board.Quota.Used != 4 || board.Quota.Left != 1 {
		t.Fatalf("Quota = %#v, want p2's daily=5 used=4 left=1", board.Quota)
	}
	if want := []submissionsvc.ProblemRef{ref("perflab", "p2")}; !equalRefs(repo.quotaRefs, want) {
		t.Fatalf("quota usage queried for %v, want %v", repo.quotaRefs, want)
	}
}

func TestGetBoardOnlyIncludesEntriesOfTheRequestedProblem(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	p1, err := svc.GetBoard(context.Background(), ref("perflab", "p1"), "", 0)
	if err != nil {
		t.Fatalf("GetBoard(p1) error = %v", err)
	}
	// Dan/Eve are only on p2; Zed is on otherlab's p1.
	assertNicknames(t, p1, "Ada", "Cara", "Bob")

	p2, err := svc.GetBoard(context.Background(), ref("perflab", "p2"), "", 0)
	if err != nil {
		t.Fatalf("GetBoard(p2) error = %v", err)
	}
	assertNicknames(t, p2, "Dan", "Eve", "Bob")
	// Bob's p2 score comes from his p2 submission, not his p1 one.
	if got := p2.Rows[2].Scores[0]; got.MetricID != "throughput" || got.Value != 1.5 {
		t.Fatalf("Bob p2 score = %#v, want throughput=1.5", got)
	}
	// Bob picked "latency" on p2 only; p1 has no track column.
	if got := p2.Rows[2].Track; got != "latency" {
		t.Fatalf("Bob p2 track = %q, want latency", got)
	}

	other, err := svc.GetBoard(context.Background(), ref("otherlab", "p1"), "", 0)
	if err != nil {
		t.Fatalf("GetBoard(otherlab/p1) error = %v", err)
	}
	assertNicknames(t, other, "Zed")
}

func TestGetBoardRejectsMetricOfAnotherProblem(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	_, err := svc.GetBoard(context.Background(), ref("perflab", "p1"), "throughput", 0)
	if !errors.Is(err, ErrMetricNotFound) {
		t.Fatalf("GetBoard() error = %v, want ErrMetricNotFound", err)
	}
}

func TestGetBoardRejectsHiddenLabBeforeVisibility(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	_, err := svc.GetBoard(context.Background(), ref("hidden", "p1"), "", 0)
	if !errors.Is(err, ErrLabHidden) {
		t.Fatalf("GetBoard() error = %v, want ErrLabHidden", err)
	}
}

func TestGetBoardRejectsUnknownLab(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	_, err := svc.GetBoard(context.Background(), ref("missing", "p1"), "", 0)
	if !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("GetBoard() error = %v, want ErrLabNotFound", err)
	}
}

func TestGetBoardRejectsUnknownProblem(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	// "perflab" is a lab id, not a problem id.
	for _, problemID := range []string{"p9", "perflab"} {
		_, err := svc.GetBoard(context.Background(), ref("perflab", problemID), "", 0)
		if !errors.Is(err, ErrProblemNotFound) {
			t.Fatalf("GetBoard(%q) error = %v, want ErrProblemNotFound", problemID, err)
		}
	}
}

func TestGetBoardRankAllTrueAssignsRanksToAllUsers(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	// p2 has pick=true and rank_all defaults to true
	board, err := svc.GetBoard(context.Background(), ref("perflab", "p2"), "throughput", 0)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}

	if !board.RankAll {
		t.Fatal("Board.RankAll = false, want true")
	}
	if len(board.Rows) != 3 {
		t.Fatalf("len(rows) = %d, want 3", len(board.Rows))
	}
	// Everyone is ranked even though Bob selected the "latency" track
	for i, row := range board.Rows {
		if row.Rank != i+1 {
			t.Fatalf("row %d rank = %d, want %d", i, row.Rank, i+1)
		}
	}
}

func TestGetBoardRankAllFalseOnlyTrackMatchersGetRank(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	// p3 has pick=true, rank_all=false
	board, err := svc.GetBoard(context.Background(), ref("perflab", "p3"), "throughput", 0)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}

	if board.RankAll {
		t.Fatal("Board.RankAll = true, want false")
	}
	if len(board.Rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(board.Rows))
	}
	// Dan selected "throughput" → gets rank 1
	// Eve selected "latency" → rank 0 (no rank)
	if got := board.Rows[0]; got.Nickname != "Dan" || got.Rank != 1 {
		t.Fatalf("first row = %q rank %d, want Dan rank 1", got.Nickname, got.Rank)
	}
	if got := board.Rows[1]; got.Nickname != "Eve" || got.Rank != 0 {
		t.Fatalf("second row = %q rank %d, want Eve rank 0 (not ranked)", got.Nickname, got.Rank)
	}
}

func TestStandingsReturnsOneEntryPerProblemInOrder(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	got, err := svc.Standings(context.Background(), "perflab", 2)
	if err != nil {
		t.Fatalf("Standings() error = %v", err)
	}

	type want struct {
		problemID         string
		rank, ranked      int
		metricID          string
		value             float32
		daily, used, left int
	}
	wants := []want{
		{problemID: "p1", rank: 3, ranked: 3, metricID: "runtime_ms", value: 88, daily: 3, used: 1, left: 2},
		{problemID: "p2", rank: 3, ranked: 3, metricID: "throughput", value: 1.5, daily: 5, used: 4, left: 1},
		// Viewer has no p3 entry; rank_all=false leaves Eve unranked.
		{problemID: "p3", rank: 0, ranked: 1, daily: 4, used: 0, left: 4},
		{problemID: "tie", rank: 0, ranked: 2, daily: 2, used: 0, left: 2},
	}
	if len(got) != len(wants) {
		t.Fatalf("len(standings) = %d, want %d: %#v", len(got), len(wants), got)
	}
	for i, w := range wants {
		s := got[i]
		if s.ProblemID != w.problemID || s.Rank != w.rank || s.Ranked != w.ranked {
			t.Fatalf("standing[%d] = {%s rank=%d ranked=%d}, want {%s rank=%d ranked=%d}",
				i, s.ProblemID, s.Rank, s.Ranked, w.problemID, w.rank, w.ranked)
		}
		if w.metricID == "" {
			if s.Score != nil {
				t.Fatalf("standing[%d].Score = %#v, want nil for an absent viewer", i, s.Score)
			}
		} else if s.Score == nil || s.Score.MetricID != w.metricID || s.Score.Value != w.value {
			t.Fatalf("standing[%d].Score = %#v, want %s=%v", i, s.Score, w.metricID, w.value)
		}
		if s.Quota == nil || s.Quota.Daily != w.daily || s.Quota.Used != w.used || s.Quota.Left != w.left {
			t.Fatalf("standing[%d].Quota = %#v, want daily=%d used=%d left=%d", i, s.Quota, w.daily, w.used, w.left)
		}
	}
	wantRefs := []submissionsvc.ProblemRef{ref("perflab", "p1"), ref("perflab", "p2"), ref("perflab", "p3"), ref("perflab", "tie")}
	if !equalRefs(repo.quotaRefs, wantRefs) {
		t.Fatalf("quota usage queried for %v, want %v", repo.quotaRefs, wantRefs)
	}
}

func TestStandingsWithoutViewerOmitsQuota(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	got, err := svc.Standings(context.Background(), "perflab", 0)
	if err != nil {
		t.Fatalf("Standings() error = %v", err)
	}
	for _, s := range got {
		if s.Quota != nil || s.Score != nil || s.Rank != 0 {
			t.Fatalf("standing %#v, want no viewer data for anonymous viewer", s)
		}
	}
	if len(repo.quotaRefs) != 0 {
		t.Fatalf("quota usage queried for %v, want none", repo.quotaRefs)
	}
}

func TestStandingsRejectsHiddenAndUnknownLab(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	if _, err := svc.Standings(context.Background(), "hidden", 2); !errors.Is(err, ErrLabHidden) {
		t.Fatalf("Standings(hidden) error = %v, want ErrLabHidden", err)
	}
	if _, err := svc.Standings(context.Background(), "missing", 2); !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("Standings(missing) error = %v, want ErrLabNotFound", err)
	}
}

func assertNicknames(t *testing.T, board Board, want ...string) {
	t.Helper()
	got := make([]string, 0, len(board.Rows))
	for _, row := range board.Rows {
		got = append(got, row.Nickname)
	}
	if len(got) != len(want) {
		t.Fatalf("%s/%s nicknames = %v, want %v", board.LabID, board.ProblemID, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s/%s nicknames = %v, want %v", board.LabID, board.ProblemID, got, want)
		}
	}
}

func equalRefs(got, want []submissionsvc.ProblemRef) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func newTestService(repo *fakeRepository) *Service {
	svc := NewService(repo)
	svc.now = func() time.Time { return testNow }
	return svc
}

type quotaKey struct {
	userID int64
	ref    submissionsvc.ProblemRef
}

type fakeRepository struct {
	labs         map[string]sqlc.Labs
	problems     map[string][]sqlc.Problems
	users        map[int64]string
	board        []sqlc.Leaderboard
	scores       map[uuid.UUID][]sqlc.Scores
	profiles     []sqlc.ProblemProfiles
	quotaUsage   map[quotaKey]int64
	quotaRefs    []submissionsvc.ProblemRef
	ascCalls     int
	descCalls    int
	scoreCalls   int
	profileCalls int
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
free = ["build_failed"]
[[problem.metric]]
id = "runtime_ms"
name = "Runtime"
sort = "desc"
unit = "ms"
[[problem.metric]]
id = "latency_ms"
name = "Latency"
sort = "asc"
unit = "ms"
[problem.board]
rank_by = "runtime_ms"
pick = false

[[problem]]
id = "p2"
name = "Pick Sort"
[problem.submit]
files = ["main.py"]
[problem.eval]
image = "ghcr.io/labkit/p2:1"
[problem.quota]
daily = 5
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
id = "p3"
name = "Pick Sort Exclusive"
[problem.submit]
files = ["main.py"]
[problem.eval]
image = "ghcr.io/labkit/p3:1"
[problem.quota]
daily = 4
[[problem.metric]]
id = "throughput"
sort = "desc"
[[problem.metric]]
id = "latency"
sort = "asc"
[problem.board]
rank_by = "throughput"
pick = true
rank_all = false

[[problem]]
id = "tie"
name = "Tie Case"
[problem.submit]
files = ["main.py"]
[problem.eval]
image = "ghcr.io/labkit/tie:1"
[problem.quota]
daily = 2
[[problem.metric]]
id = "runtime_ms"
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
id = "runtime_ms"
sort = "desc"
`

const passLabTOML = `
[lab]
id = "passlab"
name = "Pass Lab"

[schedule]
visible = 2026-03-30T00:00:00Z
open = 2026-03-31T00:00:00Z
close = 2026-04-30T00:00:00Z

[[problem]]
id = "w1"
name = "Warmup"
[problem.submit]
files = ["kernel.c"]
[problem.eval]
image = "ghcr.io/labkit/w1:1"
[problem.quota]
daily = 20
[[problem.metric]]
id = "passed"
kind = "pass"
[[problem.metric]]
id = "speedup"
sort = "desc"
[problem.board]
rank_by = "passed"
`

const hiddenLabTOML = `
[lab]
id = "hidden"
name = "Hidden Lab"

[schedule]
visible = 2026-04-01T00:00:00Z
open = 2026-04-02T00:00:00Z
close = 2026-04-30T00:00:00Z

[[problem]]
id = "p1"
name = "Hidden Problem"
[problem.submit]
files = ["main.py"]
[problem.eval]
image = "ghcr.io/labkit/hidden:1"
[problem.quota]
daily = 3
[[problem.metric]]
id = "runtime_ms"
sort = "desc"
`

func newFakeRepository(t *testing.T) *fakeRepository {
	t.Helper()
	r := &fakeRepository{
		labs:     map[string]sqlc.Labs{},
		problems: map[string][]sqlc.Problems{},
		users: map[int64]string{
			1: "Ada", 2: "Bob", 3: "Cara", 4: "Dan", 5: "Eve", 6: "Alpha", 7: "Beta", 9: "Zed",
		},
		scores: map[uuid.UUID][]sqlc.Scores{},
		quotaUsage: map[quotaKey]int64{
			{2, ref("perflab", "p1")}:  1,
			{2, ref("perflab", "p2")}:  4,
			{2, ref("otherlab", "p1")}: 7,
		},
	}
	for _, doc := range []string{perfLabTOML, otherLabTOML, passLabTOML, hiddenLabTOML} {
		lab, problems := mustLabRows(t, doc)
		r.labs[lab.ID] = lab
		r.problems[lab.ID] = problems
	}

	at := func(h, m int) time.Time { return time.Date(2026, 3, 31, h, m, 0, 0, time.UTC) }
	r.addEntry("perflab", "p1", 1, "10000000-0000-7000-8000-000000000001", at(11, 0), map[string]float32{"runtime_ms": 92, "latency_ms": 50})
	r.addEntry("perflab", "p1", 2, "10000000-0000-7000-8000-000000000002", at(10, 0), map[string]float32{"runtime_ms": 88, "latency_ms": 40})
	r.addEntry("perflab", "p1", 3, "10000000-0000-7000-8000-000000000003", at(9, 0), map[string]float32{"runtime_ms": 88, "latency_ms": 35})
	r.addEntry("perflab", "p2", 4, "20000000-0000-7000-8000-000000000004", at(11, 30), map[string]float32{"throughput": 2.0, "latency": 1.2})
	r.addEntry("perflab", "p2", 5, "20000000-0000-7000-8000-000000000005", at(10, 30), map[string]float32{"throughput": 1.8, "latency": 1.0})
	r.addEntry("perflab", "p2", 2, "20000000-0000-7000-8000-000000000002", at(10, 45), map[string]float32{"throughput": 1.5, "latency": 0.9})
	r.addEntry("perflab", "p3", 4, "30000000-0000-7000-8000-000000000004", at(11, 30), map[string]float32{"throughput": 2.0, "latency": 1.2})
	r.addEntry("perflab", "p3", 5, "30000000-0000-7000-8000-000000000005", at(10, 30), map[string]float32{"throughput": 1.8, "latency": 1.0})
	r.addEntry("perflab", "tie", 7, "40000000-0000-7000-8000-000000000007", at(11, 15), map[string]float32{"runtime_ms": 90})
	r.addEntry("perflab", "tie", 6, "40000000-0000-7000-8000-000000000006", at(11, 15), map[string]float32{"runtime_ms": 90})
	// Cara is fastest but has not passed; Bob passed before Ada.
	r.addEntry("passlab", "w1", 1, "60000000-0000-7000-8000-000000000001", at(11, 0), map[string]float32{"passed": 1, "speedup": 2})
	r.addEntry("passlab", "w1", 2, "60000000-0000-7000-8000-000000000002", at(10, 0), map[string]float32{"passed": 1, "speedup": 1.5})
	r.addEntry("passlab", "w1", 3, "60000000-0000-7000-8000-000000000003", at(9, 0), map[string]float32{"passed": 0, "speedup": 9})
	r.addEntry("otherlab", "p1", 9, "50000000-0000-7000-8000-000000000009", at(11, 0), map[string]float32{"runtime_ms": 99})

	// Eve picks latency on p3 but throughput on p2 (listed later), so an
	// unfiltered profile lookup would rank her on p3.
	r.profiles = []sqlc.ProblemProfiles{
		{UserID: 4, LabID: "perflab", ProblemID: "p3", Track: text("throughput")},
		{UserID: 5, LabID: "perflab", ProblemID: "p3", Track: text("latency")},
		{UserID: 4, LabID: "perflab", ProblemID: "p2", Track: text("throughput")},
		{UserID: 5, LabID: "perflab", ProblemID: "p2", Track: text("throughput")},
		{UserID: 2, LabID: "perflab", ProblemID: "p2", Track: text("latency")},
	}
	return r
}

func (r *fakeRepository) addEntry(labID, problemID string, userID int64, id string, updatedAt time.Time, scores map[string]float32) {
	submissionID := uuid.MustParse(id)
	r.board = append(r.board, sqlc.Leaderboard{
		UserID:       userID,
		LabID:        labID,
		ProblemID:    problemID,
		SubmissionID: submissionID,
		UpdatedAt:    pgtype.Timestamptz{Time: updatedAt, Valid: true},
	})
	for metricID, value := range scores {
		r.scores[submissionID] = append(r.scores[submissionID], sqlc.Scores{SubmissionID: submissionID, MetricID: metricID, Value: value})
	}
}

func (r *fakeRepository) entries(labID, problemID string) []sqlc.Leaderboard {
	var out []sqlc.Leaderboard
	for _, row := range r.board {
		if row.LabID == labID && row.ProblemID == problemID {
			out = append(out, row)
		}
	}
	return out
}

func (r *fakeRepository) GetLab(_ context.Context, labID string) (sqlc.Labs, error) {
	row, ok := r.labs[labID]
	if !ok {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return row, nil
}

func (r *fakeRepository) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	return append([]sqlc.Problems(nil), r.problems[labID]...), nil
}

func (r *fakeRepository) CountSubmissionQuotaUsage(_ context.Context, userID int64, ref submissionsvc.ProblemRef, _, _ time.Time) (int64, error) {
	r.quotaRefs = append(r.quotaRefs, ref)
	return r.quotaUsage[quotaKey{userID, ref}], nil
}

func (r *fakeRepository) ListLeaderboardByProblemAndMetricAsc(_ context.Context, arg sqlc.ListLeaderboardByProblemAndMetricAscParams) ([]sqlc.ListLeaderboardByProblemAndMetricAscRow, error) {
	r.ascCalls++
	return r.boardRowsForMetric(arg.LabID, arg.ProblemID, arg.MetricID, false), nil
}

func (r *fakeRepository) ListLeaderboardByProblemAndMetricDesc(_ context.Context, arg sqlc.ListLeaderboardByProblemAndMetricDescParams) ([]sqlc.ListLeaderboardByProblemAndMetricDescRow, error) {
	r.descCalls++
	items := r.boardRowsForMetric(arg.LabID, arg.ProblemID, arg.MetricID, true)
	out := make([]sqlc.ListLeaderboardByProblemAndMetricDescRow, 0, len(items))
	for _, item := range items {
		out = append(out, sqlc.ListLeaderboardByProblemAndMetricDescRow(item))
	}
	return out, nil
}

func (r *fakeRepository) ListLateScoresByUserProblem(_ context.Context, arg sqlc.ListLateScoresByUserProblemParams) ([]sqlc.Scores, error) {
	var items []sqlc.Scores
	for _, row := range r.entries(arg.LabID, arg.ProblemID) {
		if row.Late && row.UserID == arg.UserID {
			items = append(items, r.scores[row.SubmissionID]...)
		}
	}
	return items, nil
}

func (r *fakeRepository) ListScoresByProblem(_ context.Context, arg sqlc.ListScoresByProblemParams) ([]sqlc.Scores, error) {
	r.scoreCalls++
	var items []sqlc.Scores
	for _, row := range r.entries(arg.LabID, arg.ProblemID) {
		items = append(items, r.scores[row.SubmissionID]...)
	}
	return items, nil
}

func (r *fakeRepository) ListProblemProfilesByProblem(_ context.Context, arg sqlc.ListProblemProfilesByProblemParams) ([]sqlc.ProblemProfiles, error) {
	r.profileCalls++
	var out []sqlc.ProblemProfiles
	for _, profile := range r.profiles {
		if profile.LabID == arg.LabID && profile.ProblemID == arg.ProblemID {
			out = append(out, profile)
		}
	}
	return out, nil
}

// boardRowsForMetric mirrors the SQL: leaderboard JOIN users JOIN scores on
// one metric, filtered by lab and problem.
func (r *fakeRepository) boardRowsForMetric(labID, problemID, metricID string, desc bool) []sqlc.ListLeaderboardByProblemAndMetricAscRow {
	var items []sqlc.ListLeaderboardByProblemAndMetricAscRow
	for _, row := range r.entries(labID, problemID) {
		if row.Late {
			continue
		}
		for _, score := range r.scores[row.SubmissionID] {
			if score.MetricID != metricID {
				continue
			}
			items = append(items, sqlc.ListLeaderboardByProblemAndMetricAscRow{
				UserID:       row.UserID,
				Nickname:     r.users[row.UserID],
				LabID:        row.LabID,
				ProblemID:    row.ProblemID,
				SubmissionID: row.SubmissionID,
				UpdatedAt:    row.UpdatedAt,
				MetricID:     metricID,
				Value:        score.Value,
			})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Value == items[j].Value {
			if desc {
				return items[i].UpdatedAt.Time.After(items[j].UpdatedAt.Time)
			}
			return items[i].UpdatedAt.Time.Before(items[j].UpdatedAt.Time)
		}
		if desc {
			return items[i].Value > items[j].Value
		}
		return items[i].Value < items[j].Value
	})
	return items
}

// mustLabRows parses a lab manifest and stores it the way the labs service
// does: the header on the lab row, each problem on its own row.
func mustLabRows(t *testing.T, doc string) (sqlc.Labs, []sqlc.Problems) {
	t.Helper()
	m, err := manifest.ParseLab([]byte(doc))
	if err != nil {
		t.Fatalf("parse lab: %v", err)
	}
	header, err := json.Marshal(m.Header())
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	lab := sqlc.Labs{ID: m.Lab.ID, Name: m.Lab.Name, Manifest: header}
	problems := make([]sqlc.Problems, 0, len(m.Problems))
	for i, p := range m.Problems {
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal problem %q: %v", p.ID, err)
		}
		problems = append(problems, sqlc.Problems{LabID: m.Lab.ID, ID: p.ID, Name: p.Name, Manifest: raw, Position: int32(i)})
	}
	return lab, problems
}

func text(v string) pgtype.Text {
	return pgtype.Text{String: v, Valid: true}
}

func TestGetBoardRanksAPassMetricByWhoPassedFirst(t *testing.T) {
	repo := newFakeRepository(t)
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("passlab", "w1"), "", 0)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}
	assertNicknames(t, board, "Bob", "Ada", "Cara")
	ranks := []int{board.Rows[0].Rank, board.Rows[1].Rank, board.Rows[2].Rank}
	if ranks[0] != 1 || ranks[1] != 2 || ranks[2] != 0 {
		t.Fatalf("ranks = %v, want [1 2 0]: only those who passed hold a place", ranks)
	}
	if board.Metrics[0].Kind != "pass" || board.Metrics[1].Kind != "" {
		t.Fatalf("metric kinds = %q, %q; want pass, empty", board.Metrics[0].Kind, board.Metrics[1].Kind)
	}
}

func TestLateResultIsReportedToItsOwnerButHoldsNoPlace(t *testing.T) {
	repo := newFakeRepository(t)
	at := time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)
	// Dan has only a late result, better than everyone on the board.
	repo.addEntry("perflab", "p1", 4, "10000000-0000-7000-8000-0000000000f4", at, map[string]float32{"runtime_ms": 999, "latency_ms": 1})
	repo.board[len(repo.board)-1].Late = true
	svc := newTestService(repo)

	board, err := svc.GetBoard(context.Background(), ref("perflab", "p1"), "", 4)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}
	if len(board.Rows) != 3 || board.Rows[0].Nickname != "Ada" {
		t.Fatalf("rows = %+v, want the three on-time entries", board.Rows)
	}
	if len(board.LateScores) != 2 || board.LateScores[0].Value != 999 {
		t.Fatalf("late scores = %+v, want Dan's late result", board.LateScores)
	}

	standings, err := svc.Standings(context.Background(), "perflab", 4)
	if err != nil {
		t.Fatalf("Standings() error = %v", err)
	}
	if s := standings[0]; s.Score != nil || s.Rank != 0 || s.LateScore == nil || s.LateScore.Value != 999 {
		t.Fatalf("p1 standing = %+v, want only a late score", s)
	}

	other, err := svc.GetBoard(context.Background(), ref("perflab", "p1"), "", 1)
	if err != nil {
		t.Fatalf("GetBoard() error = %v", err)
	}
	if other.LateScores != nil {
		t.Fatalf("Ada sees late scores %+v, want none", other.LateScores)
	}
}
