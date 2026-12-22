package db

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// The tests below use the seeded lab "lab-1" with problems "p-1" (position 0)
// and "p-2" (position 1); see resetTestDatabase.

func TestListProblemsByLabOrdersByPosition(t *testing.T) {
	ctx := context.Background()
	pool := openTestPool(t, ctx)
	resetTestDatabase(t, ctx, pool)
	store := New(pool)

	if _, err := store.CreateLab(ctx, sqlc.CreateLabParams{ID: "sorting", Name: "Sorting", Manifest: json.RawMessage(`{}`)}); err != nil {
		t.Fatalf("CreateLab() error = %v", err)
	}
	// Inserted neither in id order nor in position order.
	for _, p := range []struct {
		id       string
		position int32
	}{{"quick", 2}, {"merge", 0}, {"heap", 1}} {
		if _, err := store.CreateProblem(ctx, sqlc.CreateProblemParams{
			LabID: "sorting", ID: p.id, Name: p.id, Manifest: json.RawMessage(`{}`), Position: p.position,
		}); err != nil {
			t.Fatalf("CreateProblem(%q) error = %v", p.id, err)
		}
	}

	if got, want := problemIDs(t, ctx, store, "sorting"), []string{"merge", "heap", "quick"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListProblemsByLab() ids = %v, want %v", got, want)
	}
	if got, want := problemIDs(t, ctx, store, "lab-1"), []string{"p-1", "p-2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListProblemsByLab(lab-1) ids = %v, want %v", got, want)
	}

	// The (lab_id, position) key is checked at commit, so a reorder can swap
	// positions inside one transaction.
	err := WithTx(ctx, mustBegin(t, ctx, pool), func(s *Store) error {
		for _, p := range []struct {
			id       string
			position int32
		}{{"merge", 1}, {"heap", 0}} {
			if err := s.UpdateProblem(ctx, sqlc.UpdateProblemParams{
				LabID: "sorting", ID: p.id, Name: p.id, Manifest: json.RawMessage(`{}`), Position: p.position,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("swap positions in one transaction error = %v", err)
	}
	if got, want := problemIDs(t, ctx, store, "sorting"), []string{"heap", "merge", "quick"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListProblemsByLab() after swap ids = %v, want %v", got, want)
	}

	err = store.UpdateProblem(ctx, sqlc.UpdateProblemParams{
		LabID: "sorting", ID: "quick", Name: "quick", Manifest: json.RawMessage(`{}`), Position: 0,
	})
	assertPgError(t, err, "23505", "problems_lab_id_position_key")
}

func TestLeaderboardIsPerProblem(t *testing.T) {
	ctx := context.Background()
	pool := openTestPool(t, ctx)
	resetTestDatabase(t, ctx, pool)
	store := New(pool)

	p1First := createTestSubmission(t, ctx, store, "p-1", "p1-first")
	p1Second := createTestSubmission(t, ctx, store, "p-1", "p1-second")
	p2Only := createTestSubmission(t, ctx, store, "p-2", "p2-only")
	for _, s := range []struct {
		id    sqlc.Submissions
		value float32
	}{{p1First, 10}, {p1Second, 20}, {p2Only, 30}} {
		if err := store.CreateScore(ctx, sqlc.CreateScoreParams{SubmissionID: s.id.ID, MetricID: "runtime_ms", Value: s.value}); err != nil {
			t.Fatalf("CreateScore() error = %v", err)
		}
	}

	upsert := func(s sqlc.Submissions) {
		t.Helper()
		row, err := store.UpsertLeaderboardEntry(ctx, sqlc.UpsertLeaderboardEntryParams{
			UserID: s.UserID, LabID: s.LabID, ProblemID: s.ProblemID, SubmissionID: s.ID,
		})
		if err != nil {
			t.Fatalf("UpsertLeaderboardEntry(%s) error = %v", s.ProblemID, err)
		}
		if row.ProblemID != s.ProblemID || row.SubmissionID != s.ID {
			t.Fatalf("UpsertLeaderboardEntry() row = %+v, want problem %q submission %v", row, s.ProblemID, s.ID)
		}
	}
	upsert(p1First)
	upsert(p2Only)
	// Replaces the p-1 entry and must leave the p-2 entry of the same user.
	upsert(p1Second)

	board := func(problemID string) []sqlc.Leaderboard {
		t.Helper()
		rows, err := store.ListLeaderboardByProblem(ctx, sqlc.ListLeaderboardByProblemParams{LabID: "lab-1", ProblemID: problemID})
		if err != nil {
			t.Fatalf("ListLeaderboardByProblem(%s) error = %v", problemID, err)
		}
		return rows
	}
	if rows := board("p-1"); len(rows) != 1 || rows[0].SubmissionID != p1Second.ID || rows[0].ProblemID != "p-1" {
		t.Fatalf("p-1 leaderboard = %+v, want only %v", rows, p1Second.ID)
	}
	if rows := board("p-2"); len(rows) != 1 || rows[0].SubmissionID != p2Only.ID || rows[0].ProblemID != "p-2" {
		t.Fatalf("p-2 leaderboard = %+v, want only %v", rows, p2Only.ID)
	}

	ranked, err := store.ListLeaderboardByProblemAndMetricAsc(ctx, sqlc.ListLeaderboardByProblemAndMetricAscParams{
		LabID: "lab-1", ProblemID: "p-2", MetricID: "runtime_ms",
	})
	if err != nil {
		t.Fatalf("ListLeaderboardByProblemAndMetricAsc() error = %v", err)
	}
	if len(ranked) != 1 || ranked[0].SubmissionID != p2Only.ID || ranked[0].Value != 30 {
		t.Fatalf("p-2 ranked = %+v, want only %v with 30", ranked, p2Only.ID)
	}
	rankedDesc, err := store.ListLeaderboardByProblemAndMetricDesc(ctx, sqlc.ListLeaderboardByProblemAndMetricDescParams{
		LabID: "lab-1", ProblemID: "p-1", MetricID: "runtime_ms",
	})
	if err != nil {
		t.Fatalf("ListLeaderboardByProblemAndMetricDesc() error = %v", err)
	}
	if len(rankedDesc) != 1 || rankedDesc[0].SubmissionID != p1Second.ID || rankedDesc[0].Value != 20 {
		t.Fatalf("p-1 ranked = %+v, want only %v with 20", rankedDesc, p1Second.ID)
	}

	scores, err := store.ListScoresByProblem(ctx, sqlc.ListScoresByProblemParams{LabID: "lab-1", ProblemID: "p-1"})
	if err != nil {
		t.Fatalf("ListScoresByProblem() error = %v", err)
	}
	if len(scores) != 1 || scores[0].SubmissionID != p1Second.ID {
		t.Fatalf("p-1 scores = %+v, want only the leaderboard submission %v", scores, p1Second.ID)
	}

	if _, err := store.UpsertLeaderboardEntry(ctx, sqlc.UpsertLeaderboardEntryParams{
		UserID: 1, LabID: "lab-1", ProblemID: "missing", SubmissionID: p1First.ID,
	}); err == nil {
		t.Fatal("UpsertLeaderboardEntry() for an unknown problem error = nil, want foreign key violation")
	}
}

func TestLateLeaderboardEntryStaysApart(t *testing.T) {
	ctx := context.Background()
	pool := openTestPool(t, ctx)
	resetTestDatabase(t, ctx, pool)
	store := New(pool)

	key := sqlc.GetLeaderboardMetricValueParams{UserID: 1, LabID: "lab-1", ProblemID: "p-1", MetricID: "runtime_ms"}
	for _, late := range []bool{false, true} {
		s, err := store.CreateSubmission(ctx, sqlc.CreateSubmissionParams{
			UserID: 1, LabID: "lab-1", ProblemID: "p-1", KeyID: pgtype.Int8{Int64: 1, Valid: true},
			ArtifactKey: "a", ContentHash: "h", Status: "done", Source: "cli", Late: late,
		})
		if err != nil {
			t.Fatalf("CreateSubmission() error = %v", err)
		}
		if s.Late != late || !s.SubmittedAt.Valid {
			t.Fatalf("submission late = %v submitted_at = %v, want %v and a time", s.Late, s.SubmittedAt, late)
		}
		value := float32(10)
		if late {
			value = 99
		}
		if err := store.CreateScore(ctx, sqlc.CreateScoreParams{SubmissionID: s.ID, MetricID: "runtime_ms", Value: value}); err != nil {
			t.Fatalf("CreateScore() error = %v", err)
		}
		if _, err := store.UpsertLeaderboardEntry(ctx, sqlc.UpsertLeaderboardEntryParams{
			UserID: 1, LabID: "lab-1", ProblemID: "p-1", SubmissionID: s.ID, Late: late,
		}); err != nil {
			t.Fatalf("UpsertLeaderboardEntry() error = %v", err)
		}
		key.Late = late
		if got, err := store.GetLeaderboardMetricValue(ctx, key); err != nil || got != value {
			t.Fatalf("GetLeaderboardMetricValue(late=%v) = %v, %v, want %v", late, got, err, value)
		}
	}

	ranked, err := store.ListLeaderboardByProblemAndMetricDesc(ctx, sqlc.ListLeaderboardByProblemAndMetricDescParams{LabID: "lab-1", ProblemID: "p-1", MetricID: "runtime_ms"})
	if err != nil || len(ranked) != 1 || ranked[0].Value != 10 {
		t.Fatalf("ranked = %+v, %v, want only the on-time entry", ranked, err)
	}
	all, err := store.ListLeaderboardByProblem(ctx, sqlc.ListLeaderboardByProblemParams{LabID: "lab-1", ProblemID: "p-1"})
	if err != nil || len(all) != 2 {
		t.Fatalf("all entries = %+v, %v, want both", all, err)
	}
	scores, err := store.ListLateScoresByUserProblem(ctx, sqlc.ListLateScoresByUserProblemParams{UserID: 1, LabID: "lab-1", ProblemID: "p-1"})
	if err != nil || len(scores) != 1 || scores[0].Value != 99 {
		t.Fatalf("late scores = %+v, %v, want 99", scores, err)
	}
	times, err := store.ListSubmittedAtByProblem(ctx, sqlc.ListSubmittedAtByProblemParams{LabID: "lab-1", ProblemID: "p-1"})
	if err != nil || len(times) != 2 {
		t.Fatalf("submission times = %+v, %v, want both", times, err)
	}
}

func TestCountSubmissionQuotaUsageIsPerProblem(t *testing.T) {
	ctx := context.Background()
	pool := openTestPool(t, ctx)
	resetTestDatabase(t, ctx, pool)
	store := New(pool)

	createTestSubmission(t, ctx, store, "p-1", "a")
	createTestSubmission(t, ctx, store, "p-1", "b")
	createTestSubmission(t, ctx, store, "p-2", "c")

	now := time.Now()
	count := func(problemID string) int64 {
		t.Helper()
		n, err := store.CountSubmissionQuotaUsage(ctx, sqlc.CountSubmissionQuotaUsageParams{
			UserID:      1,
			LabID:       "lab-1",
			ProblemID:   problemID,
			CreatedAt:   pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true},
			CreatedAt_2: pgtype.Timestamptz{Time: now.Add(time.Hour), Valid: true},
		})
		if err != nil {
			t.Fatalf("CountSubmissionQuotaUsage(%s) error = %v", problemID, err)
		}
		return n
	}
	if got := count("p-1"); got != 2 {
		t.Fatalf("p-1 usage = %d, want 2", got)
	}
	if got := count("p-2"); got != 1 {
		t.Fatalf("p-2 usage = %d, want 1", got)
	}

	reset, err := store.AdminResetProblemQuotaToday(ctx, sqlc.AdminResetProblemQuotaTodayParams{
		LabID:     "lab-1",
		ProblemID: "p-1",
		CreatedAt: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatalf("AdminResetProblemQuotaToday() error = %v", err)
	}
	if reset != 2 {
		t.Fatalf("AdminResetProblemQuotaToday() rows = %d, want 2", reset)
	}
	if got := count("p-1"); got != 0 {
		t.Fatalf("p-1 usage after reset = %d, want 0", got)
	}
	if got := count("p-2"); got != 1 {
		t.Fatalf("p-2 usage after p-1 reset = %d, want 1", got)
	}
}

func TestBonusQuotaIsPerProblem(t *testing.T) {
	ctx := context.Background()
	pool := openTestPool(t, ctx)
	resetTestDatabase(t, ctx, pool)
	store := New(pool)

	// User 1 has submitted to both problems; user 2 only to p-2.
	createTestSubmission(t, ctx, store, "p-1", "u1-p1")
	createTestSubmission(t, ctx, store, "p-2", "u1-p2")
	if _, err := pool.Exec(ctx, `INSERT INTO users (student_id) VALUES ('s7654321')`); err != nil {
		t.Fatalf("insert user 2 error = %v", err)
	}
	if _, err := store.CreateSubmission(ctx, sqlc.CreateSubmissionParams{
		UserID: 2, LabID: "lab-1", ProblemID: "p-2", ArtifactKey: "u2-p2", ContentHash: "u2-p2", Status: "queued", Source: "web",
	}); err != nil {
		t.Fatalf("CreateSubmission(user 2) error = %v", err)
	}

	participants := func(problemID string) int64 {
		t.Helper()
		n, err := store.CountProblemParticipants(ctx, sqlc.CountProblemParticipantsParams{LabID: "lab-1", ProblemID: problemID})
		if err != nil {
			t.Fatalf("CountProblemParticipants(%s) error = %v", problemID, err)
		}
		return n
	}
	if got := participants("p-1"); got != 1 {
		t.Fatalf("p-1 participants = %d, want 1", got)
	}
	if got := participants("p-2"); got != 2 {
		t.Fatalf("p-2 participants = %d, want 2", got)
	}

	adjust := func(problemID string, delta int32) int64 {
		t.Helper()
		n, err := store.AdjustBonusQuotaForProblem(ctx, sqlc.AdjustBonusQuotaForProblemParams{LabID: "lab-1", ProblemID: problemID, Delta: delta})
		if err != nil {
			t.Fatalf("AdjustBonusQuotaForProblem(%s, %d) error = %v", problemID, delta, err)
		}
		return n
	}
	remaining := func(userID int64, problemID string) int32 {
		t.Helper()
		n, err := store.GetBonusQuota(ctx, sqlc.GetBonusQuotaParams{UserID: userID, LabID: "lab-1", ProblemID: problemID})
		if err != nil {
			t.Fatalf("GetBonusQuota(user %d, %s) error = %v", userID, problemID, err)
		}
		return n
	}

	if got := adjust("p-1", 2); got != 1 {
		t.Fatalf("AdjustBonusQuotaForProblem(p-1) rows = %d, want 1", got)
	}
	if _, err := store.GetBonusQuota(ctx, sqlc.GetBonusQuotaParams{UserID: 1, LabID: "lab-1", ProblemID: "p-2"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetBonusQuota(user 1, p-2) before any p-2 grant error = %v, want ErrNoRows", err)
	}
	if got := adjust("p-2", 1); got != 2 {
		t.Fatalf("AdjustBonusQuotaForProblem(p-2) rows = %d, want 2", got)
	}
	if got := remaining(1, "p-1"); got != 2 {
		t.Fatalf("user 1 p-1 remaining = %d, want 2", got)
	}
	if got := remaining(1, "p-2"); got != 1 {
		t.Fatalf("user 1 p-2 remaining = %d, want 1", got)
	}

	consumed, err := store.ConsumeBonusQuota(ctx, sqlc.ConsumeBonusQuotaParams{UserID: 1, LabID: "lab-1", ProblemID: "p-1"})
	if err != nil {
		t.Fatalf("ConsumeBonusQuota(p-1) error = %v", err)
	}
	if consumed != 1 {
		t.Fatalf("ConsumeBonusQuota(p-1) remaining = %d, want 1", consumed)
	}
	if got := remaining(1, "p-2"); got != 1 {
		t.Fatalf("user 1 p-2 remaining after consuming p-1 = %d, want 1", got)
	}

	// A bonus submission to p-2 that is refunded credits p-2 only.
	bonus, err := store.CreateBonusSubmission(ctx, sqlc.CreateBonusSubmissionParams{
		UserID: 1, LabID: "lab-1", ProblemID: "p-2", KeyID: pgtype.Int8{Int64: 1, Valid: true},
		ArtifactKey: "bonus", ContentHash: "bonus", Status: "queued", Source: "cli",
	})
	if err != nil {
		t.Fatalf("CreateBonusSubmission() error = %v", err)
	}
	if n, err := store.RefundBonusSubmission(ctx, bonus.ID); err != nil || n != 1 {
		t.Fatalf("RefundBonusSubmission() = %d, %v; want 1, nil", n, err)
	}
	if n, err := store.RefundBonusSubmission(ctx, bonus.ID); err != nil || n != 0 {
		t.Fatalf("second RefundBonusSubmission() = %d, %v; want 0, nil", n, err)
	}
	if got := remaining(1, "p-2"); got != 2 {
		t.Fatalf("user 1 p-2 remaining after refund = %d, want 2", got)
	}
	if got := remaining(1, "p-1"); got != 1 {
		t.Fatalf("user 1 p-1 remaining after p-2 refund = %d, want 1", got)
	}

	reset, err := store.ResetBonusQuotaForProblem(ctx, sqlc.ResetBonusQuotaForProblemParams{LabID: "lab-1", ProblemID: "p-1"})
	if err != nil {
		t.Fatalf("ResetBonusQuotaForProblem(p-1) error = %v", err)
	}
	if reset != 1 {
		t.Fatalf("ResetBonusQuotaForProblem(p-1) rows = %d, want 1", reset)
	}
	if got := remaining(1, "p-1"); got != 0 {
		t.Fatalf("user 1 p-1 remaining after reset = %d, want 0", got)
	}
	if _, err := store.ConsumeBonusQuota(ctx, sqlc.ConsumeBonusQuotaParams{UserID: 1, LabID: "lab-1", ProblemID: "p-1"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("ConsumeBonusQuota(p-1) with nothing left error = %v, want ErrNoRows", err)
	}
	if got := remaining(1, "p-2"); got != 2 {
		t.Fatalf("user 1 p-2 remaining after p-1 reset = %d, want 2", got)
	}
	if got := remaining(2, "p-2"); got != 1 {
		t.Fatalf("user 2 p-2 remaining = %d, want 1", got)
	}
}

func TestDeleteProblem(t *testing.T) {
	ctx := context.Background()
	pool := openTestPool(t, ctx)
	resetTestDatabase(t, ctx, pool)
	store := New(pool)

	createTestSubmission(t, ctx, store, "p-2", "only-p2")

	has := func(problemID string) bool {
		t.Helper()
		ok, err := store.ProblemHasSubmissions(ctx, sqlc.ProblemHasSubmissionsParams{LabID: "lab-1", ProblemID: problemID})
		if err != nil {
			t.Fatalf("ProblemHasSubmissions(%s) error = %v", problemID, err)
		}
		return ok
	}
	if has("p-1") {
		t.Fatal("ProblemHasSubmissions(p-1) = true, want false")
	}
	if !has("p-2") {
		t.Fatal("ProblemHasSubmissions(p-2) = false, want true")
	}

	// p-1 has a track choice and a bonus grant but no submissions.
	if _, err := store.UpsertProblemProfileTrack(ctx, sqlc.UpsertProblemProfileTrackParams{
		UserID: 1, LabID: "lab-1", ProblemID: "p-1", Track: pgtype.Text{String: "fast", Valid: true},
	}); err != nil {
		t.Fatalf("UpsertProblemProfileTrack() error = %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_problem_bonus_quota (user_id, lab_id, problem_id, remaining) VALUES (1, 'lab-1', 'p-1', 3)`); err != nil {
		t.Fatalf("seed bonus quota error = %v", err)
	}

	err := store.DeleteProblem(ctx, sqlc.DeleteProblemParams{LabID: "lab-1", ID: "p-1"})
	assertPgError(t, err, "23503", "problem_profiles_problem_fkey")

	if err := store.DeleteProblemProfiles(ctx, sqlc.DeleteProblemProfilesParams{LabID: "lab-1", ProblemID: "p-1"}); err != nil {
		t.Fatalf("DeleteProblemProfiles() error = %v", err)
	}
	if err := store.DeleteProblemBonusQuota(ctx, sqlc.DeleteProblemBonusQuotaParams{LabID: "lab-1", ProblemID: "p-1"}); err != nil {
		t.Fatalf("DeleteProblemBonusQuota() error = %v", err)
	}
	if err := store.DeleteProblem(ctx, sqlc.DeleteProblemParams{LabID: "lab-1", ID: "p-1"}); err != nil {
		t.Fatalf("DeleteProblem(p-1) error = %v", err)
	}
	if _, err := store.GetProblem(ctx, sqlc.GetProblemParams{LabID: "lab-1", ID: "p-1"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetProblem(p-1) after delete error = %v, want ErrNoRows", err)
	}
	if got, want := problemIDs(t, ctx, store, "lab-1"), []string{"p-2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListProblemsByLab() after delete = %v, want %v", got, want)
	}

	// A problem with submissions cannot be deleted.
	err = store.DeleteProblem(ctx, sqlc.DeleteProblemParams{LabID: "lab-1", ID: "p-2"})
	assertPgError(t, err, "23503", "submissions_problem_fkey")
}

const roundTripLab = `
[lab]
id = "perflab"
name = "Perf Lab"
description = "## Intro"

[schedule]
visible = 2026-12-01T00:00:00Z
open    = 2026-12-02T00:00:00Z
close   = 2026-12-21T23:59:00Z

[[problem]]
id = "edge"
name = "Edge Detection"
description = "Detect edges."

[problem.submit]
files = ["kernel.c", "notes.md"]
max_size = "256KB"

[problem.eval]
image = "labkit-perf-edge:2026"
timeout = 120

[problem.quota]
daily = 10
free = ["build_failed", "rejected"]

[[problem.metric]]
id = "speedup"
name = "Speedup"
sort = "desc"
unit = "x"

[[problem.metric]]
id = "runtime_ms"
sort = "asc"
unit = "ms"

[problem.board]
rank_by = "runtime_ms"
pick = true
rank_all = false

[[problem]]
id = "query"
name = "Range Query"

[problem.submit]
files = ["query.c"]

[problem.eval]
image = "labkit-perf-query:2026"

[problem.quota]
daily = 5

[[problem.metric]]
id = "speedup"
sort = "desc"

[problem.schedule]
open = 2026-12-09T00:00:00Z
`

func TestLoadLabRoundTripsRowsWrittenThroughQueries(t *testing.T) {
	ctx := context.Background()
	pool := openTestPool(t, ctx)
	resetTestDatabase(t, ctx, pool)
	store := New(pool)

	want, err := manifest.ParseLab([]byte(roundTripLab))
	if err != nil {
		t.Fatalf("ParseLab() error = %v", err)
	}

	// Stored the way the labs service stores an imported lab.
	header, err := json.Marshal(want.Header())
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	if _, err := store.CreateLab(ctx, sqlc.CreateLabParams{ID: want.Lab.ID, Name: want.Lab.Name, Manifest: header}); err != nil {
		t.Fatalf("CreateLab() error = %v", err)
	}
	// Inserted last-first so that only position gives the authored order.
	for i := len(want.Problems) - 1; i >= 0; i-- {
		p := want.Problems[i]
		stored, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal problem %q: %v", p.ID, err)
		}
		if _, err := store.CreateProblem(ctx, sqlc.CreateProblemParams{
			LabID: want.Lab.ID, ID: p.ID, Name: p.Name, Manifest: stored, Position: int32(i),
		}); err != nil {
			t.Fatalf("CreateProblem(%q) error = %v", p.ID, err)
		}
	}

	row, got, err := LoadLab(ctx, store, "perflab")
	if err != nil {
		t.Fatalf("LoadLab() error = %v", err)
	}
	if row.ID != "perflab" || row.Name != "Perf Lab" {
		t.Fatalf("LoadLab() row = %q/%q, want perflab/Perf Lab", row.ID, row.Name)
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Fatalf("LoadLab() manifest differs from the parsed one\n got: %s\nwant: %s", gotJSON, wantJSON)
	}

	if _, _, err := LoadLab(ctx, store, "no-such-lab"); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("LoadLab(no-such-lab) error = %v, want ErrNoRows", err)
	}
}

func TestAssembleLabRejectsPascalCaseProblemKeys(t *testing.T) {
	header := json.RawMessage(`{"lab":{"id":"sorting","name":"Sorting Lab","description":""},` +
		`"schedule":{"visible":"2026-01-01T00:00:00Z","open":"2026-01-02T00:00:00Z","close":"2026-06-01T00:00:00Z"}}`)
	valid := `{"id":"merge","name":"Merge","description":"",` +
		`"submit":{"files":["main.c"],"max_size":"256KB"},"eval":{"image":"img:1","timeout":120},` +
		`"quota":{"daily":3,"free":[]},"metrics":[{"id":"runtime_ms","name":"Runtime","sort":"asc","unit":"ms"}],` +
		`"board":{"rank_by":"runtime_ms","pick":false,"rank_all":null},"schedule":{}}`

	lab := sqlc.Labs{ID: "sorting", Name: "Sorting Lab", Manifest: header}
	problem := func(raw string) []sqlc.Problems {
		return []sqlc.Problems{{LabID: "sorting", ID: "merge", Name: "Merge", Manifest: json.RawMessage(raw)}}
	}

	if _, err := AssembleLab(lab, problem(valid)); err != nil {
		t.Fatalf("AssembleLab(valid) error = %v", err)
	}

	// A problem document whose key still has the old Go field name. A
	// case-only difference ("Files" for "files") is accepted by encoding/json,
	// so the key used here differs by more than case.
	pascal := strings.Replace(valid, `"max_size"`, `"MaxSize"`, 1)
	_, err := AssembleLab(lab, problem(pascal))
	if err == nil {
		t.Fatal("AssembleLab(PascalCase key) error = nil, want unknown field error")
	}
	for _, want := range []string{`lab "sorting" problem "merge"`, `unknown field "MaxSize"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("AssembleLab(PascalCase key) error = %v, want it to mention %s", err, want)
		}
	}

	// An unmigrated whole-lab document on the lab row.
	old := sqlc.Labs{ID: "sorting", Name: "Sorting Lab", Manifest: json.RawMessage(
		`{"Lab":{"ID":"sorting","Name":"Sorting Lab","Tags":{}},"Submit":{"Files":["main.c"],"MaxSize":"256KB"}}`)}
	if _, err := AssembleLab(old, problem(valid)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("AssembleLab(old lab document) error = %v, want unknown field error", err)
	}
}

func TestAssembleLabRejectsProblemOfAnotherLab(t *testing.T) {
	lab := sqlc.Labs{ID: "sorting", Manifest: json.RawMessage(`{"lab":{"id":"sorting","name":"S","description":""},"schedule":{}}`)}
	_, err := AssembleLab(lab, []sqlc.Problems{{LabID: "other", ID: "merge", Manifest: json.RawMessage(`{}`)}})
	if err == nil || !strings.Contains(err.Error(), `problem "merge" belongs to lab "other"`) {
		t.Fatalf("AssembleLab() error = %v, want foreign problem error", err)
	}
}

func createTestSubmission(t *testing.T, ctx context.Context, store *Store, problemID, hash string) sqlc.Submissions {
	t.Helper()

	row, err := store.CreateSubmission(ctx, sqlc.CreateSubmissionParams{
		UserID:      1,
		LabID:       "lab-1",
		ProblemID:   problemID,
		KeyID:       pgtype.Int8{Int64: 1, Valid: true},
		ArtifactKey: "lab-1/" + problemID + "/" + hash + ".tar.gz",
		ContentHash: hash,
		Status:      "queued",
		Source:      "cli",
	})
	if err != nil {
		t.Fatalf("CreateSubmission(%s, %s) error = %v", problemID, hash, err)
	}
	return row
}

func problemIDs(t *testing.T, ctx context.Context, store *Store, labID string) []string {
	t.Helper()

	rows, err := store.ListProblemsByLab(ctx, labID)
	if err != nil {
		t.Fatalf("ListProblemsByLab(%s) error = %v", labID, err)
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids
}

func mustBegin(t *testing.T, ctx context.Context, pool interface {
	Begin(context.Context) (pgx.Tx, error)
}) pgx.Tx {
	t.Helper()

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin() error = %v", err)
	}
	return tx
}

func assertPgError(t *testing.T, err error, code, constraint string) {
	t.Helper()

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Fatalf("error = %v, want postgres error %s on %s", err, code, constraint)
	}
	if pgErr.Code != code || pgErr.ConstraintName != constraint {
		t.Fatalf("postgres error = %s on %q (%s), want %s on %q", pgErr.Code, pgErr.ConstraintName, pgErr.Message, code, constraint)
	}
}
