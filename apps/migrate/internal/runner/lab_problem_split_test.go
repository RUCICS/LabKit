package runner

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
)

// Manifests as version 14 stored them: json.Marshal of the old
// the old manifest.Manifest struct, which had no json tags and so used Go field names.
const (
	// sortingV14 is the common shape: rank_by is the first metric and
	// rank_all follows pick, so normalization alone would reproduce both.
	sortingV14 = `{"Lab":{"ID":"sorting","Name":"Sorting Lab","Tags":{}},` +
		`"Submit":{"Files":["main.c"],"MaxSize":"256KB"},` +
		`"Eval":{"Image":"img:1","Timeout":120},` +
		`"Quota":{"Daily":3,"Free":["build_failed"]},` +
		`"Metrics":[{"ID":"runtime_ms","Name":"Runtime","Sort":"asc","Unit":"ms"},{"ID":"lat","Name":"lat","Sort":"desc","Unit":""}],` +
		`"Board":{"RankBy":"runtime_ms","Pick":true,"RankAll":true},` +
		`"Schedule":{"Visible":"2026-01-01T00:00:00Z","Open":"2026-01-02T00:00:00Z","Close":"2026-06-01T00:00:00Z"}}`
	// heapV14 has values normalization would not produce: rank_by is the
	// second metric, rank_all is false, free is null, and a time carries an
	// offset.
	heapV14 = `{"Lab":{"ID":"heap","Name":"Heap Lab","Tags":{"term":"2026sp"}},` +
		`"Submit":{"Files":["heap.c","heap.h"],"MaxSize":"1MB"},` +
		`"Eval":{"Image":"img:2","Timeout":300},` +
		`"Quota":{"Daily":5,"Free":null},` +
		`"Metrics":[{"ID":"ops","Name":"Operations per second","Sort":"desc","Unit":"op/s"},{"ID":"mem_kb","Name":"Memory","Sort":"asc","Unit":"KB"}],` +
		`"Board":{"RankBy":"mem_kb","Pick":false,"RankAll":false},` +
		`"Schedule":{"Visible":"2026-02-01T00:00:00Z","Open":"2026-02-01T00:00:00Z","Close":"2026-03-01T23:59:59+08:00"}}`
)

var seededSubmissionID = uuid.MustParse("0190f0a0-0000-7000-8000-000000000001")

func TestLabProblemSplitCarriesVersion14Data(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := openTestEnv(t)
	r := migrateToVersion(t, ctx, env, 14)
	seedVersion14(t, ctx, env)

	if err := r.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}
	assertVersion(t, ctx, r, 15)

	q := sqlc.New(env.pool)
	for _, want := range []*manifest.LabManifest{wantSortingLab(t), wantHeapLab(t)} {
		row, got, err := dbpkg.LoadLab(ctx, q, want.Lab.ID)
		if err != nil {
			t.Fatalf("LoadLab(%q) error = %v", want.Lab.ID, err)
		}
		if row.Name != want.Lab.Name {
			t.Fatalf("lab %q name = %q, want %q", want.Lab.ID, row.Name, want.Lab.Name)
		}
		if !reflect.DeepEqual(got, want) {
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			t.Fatalf("lab %q after migration differs from the version 14 manifest\n got: %s\nwant: %s", want.Lab.ID, gotJSON, wantJSON)
		}
	}

	// Rows that pointed at lab X now point at problem (X, X).
	for _, table := range []string{"submissions", "leaderboard", "problem_profiles", "user_problem_bonus_quota"} {
		var problemID string
		if err := env.pool.QueryRow(ctx, `SELECT problem_id FROM `+table+` WHERE lab_id = 'sorting'`).Scan(&problemID); err != nil {
			t.Fatalf("read %s.problem_id error = %v", table, err)
		}
		if problemID != "sorting" {
			t.Fatalf("%s.problem_id = %q, want %q", table, problemID, "sorting")
		}
	}

	submission, err := q.GetSubmission(ctx, seededSubmissionID)
	if err != nil {
		t.Fatalf("GetSubmission() error = %v", err)
	}
	if submission.LabID != "sorting" || submission.ProblemID != "sorting" || submission.QuotaState != "bonus" || submission.Verdict.String != "scored" {
		t.Fatalf("submission = %+v, want sorting/sorting scored bonus", submission)
	}
	board, err := q.ListLeaderboardByProblemAndMetricAsc(ctx, sqlc.ListLeaderboardByProblemAndMetricAscParams{
		LabID: "sorting", ProblemID: "sorting", MetricID: "runtime_ms",
	})
	if err != nil {
		t.Fatalf("ListLeaderboardByProblemAndMetricAsc() error = %v", err)
	}
	if len(board) != 1 || board[0].SubmissionID != seededSubmissionID || board[0].Value != 12.5 || board[0].Nickname != "Alice" {
		t.Fatalf("leaderboard = %+v, want Alice's submission with 12.5", board)
	}
	profiles, err := q.ListProblemProfilesByProblem(ctx, sqlc.ListProblemProfilesByProblemParams{LabID: "sorting", ProblemID: "sorting"})
	if err != nil {
		t.Fatalf("ListProblemProfilesByProblem() error = %v", err)
	}
	if len(profiles) != 1 || profiles[0].Track.String != "fast" {
		t.Fatalf("problem profiles = %+v, want one with track fast", profiles)
	}
	remaining, err := q.GetBonusQuota(ctx, sqlc.GetBonusQuotaParams{UserID: 1, LabID: "sorting", ProblemID: "sorting"})
	if err != nil {
		t.Fatalf("GetBonusQuota() error = %v", err)
	}
	if remaining != 2 {
		t.Fatalf("bonus remaining = %d, want 2", remaining)
	}
	grade, err := q.GetFinalGrade(ctx, sqlc.GetFinalGradeParams{LabID: "sorting", StudentID: "2026000001"})
	if err != nil {
		t.Fatalf("GetFinalGrade() error = %v", err)
	}
	if grade.Total.String != "92" {
		t.Fatalf("final grade total = %q, want 92", grade.Total.String)
	}
}

func TestLabProblemSplitDownRestoresSingleProblemLabs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := openTestEnv(t)
	r := migrateToVersion(t, ctx, env, 14)
	seedVersion14(t, ctx, env)
	if err := r.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	migrateOnce(t, r, 14)
	assertVersion(t, ctx, r, 14)

	// The common-shape manifest comes back unchanged.
	var same bool
	if err := env.pool.QueryRow(ctx, `SELECT manifest = $1::jsonb FROM labs WHERE id = 'sorting'`, sortingV14).Scan(&same); err != nil {
		t.Fatalf("compare restored manifest error = %v", err)
	}
	if !same {
		var restored string
		_ = env.pool.QueryRow(ctx, `SELECT manifest::text FROM labs WHERE id = 'sorting'`).Scan(&restored)
		t.Fatalf("restored manifest = %s, want %s", restored, sortingV14)
	}
	var leaderboardLab, bonusLab string
	if err := env.pool.QueryRow(ctx, `SELECT lab_id FROM leaderboard WHERE submission_id = $1`, seededSubmissionID).Scan(&leaderboardLab); err != nil {
		t.Fatalf("read restored leaderboard error = %v", err)
	}
	if err := env.pool.QueryRow(ctx, `SELECT lab_id FROM user_lab_bonus_quota WHERE user_id = 1`).Scan(&bonusLab); err != nil {
		t.Fatalf("read restored bonus quota error = %v", err)
	}
	if leaderboardLab != "sorting" || bonusLab != "sorting" {
		t.Fatalf("restored lab ids = %q/%q, want sorting", leaderboardLab, bonusLab)
	}

	// And the split applies again on top of the restored data.
	if err := r.Up(ctx); err != nil {
		t.Fatalf("Up() after Down error = %v", err)
	}
	assertVersion(t, ctx, r, 15)
	if _, got, err := dbpkg.LoadLab(ctx, sqlc.New(env.pool), "sorting"); err != nil || !reflect.DeepEqual(got, wantSortingLab(t)) {
		t.Fatalf("LoadLab(sorting) after down and up = %+v, %v", got, err)
	}
}

func TestLabProblemSplitDownRefusesMultiProblemLabs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := openTestEnv(t)
	r := migrateToVersion(t, ctx, env, 14)
	seedVersion14(t, ctx, env)
	if err := r.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	q := sqlc.New(env.pool)
	sorting, err := q.GetProblem(ctx, sqlc.GetProblemParams{LabID: "sorting", ID: "sorting"})
	if err != nil {
		t.Fatalf("GetProblem() error = %v", err)
	}
	if _, err := q.CreateProblem(ctx, sqlc.CreateProblemParams{
		LabID: "sorting", ID: "quick", Name: "Quick", Manifest: sorting.Manifest, Position: 1,
	}); err != nil {
		t.Fatalf("CreateProblem() error = %v", err)
	}

	m, err := r.newMigrator()
	if err != nil {
		t.Fatalf("newMigrator() error = %v", err)
	}
	err = m.Migrate(14)
	closeMigrator(m)
	if err == nil {
		t.Fatal("Migrate(14) error = nil, want refusal for a lab with two problems")
	}
	if !strings.Contains(err.Error(), "cannot roll back: labs with more than one problem: sorting") {
		t.Fatalf("Migrate(14) error = %v, want it to name lab sorting", err)
	}

	// The down migration ran in one transaction, so nothing changed.
	var problems int
	if err := env.pool.QueryRow(ctx, `SELECT count(*) FROM problems WHERE lab_id = 'sorting'`).Scan(&problems); err != nil {
		t.Fatalf("count problems after refused down error = %v", err)
	}
	if problems != 2 {
		t.Fatalf("problems after refused down = %d, want 2", problems)
	}
}

func TestLabProblemSplitRejectsFinalGradesOfUnknownLabs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	env := openTestEnv(t)
	r := migrateToVersion(t, ctx, env, 14)
	seedVersion14(t, ctx, env)
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO final_grades (lab_id, student_id, total) VALUES ('ghost', '2026000001', '50')
	`); err != nil {
		t.Fatalf("seed orphan final grade error = %v", err)
	}

	err := r.Up(ctx)
	if err == nil {
		t.Fatal("Up() error = nil, want rejection of final_grades for an unknown lab")
	}
	if !strings.Contains(err.Error(), "final_grades reference unknown labs: ghost") {
		t.Fatalf("Up() error = %v, want it to name lab ghost", err)
	}
	var problemsExists bool
	if err := env.pool.QueryRow(ctx, `SELECT to_regclass('public.problems') IS NOT NULL`).Scan(&problemsExists); err != nil {
		t.Fatalf("check problems table error = %v", err)
	}
	if problemsExists {
		t.Fatal("problems table exists after the rejected migration, want the version 14 schema untouched")
	}
}

// migrateToVersion brings a clean database to version through the runner's
// migrator, as Up would but stopping early.
func migrateToVersion(t *testing.T, ctx context.Context, env testEnv, version uint) *Runner {
	t.Helper()

	r := New(Config{DatabaseURL: env.databaseURL, MigrationsDir: migrationsDir(t)})
	if err := ensureUUIDSupport(ctx, env.pool); err != nil {
		t.Fatalf("ensureUUIDSupport() error = %v", err)
	}
	migrateOnce(t, r, version)
	assertVersion(t, ctx, r, version)
	return r
}

func migrateOnce(t *testing.T, r *Runner, version uint) {
	t.Helper()

	m, err := r.newMigrator()
	if err != nil {
		t.Fatalf("newMigrator() error = %v", err)
	}
	defer closeMigrator(m)
	if err := m.Migrate(version); err != nil {
		t.Fatalf("Migrate(%d) error = %v", version, err)
	}
}

func assertVersion(t *testing.T, ctx context.Context, r *Runner, want uint) {
	t.Helper()

	version, dirty, err := r.Version(ctx)
	if err != nil {
		t.Fatalf("Version() error = %v", err)
	}
	if version != want || dirty {
		t.Fatalf("Version() = (%d, %t), want (%d, false)", version, dirty, want)
	}
}

// seedVersion14 writes one user's activity in the "sorting" lab and a second,
// untouched lab, using the version 14 schema.
func seedVersion14(t *testing.T, ctx context.Context, env testEnv) {
	t.Helper()

	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO labs (id, name, manifest) VALUES ('sorting', 'Sorting Lab', $1::jsonb), ('heap', 'Heap Lab', $2::jsonb)`, []any{sortingV14, heapV14}},
		{`INSERT INTO users (student_id, nickname) VALUES ('2026000001', 'Alice')`, nil},
		{`INSERT INTO user_keys (user_id, public_key, device_name) VALUES (1, 'pk-alice', 'laptop')`, nil},
		{`INSERT INTO submissions (id, user_id, lab_id, key_id, artifact_key, content_hash, status, verdict, quota_state, source)
		  VALUES ($1, 1, 'sorting', 1, 'sorting/1/a.tar.gz', 'hash-a', 'done', 'scored', 'bonus', 'cli')`, []any{seededSubmissionID}},
		{`INSERT INTO scores (submission_id, metric_id, value) VALUES ($1, 'runtime_ms', 12.5), ($1, 'lat', 3)`, []any{seededSubmissionID}},
		{`INSERT INTO leaderboard (user_id, lab_id, submission_id) VALUES (1, 'sorting', $1)`, []any{seededSubmissionID}},
		{`INSERT INTO lab_profiles (user_id, lab_id, nickname, track) VALUES (1, 'sorting', 'Alice', 'fast')`, nil},
		{`INSERT INTO user_lab_bonus_quota (user_id, lab_id, remaining) VALUES (1, 'sorting', 2)`, nil},
		{`INSERT INTO final_grades (lab_id, student_id, total, items, published_at) VALUES ('sorting', '2026000001', '92', '[{"label":"perf","value":"90"}]'::jsonb, NOW())`, nil},
	}
	for _, stmt := range statements {
		if _, err := env.pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed %q error = %v", stmt.sql, err)
		}
	}
}

func wantSortingLab(t *testing.T) *manifest.LabManifest {
	t.Helper()

	rankAll := true
	return &manifest.LabManifest{
		Lab: manifest.LabInfo{ID: "sorting", Name: "Sorting Lab"},
		Schedule: manifest.Schedule{
			Visible: mustTime(t, "2026-01-01T00:00:00Z"),
			Open:    mustTime(t, "2026-01-02T00:00:00Z"),
			Close:   mustTime(t, "2026-06-01T00:00:00Z"),
		},
		Problems: []manifest.Problem{{
			ID:     "sorting",
			Name:   "Sorting Lab",
			Submit: manifest.SubmitSection{Files: []string{"main.c"}, MaxSize: "256KB"},
			Eval:   manifest.EvalSection{Image: "img:1", Timeout: 120},
			Quota:  manifest.QuotaSection{Daily: 3, Free: []string{"build_failed"}},
			Metrics: []manifest.MetricSection{
				{ID: "runtime_ms", Name: "Runtime", Sort: manifest.MetricSortAsc, Unit: "ms"},
				{ID: "lat", Name: "lat", Sort: manifest.MetricSortDesc, Unit: ""},
			},
			Board: manifest.BoardSection{RankBy: "runtime_ms", Pick: true, RankAll: &rankAll},
		}},
	}
}

func wantHeapLab(t *testing.T) *manifest.LabManifest {
	t.Helper()

	rankAll := false
	return &manifest.LabManifest{
		Lab: manifest.LabInfo{ID: "heap", Name: "Heap Lab"},
		Schedule: manifest.Schedule{
			Visible: mustTime(t, "2026-02-01T00:00:00Z"),
			Open:    mustTime(t, "2026-02-01T00:00:00Z"),
			Close:   mustTime(t, "2026-03-01T23:59:59+08:00"),
		},
		Problems: []manifest.Problem{{
			ID:     "heap",
			Name:   "Heap Lab",
			Submit: manifest.SubmitSection{Files: []string{"heap.c", "heap.h"}, MaxSize: "1MB"},
			Eval:   manifest.EvalSection{Image: "img:2", Timeout: 300},
			Quota:  manifest.QuotaSection{Daily: 5, Free: []string{}},
			Metrics: []manifest.MetricSection{
				{ID: "ops", Name: "Operations per second", Sort: manifest.MetricSortDesc, Unit: "op/s"},
				{ID: "mem_kb", Name: "Memory", Sort: manifest.MetricSortAsc, Unit: "KB"},
			},
			Board: manifest.BoardSection{RankBy: "mem_kb", Pick: false, RankAll: &rankAll},
		}},
	}
}

func mustTime(t *testing.T, value string) time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("time.Parse(%q) error = %v", value, err)
	}
	return parsed
}
