package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"labkit.local/apps/worker/internal/runtime"
	"labkit.local/apps/worker/internal/service/evaluation"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/evaluator"
	"labkit.local/packages/go/jobs"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestRuntimeHandlerPersistsScoredResultAndAcknowledgesDone(t *testing.T) {
	tctx := context.Background()
	artifactRoot := t.TempDir()
	submissionID := uuid.MustParse("11111111-1111-7111-8111-111111111111")
	jobID := uuid.MustParse("22222222-2222-7222-8222-222222222222")

	if err := os.MkdirAll(filepath.Join(artifactRoot, "lab/1"), 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(artifactRoot, "lab/1/artifact.tar.gz"), mustArchive(t, map[string]string{
		"answer.txt": "hello world\n",
	}), 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}

	queries := newFakeRuntimeQueries(t, sqlc.Submissions{
		ID:          submissionID,
		UserID:      1,
		LabID:       "runtime-lab",
		ProblemID:   "answer",
		ArtifactKey: "lab/1/artifact.tar.gz",
	})
	queue := &fakeRuntimeQueue{}
	persister := &fakeRuntimePersister{}
	runner := &fakeRuntimeRunner{
		result: runtime.RunResult{
			Result: evaluator.Result{
				Verdict: evaluator.VerdictScored,
				Scores: map[string]float64{
					"score": 97.5,
				},
				Message: "ok",
			},
		},
	}

	handler := &runtimeHandler{
		workerID:     "worker-test",
		queue:        queue,
		queries:      queries,
		persister:    persister,
		artifactRoot: artifactRoot,
		now: func() time.Time {
			return time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
		},
		runner:         runner,
		imageInspector: fakeImageInspector{digest: "sha256:test"},
	}

	if err := handler.Handle(tctx, &sqlc.EvaluationJobs{ID: jobID, SubmissionID: submissionID}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if persister.markRunningCalls != 1 {
		t.Fatalf("markRunningCalls = %d, want 1", persister.markRunningCalls)
	}
	if persister.runningSubmissionID != submissionID {
		t.Fatalf("running submission id = %v, want %v", persister.runningSubmissionID, submissionID)
	}
	if got := persister.runningStartedAt; !got.Equal(time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("running started_at = %v, want fixed test time", got)
	}
	if queue.status != jobs.StatusDone {
		t.Fatalf("ack status = %q, want %q", queue.status, jobs.StatusDone)
	}
	if queue.lastError != "" {
		t.Fatalf("ack last error = %q, want empty", queue.lastError)
	}
	if persister.input.ImageDigest != "sha256:test" {
		t.Fatalf("image digest = %q, want %q", persister.input.ImageDigest, "sha256:test")
	}
	if got := persister.input.Result.Verdict; got != evaluator.VerdictScored {
		t.Fatalf("verdict = %q, want %q", got, evaluator.VerdictScored)
	}
	if queries.requestedLabID != "runtime-lab" {
		t.Fatalf("loaded lab = %q, want %q", queries.requestedLabID, "runtime-lab")
	}
	// The lab's first problem uses another image; this one proves the handler
	// evaluated the problem the submission was made to.
	if runner.req.Image != "registry.example.edu/runtime-eval:latest" {
		t.Fatalf("runner image = %q", runner.req.Image)
	}
	if got := runner.req.Timeout; got != 30*time.Second {
		t.Fatalf("runner timeout = %v, want 30s", got)
	}
	if runner.req.Manifest == nil || runner.req.Manifest.ID != "answer" {
		t.Fatalf("runner manifest = %#v, want problem %q", runner.req.Manifest, "answer")
	}
	if persister.input.Manifest == nil || persister.input.Manifest.ID != "answer" {
		t.Fatalf("persisted manifest = %#v, want problem %q", persister.input.Manifest, "answer")
	}
	if string(runner.answerContent) != "hello world\n" {
		t.Fatalf("submission content = %q", string(runner.answerContent))
	}
}

func TestRuntimeHandlerMapsRunnerErrorToSubmissionErrorAndAcknowledgesError(t *testing.T) {
	tctx := context.Background()
	artifactRoot := t.TempDir()
	submissionID := uuid.MustParse("33333333-3333-7333-8333-333333333333")
	jobID := uuid.MustParse("44444444-4444-7444-8444-444444444444")

	if err := os.MkdirAll(filepath.Join(artifactRoot, "lab/1"), 0o755); err != nil {
		t.Fatalf("mkdir artifact dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(artifactRoot, "lab/1/artifact.tar.gz"), mustArchive(t, map[string]string{
		"answer.txt": "boom\n",
	}), 0o644); err != nil {
		t.Fatalf("write artifact: %v", err)
	}

	handler := &runtimeHandler{
		workerID: "worker-test",
		queue:    &fakeRuntimeQueue{},
		queries: newFakeRuntimeQueries(t, sqlc.Submissions{
			ID:          submissionID,
			UserID:      1,
			LabID:       "runtime-lab",
			ProblemID:   "answer",
			ArtifactKey: "lab/1/artifact.tar.gz",
		}),
		persister:    &fakeRuntimePersister{},
		artifactRoot: artifactRoot,
		now: func() time.Time {
			return time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
		},
		runner:         &fakeRuntimeRunner{err: errors.New("docker create failed")},
		imageInspector: fakeImageInspector{},
	}

	queue := handler.queue.(*fakeRuntimeQueue)
	persister := handler.persister.(*fakeRuntimePersister)

	if err := handler.Handle(tctx, &sqlc.EvaluationJobs{ID: jobID, SubmissionID: submissionID}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}

	if queue.status != jobs.StatusError {
		t.Fatalf("ack status = %q, want %q", queue.status, jobs.StatusError)
	}
	if got := persister.input.Result.Verdict; got != evaluator.VerdictError {
		t.Fatalf("verdict = %q, want %q", got, evaluator.VerdictError)
	}
	if persister.input.Result.Message == "" {
		t.Fatal("error verdict message is empty")
	}
}

func TestRuntimeHandlerFailsWhenSubmissionProblemIsNotInLab(t *testing.T) {
	queue := &fakeRuntimeQueue{}
	persister := &fakeRuntimePersister{}
	runner := &fakeRuntimeRunner{}
	handler := &runtimeHandler{
		workerID: "worker-test",
		queue:    queue,
		queries: newFakeRuntimeQueries(t, sqlc.Submissions{
			ID:          uuid.MustParse("55555555-5555-7555-8555-555555555555"),
			UserID:      1,
			LabID:       "runtime-lab",
			ProblemID:   "removed",
			ArtifactKey: "lab/1/artifact.tar.gz",
		}),
		persister:      persister,
		artifactRoot:   t.TempDir(),
		runner:         runner,
		imageInspector: fakeImageInspector{},
	}

	err := handler.Handle(context.Background(), &sqlc.EvaluationJobs{
		ID:           uuid.MustParse("66666666-6666-7666-8666-666666666666"),
		SubmissionID: uuid.MustParse("55555555-5555-7555-8555-555555555555"),
	})
	if err == nil || !strings.Contains(err.Error(), `lab "runtime-lab" has no problem "removed"`) {
		t.Fatalf("Handle() error = %v, want missing problem error", err)
	}
	if persister.markRunningCalls != 0 || queue.status != "" || runner.req.Manifest != nil {
		t.Fatalf("handler acted on a submission to a missing problem: markRunning=%d ack=%q runner=%#v",
			persister.markRunningCalls, queue.status, runner.req)
	}
}

// testRuntimeLab is a two-problem lab. Only "answer" matches the test
// archives; "warmup" is listed first so that picking the wrong problem shows.
func testRuntimeLab(t *testing.T) *manifest.LabManifest {
	t.Helper()

	lab, err := manifest.AssembleLab(manifest.LabHeader{
		Lab: manifest.LabInfo{
			ID:   "runtime-lab",
			Name: "Runtime Lab",
		},
		Schedule: manifest.Schedule{
			Open:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			Close: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		},
	}, []manifest.Problem{
		{
			ID:   "warmup",
			Name: "Warmup",
			Submit: manifest.SubmitSection{
				Files: []string{"warmup.txt"},
			},
			Eval: manifest.EvalSection{
				Image:   "registry.example.edu/warmup-eval:latest",
				Timeout: 10,
			},
			Quota: manifest.QuotaSection{
				Daily: 3,
			},
			Metrics: []manifest.MetricSection{
				{ID: "score", Name: "Score", Sort: manifest.MetricSortDesc},
			},
		},
		{
			ID:   "answer",
			Name: "Answer",
			Submit: manifest.SubmitSection{
				Files:   []string{"answer.txt"},
				MaxSize: "1MB",
			},
			Eval: manifest.EvalSection{
				Image:   "registry.example.edu/runtime-eval:latest",
				Timeout: 30,
			},
			Quota: manifest.QuotaSection{
				Daily: 3,
			},
			Metrics: []manifest.MetricSection{
				{ID: "score", Name: "Score", Sort: manifest.MetricSortDesc},
			},
			Board: manifest.BoardSection{
				RankBy: "score",
			},
		},
	})
	if err != nil {
		t.Fatalf("manifest.AssembleLab() error = %v", err)
	}
	return lab
}

// newFakeRuntimeQueries stores testRuntimeLab the way the API does: the lab
// header on the lab row and each problem on its own row.
func newFakeRuntimeQueries(t *testing.T, submission sqlc.Submissions) *fakeRuntimeQueries {
	t.Helper()

	lab := testRuntimeLab(t)
	header, err := json.Marshal(lab.Header())
	if err != nil {
		t.Fatalf("marshal lab header: %v", err)
	}
	q := &fakeRuntimeQueries{
		submission: submission,
		lab:        sqlc.Labs{ID: lab.Lab.ID, Name: lab.Lab.Name, Manifest: header},
	}
	for i, p := range lab.Problems {
		stored, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal problem %q: %v", p.ID, err)
		}
		q.problems = append(q.problems, sqlc.Problems{
			LabID:    lab.Lab.ID,
			ID:       p.ID,
			Name:     p.Name,
			Manifest: stored,
			Position: int32(i),
		})
	}
	return q
}

func mustArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(content)),
		}); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("write content: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

type fakeRuntimeQueries struct {
	submission     sqlc.Submissions
	lab            sqlc.Labs
	problems       []sqlc.Problems
	requestedLabID string
}

func (q *fakeRuntimeQueries) GetSubmission(context.Context, uuid.UUID) (sqlc.Submissions, error) {
	return q.submission, nil
}

func (q *fakeRuntimeQueries) GetLab(_ context.Context, id string) (sqlc.Labs, error) {
	q.requestedLabID = id
	if id != q.lab.ID {
		return sqlc.Labs{}, pgx.ErrNoRows
	}
	return q.lab, nil
}

func (q *fakeRuntimeQueries) ListProblemsByLab(_ context.Context, labID string) ([]sqlc.Problems, error) {
	if labID != q.lab.ID {
		return nil, nil
	}
	return q.problems, nil
}

type fakeRuntimeQueue struct {
	status    string
	lastError string
}

func (q *fakeRuntimeQueue) Acknowledge(_ context.Context, _ uuid.UUID, _ string, status, lastError string) error {
	q.status = status
	q.lastError = lastError
	return nil
}

type fakeRuntimePersister struct {
	input               evaluation.PersistInput
	markRunningCalls    int
	runningSubmissionID uuid.UUID
	runningStartedAt    time.Time
}

func (p *fakeRuntimePersister) MarkRunning(_ context.Context, submissionID uuid.UUID, startedAt time.Time) error {
	p.markRunningCalls++
	p.runningSubmissionID = submissionID
	p.runningStartedAt = startedAt
	return nil
}

func (p *fakeRuntimePersister) Persist(_ context.Context, input evaluation.PersistInput) error {
	p.input = input
	return nil
}

type fakeRuntimeRunner struct {
	req           runtime.RunRequest
	result        runtime.RunResult
	err           error
	answerContent []byte
}

func (r *fakeRuntimeRunner) Evaluate(_ context.Context, req runtime.RunRequest) (runtime.RunResult, error) {
	r.req = req
	if data, err := os.ReadFile(filepath.Join(req.SubmissionDir, "answer.txt")); err == nil {
		r.answerContent = append([]byte(nil), data...)
	}
	if r.err != nil {
		return runtime.RunResult{}, r.err
	}
	return r.result, nil
}

type fakeImageInspector struct {
	digest string
	err    error
}

func (i fakeImageInspector) Resolve(context.Context, string) (string, error) {
	return i.digest, i.err
}

var _ queryStore = (*fakeRuntimeQueries)(nil)
var _ jobAcknowledger = (*fakeRuntimeQueue)(nil)
var _ resultPersister = (*fakeRuntimePersister)(nil)
var _ evaluationRunner = (*fakeRuntimeRunner)(nil)
var _ imageInspector = fakeImageInspector{}
var _ = pgtype.Text{}
