package labs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

var testNow = time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC)

func TestRegisterLabStoresHeaderAndEveryProblemInOrder(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)

	lab, err := svc.RegisterLab(context.Background(), []byte(perfLab()))
	if err != nil {
		t.Fatalf("RegisterLab() error = %v", err)
	}

	if lab.ID != "perflab" || lab.Name != "Perf Lab" {
		t.Fatalf("lab = %q/%q, want perflab/Perf Lab", lab.ID, lab.Name)
	}
	if got := problemIDs(lab.Problems); !slices.Equal(got, []string{"p1", "p2"}) {
		t.Fatalf("problem ids = %v, want [p1 p2]", got)
	}
	if repo.createLabCalls != 1 || repo.createProblemCalls != 2 {
		t.Fatalf("create calls = lab %d, problem %d; want 1, 2", repo.createLabCalls, repo.createProblemCalls)
	}

	header, err := manifest.DecodeHeader(repo.labs["perflab"].Manifest)
	if err != nil {
		t.Fatalf("stored header does not decode: %v", err)
	}
	if header.Lab.ID != "perflab" {
		t.Fatalf("stored header lab id = %q", header.Lab.ID)
	}
	for i, id := range []string{"p1", "p2"} {
		row := repo.problems[problemKey{"perflab", id}]
		if row.Position != int32(i) {
			t.Fatalf("problem %q position = %d, want %d", id, row.Position, i)
		}
		stored, err := manifest.DecodeProblem(row.Manifest)
		if err != nil {
			t.Fatalf("stored problem %q does not decode: %v", id, err)
		}
		if stored.ID != id || stored.Eval.Image != "ghcr.io/labkit/"+id+":1" {
			t.Fatalf("stored problem %q = id %q image %q", id, stored.ID, stored.Eval.Image)
		}
	}
}

func TestRegisterLabViewUsesEachProblemsEffectiveSchedule(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)

	p2 := defaultProblem("p2")
	p2.Open = "2026-04-05T00:00:00Z"
	lab, err := svc.RegisterLab(context.Background(), []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z", defaultProblem("p1"), p2)))
	if err != nil {
		t.Fatalf("RegisterLab() error = %v", err)
	}

	if lab.Phase != manifest.PhaseOpen || !lab.Visible {
		t.Fatalf("lab phase/visible = %q/%v, want open/true", lab.Phase, lab.Visible)
	}
	got1, got2 := lab.Problems[0], lab.Problems[1]
	if got1.Phase != manifest.PhaseOpen || !got1.Schedule.Open.Equal(lab.Schedule.Open) {
		t.Fatalf("p1 = phase %q open %v, want open inheriting %v", got1.Phase, got1.Schedule.Open, lab.Schedule.Open)
	}
	wantOpen := time.Date(2026, 4, 5, 0, 0, 0, 0, time.UTC)
	if got2.Phase != manifest.PhaseUpcoming || !got2.Schedule.Open.Equal(wantOpen) || !got2.ScheduleOverride.Open.Equal(wantOpen) {
		t.Fatalf("p2 = phase %q open %v override %v, want upcoming at %v", got2.Phase, got2.Schedule.Open, got2.ScheduleOverride.Open, wantOpen)
	}
	if !got2.Schedule.Close.Equal(lab.Schedule.Close) || !got2.ScheduleOverride.Close.IsZero() {
		t.Fatalf("p2 close = %v override %v, want inherited %v", got2.Schedule.Close, got2.ScheduleOverride.Close, lab.Schedule.Close)
	}
}

func TestViewShowsLateWindowOnlyWhereLateWorkIsAccepted(t *testing.T) {
	doc := labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z", defaultProblem("p1"), defaultProblem("p2"))
	m, err := manifest.ParseLab([]byte(doc))
	if err != nil {
		t.Fatalf("ParseLab() error = %v", err)
	}
	m.Schedule.LateClose = m.Schedule.Close.Add(48 * time.Hour)
	m.Problems[1].Schedule.LateClose = m.Schedule.Close

	lab := View(sqlc.Labs{ID: "perflab"}, m, m.Schedule.Close.Add(time.Hour))
	if p1 := lab.Problems[0]; p1.Phase != manifest.PhaseLate || !p1.Schedule.LateClose.Equal(m.Schedule.LateClose) {
		t.Fatalf("p1 = %q until %v, want late until %v", p1.Phase, p1.Schedule.LateClose, m.Schedule.LateClose)
	}
	if p2 := lab.Problems[1]; p2.Phase != manifest.PhaseClosed || !p2.Schedule.LateClose.IsZero() {
		t.Fatalf("p2 = %q until %v, want closed with no late window", p2.Phase, p2.Schedule.LateClose)
	}
	if lab.Phase != manifest.PhaseLate {
		t.Fatalf("lab phase = %q, want late", lab.Phase)
	}
}

func TestRegisterLabRejectsExistingLab(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())

	_, err := svc.RegisterLab(context.Background(), []byte(perfLab()))
	if !errors.Is(err, ErrLabAlreadyExists) {
		t.Fatalf("RegisterLab() error = %v, want ErrLabAlreadyExists", err)
	}
	if repo.createLabCalls != 1 || repo.updateLabCalls != 0 {
		t.Fatalf("create/update lab calls = %d/%d, want 1/0", repo.createLabCalls, repo.updateLabCalls)
	}
}

func TestRegisterLabTranslatesUniqueViolationToAlreadyExists(t *testing.T) {
	repo := newFakeRepository()
	repo.createLabErr = &pgconn.PgError{Code: "23505"}
	svc := newTestService(repo, testNow)

	_, err := svc.RegisterLab(context.Background(), []byte(perfLab()))
	if !errors.Is(err, ErrLabAlreadyExists) {
		t.Fatalf("RegisterLab() error = %v, want ErrLabAlreadyExists", err)
	}
	if repo.createProblemCalls != 0 {
		t.Fatalf("create problem calls = %d, want 0", repo.createProblemCalls)
	}
}

func TestRegisterLabRejectsInvalidManifest(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)

	_, err := svc.RegisterLab(context.Background(), []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z")))
	if !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("RegisterLab() error = %v, want ErrInvalidManifest", err)
	}
	if repo.createLabCalls != 0 {
		t.Fatalf("create lab calls = %d, want 0", repo.createLabCalls)
	}
}

func TestUpdateLabAllowsNonStructuralUpdates(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())

	p1 := defaultProblem("p1")
	p1.Name = "Edge Detection v2"
	p1.Image = "ghcr.io/labkit/p1:2"
	p1.Daily = 10
	p1.Pick = true
	lab, err := svc.UpdateLab(context.Background(), "perflab", []byte(labTOML("perflab", "Perf Lab Renamed", "2026-03-29T00:00:00Z", p1, defaultProblem("p2"))))
	if err != nil {
		t.Fatalf("UpdateLab() error = %v", err)
	}

	if repo.updateLabCalls != 1 || repo.updateProblemCalls != 2 || repo.createProblemCalls != 2 {
		t.Fatalf("calls = update lab %d, update problem %d, create problem %d; want 1, 2, 2", repo.updateLabCalls, repo.updateProblemCalls, repo.createProblemCalls)
	}
	if lab.Name != "Perf Lab Renamed" {
		t.Fatalf("lab name = %q", lab.Name)
	}
	got := lab.Problems[0]
	if got.Name != "Edge Detection v2" || got.Quota.Daily != 10 || !got.Board.Pick {
		t.Fatalf("p1 view = %+v, want updated name, daily and pick", got)
	}
	stored, err := manifest.DecodeProblem(repo.problems[problemKey{"perflab", "p1"}].Manifest)
	if err != nil {
		t.Fatalf("decode stored p1: %v", err)
	}
	if stored.Eval.Image != "ghcr.io/labkit/p1:2" {
		t.Fatalf("stored p1 image = %q, want updated", stored.Eval.Image)
	}
	if lab.Problems[1].Quota.Daily != 3 {
		t.Fatalf("p2 daily = %d, want unchanged 3", lab.Problems[1].Quota.Daily)
	}
}

func TestUpdateLabAddsProblem(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())

	lab, err := svc.UpdateLab(context.Background(), "perflab", []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z",
		defaultProblem("p1"), defaultProblem("p2"), defaultProblem("p3"))))
	if err != nil {
		t.Fatalf("UpdateLab() error = %v", err)
	}
	if got := problemIDs(lab.Problems); !slices.Equal(got, []string{"p1", "p2", "p3"}) {
		t.Fatalf("problem ids = %v, want [p1 p2 p3]", got)
	}
	row, ok := repo.problems[problemKey{"perflab", "p3"}]
	if !ok || row.Position != 2 {
		t.Fatalf("p3 row = %+v (present %v), want position 2", row, ok)
	}
	if repo.createProblemCalls != 3 {
		t.Fatalf("create problem calls = %d, want 3", repo.createProblemCalls)
	}
}

func TestUpdateLabRejectsRemovingProblemWithSubmissions(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())
	repo.hasSubmissions[problemKey{"perflab", "p2"}] = true

	_, err := svc.UpdateLab(context.Background(), "perflab", []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z", defaultProblem("p1"))))
	if !errors.Is(err, ErrProblemHasSubmissions) {
		t.Fatalf("UpdateLab() error = %v, want ErrProblemHasSubmissions", err)
	}
	if !strings.Contains(err.Error(), `"p2"`) {
		t.Fatalf("UpdateLab() error = %v, want it to name p2", err)
	}
	if len(repo.deletedProblems) != 0 || len(repo.deletedProfiles) != 0 || len(repo.deletedBonus) != 0 {
		t.Fatalf("deletes = problems %v profiles %v bonus %v, want none", repo.deletedProblems, repo.deletedProfiles, repo.deletedBonus)
	}
	if _, ok := repo.problems[problemKey{"perflab", "p2"}]; !ok {
		t.Fatal("p2 was removed")
	}
}

func TestUpdateLabRemovesProblemWithoutSubmissions(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())
	repo.hasSubmissions[problemKey{"perflab", "p1"}] = true

	lab, err := svc.UpdateLab(context.Background(), "perflab", []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z", defaultProblem("p1"))))
	if err != nil {
		t.Fatalf("UpdateLab() error = %v", err)
	}
	if got := problemIDs(lab.Problems); !slices.Equal(got, []string{"p1"}) {
		t.Fatalf("problem ids = %v, want [p1]", got)
	}
	want := []problemKey{{"perflab", "p2"}}
	if !slices.Equal(repo.deletedProblems, want) || !slices.Equal(repo.deletedProfiles, want) || !slices.Equal(repo.deletedBonus, want) {
		t.Fatalf("deletes = problems %v profiles %v bonus %v, want %v for each", repo.deletedProblems, repo.deletedProfiles, repo.deletedBonus, want)
	}
	if !slices.Equal(repo.submissionChecks, want) {
		t.Fatalf("submission checks = %v, want %v", repo.submissionChecks, want)
	}
}

func TestUpdateLabRejectsStructuralChangeToProblemWithSubmissions(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*problemSpec)
		reason string
	}{
		{"files", func(p *problemSpec) { p.Files = `["main.c", "extra.c"]` }, "submit.files changed"},
		{"max size", func(p *problemSpec) { p.MaxSize = "5MB" }, "submit.max_size changed"},
		{"metric sort", func(p *problemSpec) { p.Sort = "desc" }, "metrics changed"},
		{"rank by", func(p *problemSpec) { p.RankBy = "mem_kb" }, "board.rank_by changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeRepository()
			svc := newTestService(repo, testNow)
			mustRegister(t, svc, perfLab())
			repo.hasSubmissions[problemKey{"perflab", "p2"}] = true
			before := repo.snapshot()

			p2 := defaultProblem("p2")
			tc.mutate(&p2)
			p1 := defaultProblem("p1")
			p1.Name = "renamed alongside"
			_, err := svc.UpdateLab(context.Background(), "perflab", []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z", p1, p2)))
			if !errors.Is(err, ErrStructuralUpdate) {
				t.Fatalf("UpdateLab() error = %v, want ErrStructuralUpdate", err)
			}
			if !strings.Contains(err.Error(), `problem "p2"`) || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("UpdateLab() error = %v, want it to name problem \"p2\" and %q", err, tc.reason)
			}
			if !before.equal(repo.snapshot()) {
				t.Fatal("rejected update changed stored rows")
			}
		})
	}
}

func TestUpdateLabAllowsStructuralChangeBeforeAnySubmission(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())

	p2 := defaultProblem("p2")
	p2.Files = `["main.c", "extra.c"]`
	p2.RankBy = "mem_kb"
	if _, err := svc.UpdateLab(context.Background(), "perflab", []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z", defaultProblem("p1"), p2))); err != nil {
		t.Fatalf("UpdateLab() error = %v; a problem nobody submitted to may change structure", err)
	}
	stored, err := manifest.DecodeProblem(repo.problems[problemKey{"perflab", "p2"}].Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Board.RankBy != "mem_kb" || len(stored.Submit.Files) != 2 {
		t.Fatalf("stored p2 = rank_by %q files %v, want the new structure", stored.Board.RankBy, stored.Submit.Files)
	}
}

func TestUpdateLabRejectsMismatchedOrMissingLab(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())

	if _, err := svc.UpdateLab(context.Background(), "otherlab", []byte(perfLab())); !errors.Is(err, ErrStructuralUpdate) {
		t.Fatalf("UpdateLab() mismatched id error = %v, want ErrStructuralUpdate", err)
	}
	missing := labTOML("missing", "Missing", "2026-03-30T00:00:00Z", defaultProblem("p1"))
	if _, err := svc.UpdateLab(context.Background(), "missing", []byte(missing)); !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("UpdateLab() missing lab error = %v, want ErrLabNotFound", err)
	}
}

func TestProblemOrderFollowsAuthoredPosition(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)

	lab, err := svc.RegisterLab(context.Background(), []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z",
		defaultProblem("zeta"), defaultProblem("alpha"))))
	if err != nil {
		t.Fatalf("RegisterLab() error = %v", err)
	}
	if got := problemIDs(lab.Problems); !slices.Equal(got, []string{"zeta", "alpha"}) {
		t.Fatalf("registered order = %v, want [zeta alpha]", got)
	}

	lab, err = svc.UpdateLab(context.Background(), "perflab", []byte(labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z",
		defaultProblem("alpha"), defaultProblem("mid"), defaultProblem("zeta"))))
	if err != nil {
		t.Fatalf("UpdateLab() error = %v", err)
	}
	want := []string{"alpha", "mid", "zeta"}
	if got := problemIDs(lab.Problems); !slices.Equal(got, want) {
		t.Fatalf("updated order = %v, want %v", got, want)
	}
	all, err := svc.ListAllLabs(context.Background())
	if err != nil {
		t.Fatalf("ListAllLabs() error = %v", err)
	}
	if got := problemIDs(all[0].Problems); !slices.Equal(got, want) {
		t.Fatalf("listed order = %v, want %v", got, want)
	}
}

func TestListLabsSeparatesHiddenLabsAndAssignsProblemsToTheirLab(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())
	mustRegister(t, svc, labTOMLWindow("cachelab", "Cache Lab", "2026-04-10T00:00:00Z", "2026-04-10T00:00:00Z", "2026-04-30T00:00:00Z", defaultProblem("c1")))

	public, err := svc.ListPublicLabs(context.Background())
	if err != nil {
		t.Fatalf("ListPublicLabs() error = %v", err)
	}
	if len(public) != 1 || public[0].ID != "perflab" {
		t.Fatalf("public labs = %v, want [perflab]", labIDs(public))
	}

	all, err := svc.ListAllLabs(context.Background())
	if err != nil {
		t.Fatalf("ListAllLabs() error = %v", err)
	}
	byID := map[string]Lab{}
	for _, lab := range all {
		byID[lab.ID] = lab
	}
	if len(all) != 2 {
		t.Fatalf("all labs = %v, want perflab and cachelab", labIDs(all))
	}
	if byID["cachelab"].Visible {
		t.Fatal("cachelab reported visible before its visible time")
	}
	if got := problemIDs(byID["cachelab"].Problems); !slices.Equal(got, []string{"c1"}) {
		t.Fatalf("cachelab problems = %v, want [c1]", got)
	}
	if got := problemIDs(byID["perflab"].Problems); !slices.Equal(got, []string{"p1", "p2"}) {
		t.Fatalf("perflab problems = %v, want [p1 p2]", got)
	}
}

func TestPublicViewOmitsEvalImage(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, testNow)
	mustRegister(t, svc, perfLab())

	labs, err := svc.ListPublicLabs(context.Background())
	if err != nil {
		t.Fatalf("ListPublicLabs() error = %v", err)
	}
	lab, err := svc.GetPublicLab(context.Background(), "perflab")
	if err != nil {
		t.Fatalf("GetPublicLab() error = %v", err)
	}
	for name, view := range map[string]Lab{"list": labs[0], "get": lab} {
		data, err := json.Marshal(view)
		if err != nil {
			t.Fatalf("marshal %s view: %v", name, err)
		}
		if strings.Contains(string(data), "ghcr.io/labkit/") {
			t.Fatalf("%s view leaks eval image: %s", name, data)
		}
		if view.Problems[0].Eval.Timeout != 60 {
			t.Fatalf("%s view eval timeout = %d, want 60", name, view.Problems[0].Eval.Timeout)
		}
	}

	full, err := svc.GetLabManifest(context.Background(), "perflab")
	if err != nil {
		t.Fatalf("GetLabManifest() error = %v", err)
	}
	if got := full.Manifest.Problem("p2").Eval.Image; got != "ghcr.io/labkit/p2:1" {
		t.Fatalf("admin manifest p2 image = %q, want stored image", got)
	}
}

func TestGetPublicLabHonorsVisibilitySchedule(t *testing.T) {
	repo := newFakeRepository()
	svc := newTestService(repo, time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC))
	mustRegister(t, svc, labTOML("perflab", "Perf Lab", "2026-03-31T00:00:00Z", defaultProblem("p1"), defaultProblem("p2")))

	if _, err := svc.GetPublicLab(context.Background(), "perflab"); !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("GetPublicLab() before visible error = %v, want ErrLabNotFound", err)
	}
	if _, err := svc.GetLabManifest(context.Background(), "perflab"); err != nil {
		t.Fatalf("GetLabManifest() of hidden lab error = %v", err)
	}

	svc.now = func() time.Time { return time.Date(2026, 3, 31, 0, 0, 1, 0, time.UTC) }
	lab, err := svc.GetPublicLab(context.Background(), "perflab")
	if err != nil {
		t.Fatalf("GetPublicLab() after visible error = %v", err)
	}
	if lab.ID != "perflab" {
		t.Fatalf("lab id = %q", lab.ID)
	}
	if _, err := svc.GetPublicLab(context.Background(), "missing"); !errors.Is(err, ErrLabNotFound) {
		t.Fatalf("GetPublicLab() missing error = %v, want ErrLabNotFound", err)
	}
}

func newTestService(repo *fakeRepository, now time.Time) *Service {
	svc := NewService(repo)
	svc.now = func() time.Time { return now }
	return svc
}

func mustRegister(t *testing.T, svc *Service, doc string) {
	t.Helper()
	if _, err := svc.RegisterLab(context.Background(), []byte(doc)); err != nil {
		t.Fatalf("RegisterLab() error = %v", err)
	}
}

func problemIDs(problems []Problem) []string {
	ids := make([]string, len(problems))
	for i, p := range problems {
		ids[i] = p.ID
	}
	return ids
}

func labIDs(labs []Lab) []string {
	ids := make([]string, len(labs))
	for i, lab := range labs {
		ids[i] = lab.ID
	}
	return ids
}

type problemKey struct {
	lab, id string
}

// fakeRepository keeps labs and problems in memory. WithTx restores the
// stored rows when fn fails, as a rolled-back transaction would.
type fakeRepository struct {
	labs           map[string]sqlc.Labs
	problems       map[problemKey]sqlc.Problems
	hasSubmissions map[problemKey]bool

	createLabErr       error
	createLabCalls     int
	updateLabCalls     int
	createProblemCalls int
	updateProblemCalls int
	submissionChecks   []problemKey
	deletedProblems    []problemKey
	deletedProfiles    []problemKey
	deletedBonus       []problemKey
}

func newFakeRepository() *fakeRepository {
	return &fakeRepository{
		labs:           map[string]sqlc.Labs{},
		problems:       map[problemKey]sqlc.Problems{},
		hasSubmissions: map[problemKey]bool{},
	}
}

type repoSnapshot struct {
	labs     map[string]sqlc.Labs
	problems map[problemKey]sqlc.Problems
}

func (r *fakeRepository) snapshot() repoSnapshot {
	return repoSnapshot{labs: maps.Clone(r.labs), problems: maps.Clone(r.problems)}
}

func (s repoSnapshot) equal(o repoSnapshot) bool {
	return fmt.Sprint(s.labs) == fmt.Sprint(o.labs) && fmt.Sprint(s.problems) == fmt.Sprint(o.problems)
}

func (r *fakeRepository) WithTx(_ context.Context, fn func(TxRepository) error) error {
	saved := r.snapshot()
	if err := fn(r); err != nil {
		r.labs, r.problems = saved.labs, saved.problems
		return err
	}
	return nil
}

func (r *fakeRepository) GetLab(_ context.Context, id string) (sqlc.Labs, error) {
	row, ok := r.labs[id]
	if !ok {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return row, nil
}

func (r *fakeRepository) ListLabs(_ context.Context) ([]sqlc.Labs, error) {
	rows := slices.Collect(maps.Values(r.labs))
	slices.SortFunc(rows, func(a, b sqlc.Labs) int { return strings.Compare(a.ID, b.ID) })
	return rows, nil
}

func (r *fakeRepository) ListProblems(_ context.Context) ([]sqlc.Problems, error) {
	return r.sortedProblems(), nil
}

// sortedProblems orders rows like the queries do: by lab, then position.
func (r *fakeRepository) sortedProblems() []sqlc.Problems {
	rows := slices.Collect(maps.Values(r.problems))
	slices.SortFunc(rows, func(a, b sqlc.Problems) int {
		if c := strings.Compare(a.LabID, b.LabID); c != 0 {
			return c
		}
		return int(a.Position - b.Position)
	})
	return rows
}

func (r *fakeRepository) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	var rows []sqlc.Problems
	for _, p := range r.sortedProblems() {
		if p.LabID == labID {
			rows = append(rows, p)
		}
	}
	return rows, nil
}

func (r *fakeRepository) CreateLab(_ context.Context, arg sqlc.CreateLabParams) (sqlc.Labs, error) {
	r.createLabCalls++
	if r.createLabErr != nil {
		return sqlc.Labs{}, r.createLabErr
	}
	row := sqlc.Labs{
		ID:                arg.ID,
		Name:              arg.Name,
		Manifest:          append([]byte(nil), arg.Manifest...),
		ManifestUpdatedAt: pgtype.Timestamptz{Time: testNow, Valid: true},
	}
	r.labs[arg.ID] = row
	return row, nil
}

func (r *fakeRepository) UpdateLab(_ context.Context, arg sqlc.UpdateLabParams) error {
	row, ok := r.labs[arg.ID]
	if !ok {
		return pgx.ErrNoRows
	}
	r.updateLabCalls++
	row.Name = arg.Name
	row.Manifest = append([]byte(nil), arg.Manifest...)
	r.labs[arg.ID] = row
	return nil
}

func (r *fakeRepository) CreateProblem(_ context.Context, arg sqlc.CreateProblemParams) (sqlc.Problems, error) {
	r.createProblemCalls++
	key := problemKey{arg.LabID, arg.ID}
	if _, ok := r.problems[key]; ok {
		return sqlc.Problems{}, &pgconn.PgError{Code: "23505"}
	}
	row := sqlc.Problems{
		LabID:    arg.LabID,
		ID:       arg.ID,
		Name:     arg.Name,
		Manifest: append([]byte(nil), arg.Manifest...),
		Position: arg.Position,
	}
	r.problems[key] = row
	return row, nil
}

func (r *fakeRepository) UpdateProblem(_ context.Context, arg sqlc.UpdateProblemParams) error {
	key := problemKey{arg.LabID, arg.ID}
	row, ok := r.problems[key]
	if !ok {
		return pgx.ErrNoRows
	}
	r.updateProblemCalls++
	row.Name = arg.Name
	row.Manifest = append([]byte(nil), arg.Manifest...)
	row.Position = arg.Position
	r.problems[key] = row
	return nil
}

func (r *fakeRepository) ProblemHasSubmissions(_ context.Context, arg sqlc.ProblemHasSubmissionsParams) (bool, error) {
	key := problemKey{arg.LabID, arg.ProblemID}
	r.submissionChecks = append(r.submissionChecks, key)
	return r.hasSubmissions[key], nil
}

func (r *fakeRepository) DeleteProblemProfiles(_ context.Context, arg sqlc.DeleteProblemProfilesParams) error {
	r.deletedProfiles = append(r.deletedProfiles, problemKey{arg.LabID, arg.ProblemID})
	return nil
}

func (r *fakeRepository) DeleteProblemBonusQuota(_ context.Context, arg sqlc.DeleteProblemBonusQuotaParams) error {
	r.deletedBonus = append(r.deletedBonus, problemKey{arg.LabID, arg.ProblemID})
	return nil
}

func (r *fakeRepository) DeleteProblem(_ context.Context, arg sqlc.DeleteProblemParams) error {
	key := problemKey{arg.LabID, arg.ID}
	if _, ok := r.problems[key]; !ok {
		return pgx.ErrNoRows
	}
	r.deletedProblems = append(r.deletedProblems, key)
	delete(r.problems, key)
	return nil
}

// problemSpec renders one [[problem]] block. Every problem has two metrics so
// that board.rank_by can change without changing the metric list.
type problemSpec struct {
	ID      string
	Name    string
	Files   string
	MaxSize string
	Image   string
	Daily   int
	Sort    string
	RankBy  string
	Pick    bool
	Open    string
}

func defaultProblem(id string) problemSpec {
	return problemSpec{
		ID:      id,
		Name:    "Problem " + id,
		Files:   `["main.c"]`,
		MaxSize: "1MB",
		Image:   "ghcr.io/labkit/" + id + ":1",
		Daily:   3,
		Sort:    "asc",
		RankBy:  "time_ms",
	}
}

func (p problemSpec) toml() string {
	doc := fmt.Sprintf(`
[[problem]]
id = %q
name = %q

[problem.submit]
files = %s
max_size = %q

[problem.eval]
image = %q
timeout = 60

[problem.quota]
daily = %d

[[problem.metric]]
id = "time_ms"
sort = %q

[[problem.metric]]
id = "mem_kb"
sort = "asc"

[problem.board]
rank_by = %q
pick = %t
`, p.ID, p.Name, p.Files, p.MaxSize, p.Image, p.Daily, p.Sort, p.RankBy, p.Pick)
	if p.Open != "" {
		doc += "\n[problem.schedule]\nopen = " + p.Open + "\n"
	}
	return doc
}

// labTOML renders a lab open from 2026-03-31 to 2026-04-30.
func labTOML(id, name, visible string, problems ...problemSpec) string {
	return labTOMLWindow(id, name, visible, "2026-03-31T00:00:00Z", "2026-04-30T00:00:00Z", problems...)
}

func labTOMLWindow(id, name, visible, open, close string, problems ...problemSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, `
[lab]
id = %q
name = %q

[schedule]
visible = %s
open = %s
close = %s
`, id, name, visible, open, close)
	for _, p := range problems {
		b.WriteString(p.toml())
	}
	return b.String()
}

func perfLab() string {
	return labTOML("perflab", "Perf Lab", "2026-03-30T00:00:00Z", defaultProblem("p1"), defaultProblem("p2"))
}

// withMaterials declares perflab.zip on the lab and p1.zip on problem p1.
func withMaterials(doc string) string {
	doc = strings.Replace(doc, `name = "Perf Lab"`, "name = \"Perf Lab\"\nmaterials = [\"perflab.zip\"]", 1)
	return strings.Replace(doc, `name = "Problem p1"`, "name = \"Problem p1\"\nmaterials = [\"p1.zip\"]", 1)
}

type fakeMaterials struct {
	present map[string]bool
	dirs    []string
}

func (f *fakeMaterials) Missing(dir string, names []string) ([]string, error) {
	f.dirs = append(f.dirs, dir)
	var missing []string
	for _, name := range names {
		if !f.present[name] {
			missing = append(missing, name)
		}
	}
	return missing, nil
}

func TestRegisterLabRequiresUploadedMaterials(t *testing.T) {
	svc := newTestService(newFakeRepository(), testNow)
	store := &fakeMaterials{present: map[string]bool{"perflab.zip": true}}
	svc.SetMaterials(store)

	_, err := svc.RegisterLab(context.Background(), []byte(withMaterials(perfLab())))
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "materials not uploaded: p1.zip") {
		t.Fatalf("RegisterLab() error = %v, want the missing p1.zip named", err)
	}
	if !slices.Equal(store.dirs, []string{"perflab"}) {
		t.Fatalf("looked in %v, want the lab's own directory", store.dirs)
	}

	store.present["p1.zip"] = true
	lab, err := svc.RegisterLab(context.Background(), []byte(withMaterials(perfLab())))
	if err != nil {
		t.Fatalf("RegisterLab() error = %v", err)
	}
	if !slices.Equal(lab.Materials, []string{"perflab.zip"}) || !slices.Equal(lab.Problems[0].Materials, []string{"p1.zip"}) {
		t.Fatalf("materials = lab %v, p1 %v", lab.Materials, lab.Problems[0].Materials)
	}
	if lab.Problems[1].Materials == nil {
		t.Fatal("a problem without materials must list none, not null")
	}
}

func TestUpdateLabRequiresUploadedMaterials(t *testing.T) {
	svc := newTestService(newFakeRepository(), testNow)
	svc.SetMaterials(&fakeMaterials{present: map[string]bool{"perflab.zip": true}})
	mustRegister(t, svc, perfLab())

	_, err := svc.UpdateLab(context.Background(), "perflab", []byte(withMaterials(perfLab())))
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "p1.zip") {
		t.Fatalf("UpdateLab() error = %v, want the missing p1.zip named", err)
	}
}

func TestMaterialsNeedConfiguredStorage(t *testing.T) {
	svc := newTestService(newFakeRepository(), testNow)
	_, err := svc.RegisterLab(context.Background(), []byte(withMaterials(perfLab())))
	if !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "LABKIT_MATERIALS_ROOT") {
		t.Fatalf("RegisterLab() error = %v, want a missing-storage error", err)
	}
	mustRegister(t, svc, perfLab())
}
