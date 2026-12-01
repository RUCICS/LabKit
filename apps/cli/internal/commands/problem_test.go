package commands

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"labkit.local/apps/cli/internal/config"
	keycrypto "labkit.local/apps/cli/internal/crypto"
	"labkit.local/packages/go/manifest"
)

// twoProblemLab is a lab with two problems that submit different files.
func twoProblemLab() labView {
	return sortingLab(
		problemView{
			ID:      "sort",
			Name:    "Quick Sort",
			Submit:  manifest.SubmitSection{Files: []string{"main.c"}},
			Metrics: []manifest.MetricSection{{ID: "throughput", Name: "Throughput", Sort: manifest.MetricSortDesc, Unit: "x"}},
			Board:   manifest.BoardSection{RankBy: "throughput"},
		},
		problemView{
			ID:     "merge",
			Name:   "Merge Sort",
			Submit: manifest.SubmitSection{Files: []string{"merge.c", "notes.md"}},
			Metrics: []manifest.MetricSection{
				{ID: "throughput", Name: "Throughput", Sort: manifest.MetricSortDesc},
				{ID: "latency", Name: "Latency", Sort: manifest.MetricSortAsc, Unit: "ms"},
			},
			Board: manifest.BoardSection{RankBy: "throughput", Pick: true},
			Phase: "upcoming",
		},
	)
}

// problemServer is a fake API for twoProblemLab that records what it saw.
type problemServer struct {
	t   *testing.T
	pub ed25519.PublicKey
	lab labView

	mu            sync.Mutex
	paths         []string
	submits       []submitCapture
	submitProblem []string
	labSigned     bool
}

func newProblemServer(t *testing.T, pub ed25519.PublicKey) (*problemServer, *httptest.Server) {
	ps := &problemServer{t: t, pub: pub, lab: twoProblemLab()}
	srv := httptest.NewServer(http.HandlerFunc(ps.serve))
	t.Cleanup(srv.Close)
	return ps, srv
}

func (ps *problemServer) serve(w http.ResponseWriter, r *http.Request) {
	t := ps.t
	ps.mu.Lock()
	ps.paths = append(ps.paths, r.Method+" "+r.URL.Path)
	ps.mu.Unlock()

	if r.Method == http.MethodGet && r.URL.Path == "/api/labs/sorting" {
		lab := ps.lab
		if r.Header.Get("X-LabKit-Signature") != "" {
			if err := verifySignedRequest(t, r, r.URL.Path, nil, ps.pub); err != nil {
				t.Errorf("lab request signature: %v", err)
			}
			ps.mu.Lock()
			ps.labSigned = true
			ps.mu.Unlock()
			lab.Viewer = &labViewer{Problems: []problemStanding{
				{ProblemID: "sort", Rank: 2, Ranked: 5, Score: &boardScoreResponse{MetricID: "throughput", Value: 3.5}, Quota: &quotaSummaryResponse{Daily: 10, Used: 3, Left: 7}},
				{ProblemID: "merge", Ranked: 0, Quota: &quotaSummaryResponse{Daily: 4, Left: 4}},
			}}
		}
		writeLabView(t, w, lab)
		return
	}
	if maybeServeSubmitPrecheck(t, w, r, ps.pub) {
		return
	}
	const prefix = "/api/labs/sorting/problems/"
	rest, ok := strings.CutPrefix(r.URL.Path, prefix)
	if !ok {
		http.NotFound(w, r)
		return
	}
	problemID, action, _ := strings.Cut(rest, "/")
	if ps.lab.problem(problemID) == nil {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"problem_not_found","message":"Problem not found"}}`))
		return
	}
	switch {
	case r.Method == http.MethodPost && action == "submit":
		capture := captureProblemSubmitRequest(t, r, ps.pub, problemID)
		ps.mu.Lock()
		ps.submits = append(ps.submits, capture)
		ps.submitProblem = append(ps.submitProblem, problemID)
		ps.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "11111111-1111-7111-8111-111111111111", "status": "queued"})
	case r.Method == http.MethodGet && action == "board":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"lab_id": "sorting", "problem_id": problemID, "selected_metric": "throughput",
			"metrics": []map[string]any{{"id": "throughput", "name": "Throughput", "sort": "desc", "selected": true}},
			"rows":    []map[string]any{{"rank": 1, "nickname": "Ada", "scores": []map[string]any{{"metric_id": "throughput", "value": 9}}, "updated_at": "2026-03-31T10:00:00Z"}},
		})
	case r.Method == http.MethodGet && action == "history":
		if err := verifySignedRequest(t, r, r.URL.Path, nil, ps.pub); err != nil {
			t.Errorf("history signature: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"submissions": []map[string]any{
			{"id": "22222222-2222-7222-8222-222222222222", "status": "done", "verdict": "scored", "created_at": "2026-03-31T10:00:00Z"},
		}})
	case r.Method == http.MethodGet && strings.HasPrefix(action, "submissions/"):
		if err := verifySignedRequest(t, r, r.URL.Path, nil, ps.pub); err != nil {
			t.Errorf("detail signature: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": strings.TrimPrefix(action, "submissions/"), "status": "done", "verdict": "scored",
			"created_at": "2026-03-31T10:00:00Z", "scores": []map[string]any{{"metric_id": "latency", "value": 12}},
		})
	case r.Method == http.MethodPut && action == "track":
		update := captureJSONUpdateRequest(t, r, r.URL.Path, ps.pub)
		_ = json.NewEncoder(w).Encode(map[string]any{"lab_id": "sorting", "problem_id": problemID, "track": update.body["track"], "pick": true})
	default:
		http.NotFound(w, r)
	}
}

func (ps *problemServer) requests() []string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return append([]string(nil), ps.paths...)
}

func (ps *problemServer) sawRequest(want string) bool {
	for _, got := range ps.requests() {
		if got == want {
			return true
		}
	}
	return false
}

// problemFixture is an authorized CLI pointed at a problemServer.
type problemFixture struct {
	server *problemServer
	url    string
	deps   *Dependencies
	out    *bytes.Buffer
}

func newProblemFixture(t *testing.T) problemFixture {
	t.Helper()
	configDir := t.TempDir()
	keyPath := filepath.Join(configDir, "id_ed25519")
	pub, priv := mustWriteConfigAndKey(t, configDir, keyPath, "", 11)
	if err := keycrypto.WritePrivateKey(keyPath, priv); err != nil {
		t.Fatalf("WritePrivateKey() error = %v", err)
	}
	ps, srv := newProblemServer(t, pub)
	out := &bytes.Buffer{}
	return problemFixture{
		server: ps,
		url:    srv.URL,
		out:    out,
		deps: &Dependencies{
			ConfigDir:         configDir,
			ServerURLOverride: srv.URL,
			HTTPClient:        srv.Client(),
			Now:               func() time.Time { return time.Date(2026, 3, 31, 12, 0, 0, 0, time.UTC) },
			Out:               out,
			Err:               io.Discard,
		},
	}
}

func (f problemFixture) run(t *testing.T, args ...string) error {
	t.Helper()
	cmd := NewRootCommand(f.deps)
	cmd.SetArgs(args)
	return cmd.Execute()
}

// writeMaterialPack writes .labkit/config.toml for lab "sorting" under root
// with the given problem → dir mappings, and creates the dirs.
func writeMaterialPack(t *testing.T, root, serverURL string, dirs map[string]string) {
	t.Helper()
	var b strings.Builder
	b.WriteString("server_url = " + strconv.Quote(serverURL) + "\nlab = \"sorting\"\n")
	for id, dir := range dirs {
		b.WriteString("\n[problems." + id + "]\ndir = " + strconv.Quote(dir) + "\n")
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
	}
	path := config.ProjectConfigPath(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}

var packDirs = map[string]string{"sort": "levels/L1_sort", "merge": "levels/L2_merge"}

func TestParseLabFlag(t *testing.T) {
	cases := []struct {
		raw, lab, problem string
		wantErr           bool
	}{
		{raw: "", lab: "", problem: ""},
		{raw: "perflab", lab: "perflab"},
		{raw: "perflab/p1", lab: "perflab", problem: "p1"},
		{raw: " perflab/p1 ", lab: "perflab", problem: "p1"},
		{raw: "perflab/", wantErr: true},
		{raw: "/p1", wantErr: true},
		{raw: "perflab/p1/x", wantErr: true},
	}
	for _, tc := range cases {
		lab, problem, err := parseLabFlag(tc.raw)
		if (err != nil) != tc.wantErr {
			t.Fatalf("parseLabFlag(%q) error = %v, wantErr %v", tc.raw, err, tc.wantErr)
		}
		if lab != tc.lab || problem != tc.problem {
			t.Fatalf("parseLabFlag(%q) = %q, %q; want %q, %q", tc.raw, lab, problem, tc.lab, tc.problem)
		}
	}
}

func TestSubmitUsesProblemFromLabFlag(t *testing.T) {
	f := newProblemFixture(t)
	dir := t.TempDir()
	mergePath := filepath.Join(dir, "merge.c")
	notesPath := filepath.Join(dir, "notes.md")
	mustWriteFile(t, mergePath, []byte("merge"))
	mustWriteFile(t, notesPath, []byte("notes"))

	if err := f.run(t, "--lab", "sorting/merge", "submit", "--no-wait", mergePath, notesPath); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := f.server.submitProblem; len(got) != 1 || got[0] != "merge" {
		t.Fatalf("submitted problems = %v, want [merge]", got)
	}
	if !strings.Contains(f.out.String(), "Submitting  sorting/merge") {
		t.Fatalf("stdout = %q, want lab/problem in submit header", f.out.String())
	}
}

func TestSubmitUsesPositionalProblemBeforeFiles(t *testing.T) {
	f := newProblemFixture(t)
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.c")
	mustWriteFile(t, mainPath, []byte("int main;"))

	if err := f.run(t, "--lab", "sorting", "submit", "--no-wait", "sort", mainPath); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := f.server.submitProblem; len(got) != 1 || got[0] != "sort" {
		t.Fatalf("submitted problems = %v, want [sort]", got)
	}
	if got := f.server.submits[0].files["main.c"]; got != "int main;" {
		t.Fatalf("main.c = %q, want file contents", got)
	}
}

func TestSubmitRejectsConflictingFlagAndPositionalProblem(t *testing.T) {
	f := newProblemFixture(t)
	mainPath := filepath.Join(t.TempDir(), "main.c")
	mustWriteFile(t, mainPath, []byte("x"))

	err := f.run(t, "--lab", "sorting/merge", "submit", "sort", mainPath)
	if err == nil || !strings.Contains(err.Error(), `"merge"`) || !strings.Contains(err.Error(), `"sort"`) {
		t.Fatalf("Execute() error = %v, want conflict naming both problems", err)
	}
	if len(f.server.submits) != 0 {
		t.Fatal("submission was posted despite conflicting problems")
	}
}

func TestSubmitResolvesProblemFromMappedDirAndCollectsFiles(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	mergeDir := filepath.Join(root, "levels", "L2_merge")
	mustWriteFile(t, filepath.Join(mergeDir, "merge.c"), []byte("merge body"))
	mustWriteFile(t, filepath.Join(mergeDir, "notes.md"), []byte("notes body"))
	t.Chdir(mergeDir)

	if err := f.run(t, "submit", "--no-wait"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := f.server.submitProblem; len(got) != 1 || got[0] != "merge" {
		t.Fatalf("submitted problems = %v, want [merge]", got)
	}
	files := f.server.submits[0].files
	if files["merge.c"] != "merge body" || files["notes.md"] != "notes body" || len(files) != 2 {
		t.Fatalf("submitted files = %v, want merge.c and notes.md from the problem dir", files)
	}
}

func TestSubmitFromNestedSubdirCollectsFromMappedDirRoot(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	sortDir := filepath.Join(root, "levels", "L1_sort")
	mustWriteFile(t, filepath.Join(sortDir, "main.c"), []byte("from mapped dir"))
	nested := filepath.Join(sortDir, "build", "obj")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	t.Chdir(nested)

	if err := f.run(t, "submit", "--no-wait"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := f.server.submitProblem; len(got) != 1 || got[0] != "sort" {
		t.Fatalf("submitted problems = %v, want [sort]", got)
	}
	if got := f.server.submits[0].files["main.c"]; got != "from mapped dir" {
		t.Fatalf("main.c = %q, want contents from the mapped dir", got)
	}
}

func TestSubmitFromProjectRootWithPositionalProblemCollectsFromMappedDir(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	mustWriteFile(t, filepath.Join(root, "levels", "L1_sort", "main.c"), []byte("sort body"))
	t.Chdir(root)

	if err := f.run(t, "submit", "--no-wait", "sort"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := f.server.submitProblem; len(got) != 1 || got[0] != "sort" {
		t.Fatalf("submitted problems = %v, want [sort]", got)
	}
	if got := f.server.submits[0].files["main.c"]; got != "sort body" {
		t.Fatalf("main.c = %q, want contents from levels/L1_sort", got)
	}
}

func TestSubmitReportsMissingFileInProblemDir(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	mustWriteFile(t, filepath.Join(root, "levels", "L2_merge", "merge.c"), []byte("merge"))
	t.Chdir(root)

	err := f.run(t, "submit", "merge")
	if err == nil || !strings.Contains(err.Error(), "but notes.md is missing from levels/L2_merge") {
		t.Fatalf("Execute() error = %v, want only notes.md reported missing from levels/L2_merge", err)
	}
	if len(f.server.submits) != 0 {
		t.Fatal("submission was posted despite a missing file")
	}
}

func TestSubmitWithLabOnlyConfigRequiresExplicitProblem(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, nil)
	mainPath := filepath.Join(root, "main.c")
	mustWriteFile(t, mainPath, []byte("x"))
	t.Chdir(root)

	err := f.run(t, "submit", mainPath)
	if err == nil || !strings.Contains(err.Error(), "problems: sort, merge") {
		t.Fatalf("Execute() error = %v, want error listing the lab's problems", err)
	}
	if len(f.server.submits) != 0 {
		t.Fatal("submission was posted without a problem")
	}

	// Naming the problem is enough, but without a dir mapping the files must
	// be given explicitly.
	if err := f.run(t, "submit", "--no-wait", "sort", mainPath); err != nil {
		t.Fatalf("Execute(submit sort main.c) error = %v", err)
	}
	if err := f.run(t, "submit", "sort"); err == nil || !strings.Contains(err.Error(), "pass the files") {
		t.Fatalf("Execute(submit sort) error = %v, want request to pass files", err)
	}
}

func TestProjectMappingAppliesOnlyToItsOwnLab(t *testing.T) {
	root := t.TempDir()
	writeMaterialPack(t, root, "http://placeholder.invalid", packDirs)
	t.Chdir(filepath.Join(root, "levels", "L1_sort"))
	deps := &Dependencies{ConfigDir: t.TempDir()}
	cfg, err := resolveConfig(deps)
	if err != nil {
		t.Fatalf("resolveConfig() error = %v", err)
	}

	own, err := resolveLabTarget(deps, cfg)
	if err != nil {
		t.Fatalf("resolveLabTarget() error = %v", err)
	}
	if own.LabID != "sorting" || own.cwdProblem != "sort" || own.project == nil {
		t.Fatalf("own lab target = %+v, want sorting with cwd problem sort", own)
	}

	deps.Lab = "other"
	other, err := resolveLabTarget(deps, cfg)
	if err != nil {
		t.Fatalf("resolveLabTarget(--lab other) error = %v", err)
	}
	if other.LabID != "other" || other.cwdProblem != "" || other.project != nil {
		t.Fatalf("other lab target = %+v, want lab other without the sorting mapping", other)
	}
}

func TestLabFlagProblemOverridesMappedDir(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	t.Chdir(filepath.Join(root, "levels", "L1_sort"))

	if err := f.run(t, "--lab", "sorting/merge", "board"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.sawRequest("GET /api/labs/sorting/problems/merge/board") || f.server.sawRequest("GET /api/labs/sorting/problems/sort/board") {
		t.Fatalf("requests = %v, want only the merge board", f.server.requests())
	}
}

func TestBoardResolvesProblemFromMappedDir(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	t.Chdir(filepath.Join(root, "levels", "L1_sort"))

	if err := f.run(t, "board"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.sawRequest("GET /api/labs/sorting/problems/sort/board") {
		t.Fatalf("requests = %v, want sort board", f.server.requests())
	}
	plain := stripANSIForTest(f.out.String())
	if !strings.Contains(plain, "Leaderboard · Sorting / P1 Quick Sort") {
		t.Fatalf("stdout = %q, want lab / problem heading", plain)
	}
}

func TestBoardPositionalProblemOverridesMappedDir(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	t.Chdir(filepath.Join(root, "levels", "L1_sort"))

	if err := f.run(t, "board", "merge"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.sawRequest("GET /api/labs/sorting/problems/merge/board") {
		t.Fatalf("requests = %v, want merge board", f.server.requests())
	}
	if !strings.Contains(stripANSIForTest(f.out.String()), "Sorting / P2 Merge Sort") {
		t.Fatalf("stdout = %q, want P2 heading", f.out.String())
	}
}

func TestBoardRejectsUnknownPositionalProblem(t *testing.T) {
	f := newProblemFixture(t)
	err := f.run(t, "--lab", "sorting", "board", "heap")
	if err == nil || !strings.Contains(err.Error(), `"heap"`) || !strings.Contains(err.Error(), "problems: sort, merge") {
		t.Fatalf("Execute() error = %v, want unknown problem with choices", err)
	}
}

func TestBoardWithoutProblemShowsSignedLabOverview(t *testing.T) {
	f := newProblemFixture(t)
	if err := f.run(t, "--lab", "sorting", "board"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.labSigned {
		t.Fatal("lab overview request was not signed; viewer standings need a signed request")
	}
	for _, req := range f.server.requests() {
		if strings.Contains(req, "/board") {
			t.Fatalf("requests = %v, want no per-problem board request for the overview", f.server.requests())
		}
	}
	plain := stripANSIForTest(f.out.String())
	for _, want := range []string{"Sorting", "2 problems", "P1 Quick Sort", "P2 Merge Sort", "upcoming", "2/5", "3.5x", "7/10 left", "—/0", "4/4 left"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("stdout = %q, want %q", plain, want)
		}
	}
	if strings.Contains(plain, "auth to see") {
		t.Fatalf("stdout = %q, want no sign-in hint for a signed overview", plain)
	}
}

func TestBoardOverviewWithoutKeyShowsPublicColumns(t *testing.T) {
	ps, srv := newProblemServer(t, nil)
	var out bytes.Buffer
	deps := &Dependencies{
		ConfigDir:         t.TempDir(),
		ServerURLOverride: srv.URL,
		HTTPClient:        srv.Client(),
		Out:               &out,
		Err:               io.Discard,
	}
	cmd := NewRootCommand(deps)
	cmd.SetArgs([]string{"--lab", "sorting", "board"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if ps.labSigned {
		t.Fatal("lab request was signed without a key")
	}
	plain := stripANSIForTest(out.String())
	for _, want := range []string{"P1 Quick Sort", "P2 Merge Sort", "auth to see your rank"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("stdout = %q, want %q", plain, want)
		}
	}
}

func TestBoardOverviewFallsBackToPublicLabWhenSignatureRejected(t *testing.T) {
	configDir := t.TempDir()
	keyPath := filepath.Join(configDir, "id_ed25519")
	_, priv := mustWriteConfigAndKey(t, configDir, keyPath, "", 11)
	if err := keycrypto.WritePrivateKey(keyPath, priv); err != nil {
		t.Fatalf("WritePrivateKey() error = %v", err)
	}
	var signedCalls, publicCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/labs/sorting" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-LabKit-Signature") != "" {
			signedCalls++
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"unknown key"}}`))
			return
		}
		publicCalls++
		writeLabView(t, w, twoProblemLab())
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	cmd := NewRootCommand(&Dependencies{ConfigDir: configDir, ServerURLOverride: srv.URL, HTTPClient: srv.Client(), Out: &out, Err: &errOut})
	cmd.SetArgs([]string{"--lab", "sorting", "board"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if signedCalls != 1 || publicCalls != 1 {
		t.Fatalf("signed/public lab calls = %d/%d, want 1/1", signedCalls, publicCalls)
	}
	if !strings.Contains(errOut.String(), "unauthorized") {
		t.Fatalf("stderr = %q, want unauthorized warning", errOut.String())
	}
	plain := stripANSIForTest(out.String())
	if !strings.Contains(plain, "P2 Merge Sort") || !strings.Contains(plain, "auth to see your rank") {
		t.Fatalf("stdout = %q, want public overview", plain)
	}
}

// TestLabViewDecodesServerJSON pins the CLI's lab DTO to the server's JSON
// (labs.Lab / labs.Problem plus the lab detail viewer), transcribed by hand
// so a drifting tag on either side shows up here.
func TestLabViewDecodesServerJSON(t *testing.T) {
	raw := `{
		"id": "perflab", "name": "Perf Lab", "description": "intro",
		"schedule": {"visible": "2026-12-01T00:00:00+08:00", "open": "2026-12-02T00:00:00+08:00", "close": "2026-12-21T23:59:00+08:00"},
		"phase": "open", "visible": true,
		"problems": [{
			"id": "p1", "name": "Edge Detection", "description": "",
			"submit": {"files": ["kernel.c"], "max_size": "256KB"},
			"eval": {"timeout": 120},
			"quota": {"daily": 10, "free": ["build_failed"]},
			"metrics": [{"id": "speedup", "name": "Speedup", "sort": "desc", "unit": "x"}],
			"board": {"rank_by": "speedup", "pick": false, "rank_all": null},
			"schedule": {"open": "2026-12-02T00:00:00+08:00", "close": "2026-12-21T23:59:00+08:00"},
			"schedule_override": {},
			"phase": "open"
		}],
		"manifest_updated_at": "2026-12-01T00:00:00Z",
		"viewer": {"problems": [{"problem_id": "p1", "rank": 3, "ranked": 40,
			"score": {"metric_id": "speedup", "value": 2.5},
			"quota": {"daily": 10, "used": 2, "left": 8, "reset_hint": "00:00"}}]}
	}`
	var lab labView
	if err := json.Unmarshal([]byte(raw), &lab); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	p := lab.problem("p1")
	if p == nil {
		t.Fatalf("lab.Problems = %+v, want p1", lab.Problems)
	}
	if lab.Phase != "open" || lab.Schedule.Close.IsZero() || p.Phase != "open" || p.Schedule.Close.IsZero() {
		t.Fatalf("lab = %+v, want phases and close times decoded", lab)
	}
	if len(p.Submit.Files) != 1 || p.Submit.Files[0] != "kernel.c" || p.Board.RankBy != "speedup" || len(p.Metrics) != 1 || p.Metrics[0].Unit != "x" {
		t.Fatalf("problem = %+v, want submit, board and metrics decoded", *p)
	}
	if lab.Viewer == nil || len(lab.Viewer.Problems) != 1 {
		t.Fatalf("viewer = %+v, want one standing", lab.Viewer)
	}
	st := lab.Viewer.Problems[0]
	if st.ProblemID != "p1" || st.Rank != 3 || st.Ranked != 40 || st.Score == nil || st.Score.Value != 2.5 || st.Quota == nil || st.Quota.Left != 8 {
		t.Fatalf("standing = %+v, want rank, score and quota decoded", st)
	}
	if got := lab.problemTitle(*p); got != "Perf Lab / P1 Edge Detection" {
		t.Fatalf("problemTitle() = %q, want %q", got, "Perf Lab / P1 Edge Detection")
	}

	var list labListResponse
	if err := json.Unmarshal([]byte(`{"labs": [`+raw+`]}`), &list); err != nil {
		t.Fatalf("Unmarshal(list) error = %v", err)
	}
	if len(list.Labs) != 1 || list.Labs[0].ID != "perflab" {
		t.Fatalf("list = %+v, want perflab", list)
	}
}

func TestBoardByWithoutProblemIsAnError(t *testing.T) {
	f := newProblemFixture(t)
	err := f.run(t, "--lab", "sorting", "board", "--by", "latency")
	if err == nil || !strings.Contains(err.Error(), "problems: sort, merge") {
		t.Fatalf("Execute() error = %v, want problem required for --by", err)
	}
}

func TestHistoryWithoutProblemListsProblems(t *testing.T) {
	f := newProblemFixture(t)
	err := f.run(t, "--lab", "sorting", "history")
	if err == nil || !strings.Contains(err.Error(), "problems: sort, merge") {
		t.Fatalf("Execute() error = %v, want error listing problems", err)
	}
}

func TestHistoryPositionalProblem(t *testing.T) {
	f := newProblemFixture(t)
	if err := f.run(t, "--lab", "sorting", "history", "merge"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.sawRequest("GET /api/labs/sorting/problems/merge/history") {
		t.Fatalf("requests = %v, want merge history", f.server.requests())
	}
	if !strings.Contains(stripANSIForTest(f.out.String()), "Submission history · Sorting / P2 Merge Sort") {
		t.Fatalf("stdout = %q, want lab / problem heading", f.out.String())
	}
}

func TestHistoryPositionalProblemAndSubmissionID(t *testing.T) {
	f := newProblemFixture(t)
	id := "33333333-3333-7333-8333-333333333333"
	if err := f.run(t, "--lab", "sorting", "history", "merge", id); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.sawRequest("GET /api/labs/sorting/problems/merge/submissions/" + id) {
		t.Fatalf("requests = %v, want merge submission detail", f.server.requests())
	}
	if !strings.Contains(stripANSIForTest(f.out.String()), "12ms") {
		t.Fatalf("stdout = %q, want latency score with the problem's unit", f.out.String())
	}
}

func TestHistorySubmissionIDWithProblemFromMappedDir(t *testing.T) {
	f := newProblemFixture(t)
	root := t.TempDir()
	writeMaterialPack(t, root, f.url, packDirs)
	t.Chdir(filepath.Join(root, "levels", "L2_merge"))
	id := "44444444-4444-7444-8444-444444444444"

	if err := f.run(t, "history", id); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.sawRequest("GET /api/labs/sorting/problems/merge/submissions/" + id) {
		t.Fatalf("requests = %v, want merge submission detail", f.server.requests())
	}
}

func TestTrackPositionalProblem(t *testing.T) {
	f := newProblemFixture(t)
	if err := f.run(t, "--lab", "sorting", "track", "merge", "latency"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !f.server.sawRequest("PUT /api/labs/sorting/problems/merge/track") {
		t.Fatalf("requests = %v, want merge track update", f.server.requests())
	}
	if !strings.Contains(stripANSIForTest(f.out.String()), "Sorting / P2 Merge Sort") {
		t.Fatalf("stdout = %q, want lab / problem in confirmation", f.out.String())
	}
}

func TestLabsCommandListsLabsAndProblems(t *testing.T) {
	lab := twoProblemLab()
	lab.Problems[1].Schedule = problemWindow{Close: time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)}
	other := labView{ID: "cache", Name: "Cache Lab", Phase: "upcoming", Problems: []problemView{{ID: "c1", Name: "Simulator", Phase: "upcoming"}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/labs" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(labListResponse{Labs: []labView{lab, other}})
	}))
	defer srv.Close()
	var out bytes.Buffer
	cmd := NewRootCommand(&Dependencies{ConfigDir: t.TempDir(), ServerURLOverride: srv.URL, HTTPClient: srv.Client(), Out: &out, Err: io.Discard})
	cmd.SetArgs([]string{"labs"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	plain := stripANSIForTest(out.String())
	for _, want := range []string{
		"Labs · 2",
		"Sorting  sorting · open · closes " + formatDeadline(lab.Schedule.Close),
		"sort", "Quick Sort", "merge", "Merge Sort", "upcoming",
		"closes " + formatDeadline(lab.Problems[1].Schedule.Close),
		"Cache Lab  cache", "c1", "Simulator",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("stdout = %q, want %q", plain, want)
		}
	}
	if strings.Index(plain, "Quick Sort") > strings.Index(plain, "Merge Sort") {
		t.Fatalf("stdout = %q, want problems in authored order", plain)
	}
}

func TestClientOutdatedErrorSurfacesServerMessage(t *testing.T) {
	const message = "CLI 版本过旧，请运行 labkit update"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusGone)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "client_outdated", "message": message}})
	}))
	defer srv.Close()
	cmd := NewRootCommand(&Dependencies{ConfigDir: t.TempDir(), ServerURLOverride: srv.URL, HTTPClient: srv.Client(), Out: io.Discard, Err: io.Discard})
	cmd.SetArgs([]string{"labs"})
	err := cmd.Execute()
	if err == nil || err.Error() != message {
		t.Fatalf("Execute() error = %v, want exactly %q", err, message)
	}
}
