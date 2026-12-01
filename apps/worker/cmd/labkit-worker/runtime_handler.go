package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"labkit.local/apps/worker/internal/runtime"
	"labkit.local/apps/worker/internal/service/evaluation"
	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/evaluator"
	"labkit.local/packages/go/jobs"
	"labkit.local/packages/go/labkit"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
)

type queryStore interface {
	GetSubmission(context.Context, uuid.UUID) (sqlc.Submissions, error)
	GetLab(context.Context, string) (sqlc.Labs, error)
	ListProblemsByLab(context.Context, string) ([]sqlc.Problems, error)
}

type jobAcknowledger interface {
	Acknowledge(context.Context, uuid.UUID, string, string, string) error
	Retry(context.Context, uuid.UUID, string, time.Time, string) error
	UpdateProgress(context.Context, uuid.UUID, string, []byte) error
}

type resultPersister interface {
	MarkRunning(context.Context, uuid.UUID, time.Time) error
	MarkQueued(context.Context, uuid.UUID) error
	Persist(context.Context, evaluation.PersistInput) error
}

type evaluationRunner interface {
	Evaluate(context.Context, runtime.RunRequest) (runtime.RunResult, error)
}

type imageInspector interface {
	Resolve(context.Context, string) (string, error)
}

const (
	// retryDelay leaves a transient fault (a busy host, a restarting
	// container runtime) time to clear. Jobs are taken in submission order,
	// so a retried job keeps its place in the queue.
	retryDelay = 10 * time.Second
)

type runtimeHandler struct {
	workerID       string
	queue          jobAcknowledger
	queries        queryStore
	persister      resultPersister
	artifactRoot   string
	now            func() time.Time
	runner         evaluationRunner
	imageInspector imageInspector
	workspaces     runtime.TempDirManager
	// progressEvery is the least time between two progress writes of one
	// job; zero means progressInterval.
	progressEvery time.Duration
}

// progressInterval bounds a job's progress writes: students see progress
// by polling every couple of seconds, so writing more often than this only
// loads the database.
const progressInterval = time.Second

func (h *runtimeHandler) progressInterval() time.Duration {
	if h.progressEvery > 0 {
		return h.progressEvery
	}
	return progressInterval
}

func (h *runtimeHandler) Handle(ctx context.Context, job *sqlc.EvaluationJobs) error {
	if h == nil || h.queue == nil || h.queries == nil || h.persister == nil || h.runner == nil {
		return fmt.Errorf("runtime handler is not configured")
	}
	if job == nil {
		return nil
	}

	startedAt := h.timestamp()
	submission, parsed, err := h.loadSubmission(ctx, job.SubmissionID)
	if err != nil {
		return err
	}
	if err := h.persister.MarkRunning(ctx, submission.ID, startedAt); err != nil {
		return err
	}

	// A job claimed more often than it may run was interrupted each time
	// (the worker stopped mid-job and reclaimed it on restart). Running it
	// again would likely stop the worker again, so it ends here.
	if job.Attempts > jobs.MaxAttempts {
		return h.finish(ctx, job, parsed, submission, "", startedAt, evaluator.Result{
			Verdict: evaluator.VerdictError,
			Message: fmt.Sprintf("evaluation interrupted %d times", job.Attempts-1),
		})
	}

	imageDigest, _ := h.resolveImageDigest(ctx, parsed.Eval.Image)
	progress := startProgressReporter(ctx, h.queue, job.ID, h.workerID, h.progressInterval())
	result, err := h.evaluate(ctx, job, submission, parsed, progress.report)
	progress.stop()
	// A system fault, or an evaluator reporting one of its own (verdict
	// "error"), says nothing about the submission and may not recur, so the
	// job runs again. Evaluator faults the runner detects (timeout, crash,
	// malformed output) are not retried: a submission can provoke them
	// every time, and each retry would hold a slot for up to the timeout.
	retryable := result.Verdict == evaluator.VerdictError
	if err != nil {
		retryable = labkit.ClassifyError(err) == labkit.ErrorClassSystem
		result = evaluator.Result{
			Verdict: evaluator.VerdictError,
			Message: err.Error(),
		}
	}
	if retryable && job.Attempts < jobs.MaxAttempts {
		if err := h.persister.MarkQueued(ctx, submission.ID); err != nil {
			return err
		}
		return h.queue.Retry(ctx, job.ID, h.workerID, h.timestamp().Add(retryDelay), result.Message)
	}

	return h.finish(ctx, job, parsed, submission, imageDigest, startedAt, result)
}

// finish records the result and closes the job. A result that fails
// validation against the manifest is the evaluator's fault: it is recorded
// as an error rather than stopping the worker, which would only meet the
// same job again after the restart.
func (h *runtimeHandler) finish(ctx context.Context, job *sqlc.EvaluationJobs, parsed *manifest.Problem, submission sqlc.Submissions, imageDigest string, startedAt time.Time, result evaluator.Result) error {
	input := evaluation.PersistInput{
		Manifest:    parsed,
		Submission:  submission,
		Result:      result,
		ImageDigest: imageDigest,
		StartedAt:   startedAt,
		FinishedAt:  h.timestamp(),
	}
	err := h.persister.Persist(ctx, input)
	if err != nil && result.Verdict != evaluator.VerdictError && labkit.ClassifyError(err) == labkit.ErrorClassEvaluator {
		result = evaluator.Result{Verdict: evaluator.VerdictError, Message: err.Error()}
		input.Result = result
		err = h.persister.Persist(ctx, input)
	}
	if err != nil {
		return err
	}

	status := jobs.StatusDone
	lastError := ""
	if result.Verdict == evaluator.VerdictError {
		status = jobs.StatusError
		lastError = result.Message
	}
	return h.queue.Acknowledge(ctx, job.ID, h.workerID, status, lastError)
}

func (h *runtimeHandler) loadSubmission(ctx context.Context, submissionID [16]byte) (sqlc.Submissions, *manifest.Problem, error) {
	submission, err := h.queries.GetSubmission(ctx, submissionID)
	if err != nil {
		return sqlc.Submissions{}, nil, labkit.WrapSystemError("load submission", err)
	}
	problem, err := loadProblem(ctx, h.queries, submission)
	if err != nil {
		return sqlc.Submissions{}, nil, labkit.WrapSystemError("load problem manifest", err)
	}
	return submission, problem, nil
}

// loadProblem returns the stored, validated manifest of the problem a
// submission was made to.
func loadProblem(ctx context.Context, queries dbpkg.LabReader, submission sqlc.Submissions) (*manifest.Problem, error) {
	_, lab, err := dbpkg.LoadLab(ctx, queries, submission.LabID)
	if err != nil {
		return nil, err
	}
	problem := lab.Problem(submission.ProblemID)
	if problem == nil {
		return nil, fmt.Errorf("lab %q has no problem %q", submission.LabID, submission.ProblemID)
	}
	return problem, nil
}

func (h *runtimeHandler) evaluate(ctx context.Context, job *sqlc.EvaluationJobs, submission sqlc.Submissions, parsed *manifest.Problem, onProgress func(evaluator.Progress)) (evaluator.Result, error) {
	archivePath := filepath.Join(h.artifactRoot, filepath.FromSlash(submission.ArtifactKey))
	archive, err := os.ReadFile(archivePath)
	if err != nil {
		return evaluator.Result{}, labkit.WrapSystemError("read submission artifact", err)
	}

	workspace, cleanup, err := h.workspacesOrDefault().CreateWorkspace()
	if err != nil {
		return evaluator.Result{}, labkit.WrapSystemError("create evaluation workspace", err)
	}
	defer func() {
		_ = cleanup()
	}()

	submissionDir, err := runtime.EnsureSubmissionDir(workspace)
	if err != nil {
		return evaluator.Result{}, labkit.WrapSystemError("create submission workspace", err)
	}
	if err := extractArchiveToDir(archive, submissionDir); err != nil {
		return evaluator.Result{}, labkit.WrapSystemError("extract submission artifact", err)
	}

	runResult, err := h.runner.Evaluate(ctx, runtime.RunRequest{
		Image:         parsed.Eval.Image,
		SubmissionDir: submissionDir,
		Timeout:       time.Duration(parsed.Eval.Timeout) * time.Second,
		Manifest:      parsed,
		OnProgress:    onProgress,
		Order:         job.CreatedAt.Time,
	})
	if err != nil {
		return evaluator.Result{}, err
	}
	return runResult.Result, nil
}

func (h *runtimeHandler) resolveImageDigest(ctx context.Context, image string) (string, error) {
	if h == nil || h.imageInspector == nil || strings.TrimSpace(image) == "" {
		return "", nil
	}
	return h.imageInspector.Resolve(ctx, image)
}

func (h *runtimeHandler) workspacesOrDefault() runtime.TempDirManager {
	if h == nil || h.workspaces == (runtime.TempDirManager{}) {
		return runtime.TempDirManager{}
	}
	return h.workspaces
}

func (h *runtimeHandler) timestamp() time.Time {
	if h != nil && h.now != nil {
		return h.now().UTC()
	}
	return time.Now().UTC()
}

func extractArchiveToDir(archive []byte, targetDir string) error {
	gzr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("open gzip archive: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read archive entry: %w", err)
		}
		if header == nil || header.FileInfo().IsDir() {
			continue
		}
		name := path.Clean(header.Name)
		if name == "." || path.IsAbs(name) || strings.Contains(name, "/") || strings.HasPrefix(name, "..") {
			return fmt.Errorf("invalid archive entry %q", header.Name)
		}
		targetPath := filepath.Join(targetDir, name)
		file, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return fmt.Errorf("create extracted file %q: %w", name, err)
		}
		if _, err := io.Copy(file, tr); err != nil {
			file.Close()
			return fmt.Errorf("write extracted file %q: %w", name, err)
		}
		if err := file.Close(); err != nil {
			return fmt.Errorf("close extracted file %q: %w", name, err)
		}
	}
}

type dockerImageInspector struct{}

func (dockerImageInspector) Resolve(ctx context.Context, image string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image).CombinedOutput()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
