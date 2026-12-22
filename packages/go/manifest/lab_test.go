package manifest

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

var regexpUpperKey = regexp.MustCompile(`"[A-Z][A-Za-z]*":`)

const perfLab = `
[lab]
id = "perflab"
name = "Perf Lab"
description = "## 简介"
materials = ["perflab.zip"]

[schedule]
visible = 2026-12-01T00:00:00+08:00
open    = 2026-12-02T00:00:00+08:00
close   = 2026-12-21T23:59:00+08:00

[[problem]]
id = "p1"
name = "Edge Detection"
description = "本题要求……"
materials = ["p1.zip", "perflab.zip"]

[problem.submit]
files = ["kernel.c"]
max_size = "256KB"

[problem.eval]
image = "labkit-perf-p1:2026"
timeout = 120

[problem.quota]
daily = 10
free = ["build_failed"]

[[problem.metric]]
id = "speedup"
sort = "desc"
unit = "x"

[problem.board]
rank_by = "speedup"

[[problem]]
id = "p2"
name = "Range Query"

[problem.submit]
files = ["query.c"]

[problem.eval]
image = "labkit-perf-p2:2026"

[problem.quota]
daily = 5

[[problem.metric]]
id = "speedup"
sort = "desc"

[problem.schedule]
open = 2026-12-09T00:00:00+08:00
`

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func parsePerfLab(t *testing.T, mutate func(string) string) (*LabManifest, error) {
	t.Helper()
	doc := perfLab
	if mutate != nil {
		doc = mutate(doc)
	}
	return ParseLab([]byte(doc))
}

func TestParseLabReadsProblemsAndNormalizesEach(t *testing.T) {
	m, err := parsePerfLab(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Lab.ID != "perflab" || m.Lab.Description != "## 简介" || len(m.Problems) != 2 {
		t.Fatalf("unexpected lab: %+v", m.Lab)
	}
	p2 := m.Problem("p2")
	if p2 == nil {
		t.Fatal("p2 missing")
	}
	if p2.Submit.MaxSize != "1MB" || p2.Eval.Timeout != 300 || p2.Board.RankBy != "speedup" || p2.Metrics[0].Name != "speedup" {
		t.Fatalf("p2 not normalized: %+v", p2)
	}
	if p2.Quota.Free == nil {
		t.Fatal("quota.free should normalize to an empty slice")
	}
	if m.Problem("p3") != nil {
		t.Fatal("unknown problem should be nil")
	}
}

func TestScheduleForInheritsLabValuesUnlessOverridden(t *testing.T) {
	m, err := parsePerfLab(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	p1 := m.Schedule.For(m.Problem("p1"))
	if !p1.Open.Equal(m.Schedule.Open) || !p1.Close.Equal(m.Schedule.Close) {
		t.Fatalf("p1 should inherit the lab schedule: %+v", p1)
	}
	p2 := m.Schedule.For(m.Problem("p2"))
	if !p2.Open.Equal(mustTime(t, "2026-12-09T00:00:00+08:00")) || !p2.Close.Equal(m.Schedule.Close) {
		t.Fatalf("p2 should override only open: %+v", p2)
	}
	if !p2.Visible.Equal(m.Schedule.Visible) {
		t.Fatal("visibility is lab-wide")
	}
}

func TestLabVisibleDefaultsToOpen(t *testing.T) {
	m, err := parsePerfLab(t, func(s string) string {
		return strings.Replace(s, "visible = 2026-12-01T00:00:00+08:00\n", "", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Schedule.Visible.Equal(m.Schedule.Open) {
		t.Fatalf("visible = %v, want open %v", m.Schedule.Visible, m.Schedule.Open)
	}
}

func TestParseLabRejects(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(string) string
		want   string
	}{
		{"reserved problem id", func(s string) string { return strings.Replace(s, `id = "p2"`, `id = "grade"`, 1) }, `problem "grade": id is reserved`},
		{"board is reserved", func(s string) string { return strings.Replace(s, `id = "p2"`, `id = "board"`, 1) }, `problem "board": id is reserved`},
		{"duplicate problem id", func(s string) string { return strings.Replace(s, `id = "p2"`, `id = "p1"`, 1) }, `duplicate problem id "p1"`},
		{"unsafe problem id", func(s string) string { return strings.Replace(s, `id = "p2"`, `id = "p 2"`, 1) }, `problem "p 2": id must be URL-safe`},
		{"problem rule", func(s string) string { return strings.Replace(s, "daily = 5", "daily = 0", 1) }, `problem "p2": quota.daily must be positive`},
		{"override after close", func(s string) string {
			return strings.Replace(s, "open = 2026-12-09T00:00:00+08:00", "open = 2026-12-25T00:00:00+08:00", 1)
		}, `problem "p2": open must be before or equal to close`},
		{"override before visible", func(s string) string {
			return strings.Replace(s, "open = 2026-12-09T00:00:00+08:00", "open = 2026-11-25T00:00:00+08:00", 1)
		}, `problem "p2": open must not be before schedule.visible`},
		{"no problems", func(s string) string { return s[:strings.Index(s, "[[problem]]")] }, "at least one problem is required"},
		{"unknown key", func(s string) string { return strings.Replace(s, "daily = 5", "daily = 5\ndialy = 5", 1) }, "unknown keys: problem.quota.dialy"},
		{"problem visible", func(s string) string {
			return strings.Replace(s, "[problem.schedule]\n", "[problem.schedule]\nvisible = 2026-12-01T00:00:00+08:00\n", 1)
		}, "unknown keys: problem.schedule.visible"},
		{"material with a path", func(s string) string {
			return strings.Replace(s, `materials = ["p1.zip", "perflab.zip"]`, `materials = ["../p1.zip"]`, 1)
		}, `problem "p1": materials: "../p1.zip" is not a plain file name`},
		{"hidden material", func(s string) string {
			return strings.Replace(s, `materials = ["perflab.zip"]`, `materials = [".env"]`, 1)
		}, `lab.materials: ".env" is not a plain file name`},
		{"material listed twice", func(s string) string {
			return strings.Replace(s, `materials = ["p1.zip", "perflab.zip"]`, `materials = ["p1.zip", "p1.zip"]`, 1)
		}, `problem "p1": materials: "p1.zip" is listed twice`},
		{"unknown metric kind", func(s string) string {
			return strings.Replace(s, `unit = "x"`, "unit = \"x\"\nkind = \"bool\"", 1)
		}, `problem "p1": metric[0].kind must be empty or pass`},
		{"ascending pass metric", func(s string) string {
			return strings.Replace(s, "sort = \"desc\"\nunit = \"x\"", "sort = \"asc\"\nunit = \"x\"\nkind = \"pass\"", 1)
		}, `problem "p1": metric[0]: a pass metric ranks passed first; sort must be desc`},
		{"lab schedule required", func(s string) string {
			return strings.Replace(s, "close   = 2026-12-21T23:59:00+08:00\n", "", 1)
		}, "schedule.close is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parsePerfLab(t, tc.mutate)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLabManifestJSONRoundTripsWithLowercaseKeys(t *testing.T) {
	m, err := parsePerfLab(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if regexpUpperKey.Match(data) {
		t.Fatalf("stored JSON still has PascalCase keys: %s", data)
	}
	for _, key := range []string{`"lab":`, `"problems":`, `"description":`, `"max_size":`, `"rank_by":`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("missing %s in %s", key, data)
		}
	}
	back, err := ParseLab(data)
	if err != nil {
		t.Fatal(err)
	}
	if !back.Schedule.For(back.Problem("p2")).Open.Equal(m.Schedule.For(m.Problem("p2")).Open) {
		t.Fatal("schedule override lost in round trip")
	}
	if !back.Problem("p1").Schedule.Open.IsZero() {
		t.Fatal("an absent override must stay absent")
	}
}

func TestAssembleLabRebuildsFromHeaderAndProblems(t *testing.T) {
	m, err := parsePerfLab(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	back, err := AssembleLab(m.Header(), m.Problems)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Lab, m.Lab) || len(back.Problems) != 2 {
		t.Fatalf("unexpected assembly: %+v", back)
	}
	if _, err := AssembleLab(m.Header(), nil); err == nil {
		t.Fatal("a lab without problems must not assemble")
	}
}

func TestLabPublicOmitsImagesWithoutAliasing(t *testing.T) {
	m, err := parsePerfLab(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	pub := m.Public()
	for _, p := range pub.Problems {
		if p.Eval.Image != "" {
			t.Fatalf("problem %s leaks its image", p.ID)
		}
	}
	pub.Lab.Materials[0] = "changed"
	pub.Problems[0].Materials[0] = "changed"
	pub.Problems[0].Submit.Files[0] = "changed"
	pub.Problems[0].Quota.Free[0] = "changed"
	pub.Problems[0].Metrics[0].ID = "changed"
	p1 := m.Problem("p1")
	if m.Lab.Materials[0] != "perflab.zip" || p1.Materials[0] != "p1.zip" ||
		p1.Submit.Files[0] != "kernel.c" || p1.Quota.Free[0] != "build_failed" || p1.Metrics[0].ID != "speedup" {
		t.Fatal("public projection aliases the source manifest")
	}
	if p1.Eval.Image == "" {
		t.Fatal("projection must not clear the source image")
	}
}

func TestLabPhaseSummarizesProblems(t *testing.T) {
	m, err := parsePerfLab(t, func(s string) string {
		return strings.Replace(s, "[problem.schedule]\nopen = 2026-12-09T00:00:00+08:00",
			"[problem.schedule]\nopen = 2026-12-09T00:00:00+08:00\nclose = 2026-12-30T00:00:00+08:00", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		at   string
		want Phase
	}{
		{"2026-12-01T12:00:00+08:00", PhaseUpcoming},
		{"2026-12-05T00:00:00+08:00", PhaseOpen},   // p1 open, p2 upcoming
		{"2026-12-25T00:00:00+08:00", PhaseOpen},   // p1 closed, p2 open
		{"2026-12-31T00:00:00+08:00", PhaseClosed}, // both closed
	}
	for _, tc := range cases {
		if got := m.PhaseAt(mustTime(t, tc.at)); got != tc.want {
			t.Errorf("PhaseAt(%s) = %s, want %s", tc.at, got, tc.want)
		}
	}
	if m.Schedule.VisibleAt(mustTime(t, "2026-11-30T23:00:00+08:00")) {
		t.Error("lab should be hidden before visible")
	}
}

func TestDecodeStoredRejectsUnknownKeys(t *testing.T) {
	if _, err := DecodeProblem([]byte(`{"id":"p1","submit":{"files":["a.c"],"MaxSize":"1MB"}}`)); err == nil {
		t.Fatal("a key that is not a json tag must not decode silently")
	}
	m, err := parsePerfLab(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m.Problems[0])
	if err != nil {
		t.Fatal(err)
	}
	p, err := DecodeProblem(raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.Submit.MaxSize != "256KB" || p.Board.RankBy != "speedup" {
		t.Fatalf("round trip lost fields: %+v", p)
	}
	headerRaw, err := json.Marshal(m.Header())
	if err != nil {
		t.Fatal(err)
	}
	h, err := DecodeHeader(headerRaw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.Lab, m.Lab) || !h.Schedule.Open.Equal(m.Schedule.Open) {
		t.Fatalf("header round trip: %+v", h)
	}
}

func TestBoardRankAllDefaults(t *testing.T) {
	m, err := parsePerfLab(t, func(s string) string {
		return strings.Replace(s, `rank_by = "speedup"`, "rank_by = \"speedup\"\npick = true", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Problem("p1").Board.IsRankAll() {
		t.Fatal("pick without rank_all should rank everyone")
	}
	m, err = parsePerfLab(t, func(s string) string {
		return strings.Replace(s, `rank_by = "speedup"`, "rank_by = \"speedup\"\npick = true\nrank_all = false", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Problem("p1").Board.IsRankAll() {
		t.Fatal("explicit rank_all = false must be kept")
	}
}

func TestMaterialNamesListsEachFileOnce(t *testing.T) {
	m, err := parsePerfLab(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(m.MaterialNames(), ",")
	if got != "perflab.zip,p1.zip" {
		t.Fatalf("MaterialNames() = %s, want perflab.zip,p1.zip", got)
	}
}

func TestPassMetricDefaultsToRankingPassedFirst(t *testing.T) {
	m, err := parsePerfLab(t, func(s string) string {
		return strings.Replace(s, "sort = \"desc\"\nunit = \"x\"", "kind = \"pass\"", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	metric := m.Problem("p1").Metrics[0]
	if metric.Kind != MetricKindPass || metric.Sort != MetricSortDesc {
		t.Fatalf("metric = %+v, want kind pass with sort desc", metric)
	}
}

// perfLabWithLate adds a late window ending on 2026-12-28 to the lab; p2Late
// is appended to p2's schedule override.
func perfLabWithLate(t *testing.T, p2Late string) (*LabManifest, error) {
	t.Helper()
	return parsePerfLab(t, func(s string) string {
		s = strings.Replace(s, "[schedule]\n", "[schedule]\nlate_close = 2026-12-28T23:59:00+08:00\n", 1)
		return s + p2Late
	})
}

func TestLateWindowFollowsClose(t *testing.T) {
	// p2 opts out by ending its late window at its own close.
	m, err := perfLabWithLate(t, "close = 2026-12-20T00:00:00+08:00\nlate_close = 2026-12-20T00:00:00+08:00\n")
	if err != nil {
		t.Fatal(err)
	}
	p1, p2 := m.Schedule.For(m.Problem("p1")), m.Schedule.For(m.Problem("p2"))
	afterClose := m.Schedule.Close.Add(time.Second)
	cases := []struct {
		name     string
		schedule Schedule
		at       time.Time
		want     Phase
	}{
		{"p1 at close", p1, p1.Close, PhaseOpen},
		{"p1 just after close", p1, afterClose, PhaseLate},
		{"p1 at late_close", p1, p1.LateClose, PhaseLate},
		{"p1 after late_close", p1, p1.LateClose.Add(time.Second), PhaseClosed},
		{"p2 just after close", p2, p2.Close.Add(time.Second), PhaseClosed},
	}
	for _, tc := range cases {
		if got := tc.schedule.PhaseAt(tc.at); got != tc.want {
			t.Errorf("%s: PhaseAt = %s, want %s", tc.name, got, tc.want)
		}
	}
	if got := m.PhaseAt(afterClose); got != PhaseLate {
		t.Errorf("lab phase with one problem late = %s, want late", got)
	}
}

func TestLateCloseMustNotBeBeforeClose(t *testing.T) {
	// p2 closes after the late window it inherits.
	_, err := perfLabWithLate(t, "close = 2027-01-05T00:00:00+08:00\n")
	if err == nil || !strings.Contains(err.Error(), `problem "p2": late_close must not be before close`) {
		t.Fatalf("error = %v, want p2 late_close rejection", err)
	}
	_, err = parsePerfLab(t, func(s string) string {
		return strings.Replace(s, "[schedule]\n", "[schedule]\nlate_close = 2026-12-03T00:00:00+08:00\n", 1)
	})
	if err == nil || !strings.Contains(err.Error(), "schedule.late_close must not be before schedule.close") {
		t.Fatalf("error = %v, want schedule.late_close rejection", err)
	}
}
