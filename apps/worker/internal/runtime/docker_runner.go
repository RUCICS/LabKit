package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"labkit.local/packages/go/evaluator"
	"labkit.local/packages/go/labkit"
	"labkit.local/packages/go/manifest"
)

const (
	defaultEvalTimeout = 300 * time.Second
	defaultMemoryLimit = "512m"
	defaultCPULimit    = "2"
)

type commandExecutor interface {
	Run(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error
}

type osCommandExecutor struct{}

func (osCommandExecutor) Run(ctx context.Context, stdout, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

type RunRequest struct {
	Image         string
	SubmissionDir string
	Timeout       time.Duration
	Manifest      *manifest.Problem
}

type RunResult struct {
	Result evaluator.Result
	Stdout []byte
}

// workerLabel marks the evaluator containers a worker created, so that a
// restarted worker can remove the ones its previous run left behind.
const workerLabel = "labkit.worker"

type DockerRunner struct {
	exec commandExecutor
	// WorkerID labels every container this runner creates.
	WorkerID string
	Memory   string
	CPUs     string
	// CPUSet pins evaluator containers to fixed cores (docker --cpuset-cpus).
	// Empty leaves scheduling to the host. Benchmark labs need it: a CPU
	// quota alone lets the timed process migrate between cores and throttles
	// multi-threaded submissions mid-measurement.
	CPUSet string
	// SecurityOpts are passed as docker --security-opt, e.g.
	// "seccomp=unconfined" for an evaluator image that installs its own,
	// stricter seccomp filter on the processes running student code.
	SecurityOpts []string
	Workspaces   TempDirManager
}

func (r DockerRunner) Evaluate(ctx context.Context, req RunRequest) (RunResult, error) {
	if req.Image == "" {
		return RunResult{}, fmt.Errorf("runtime: evaluator image is required")
	}
	if req.SubmissionDir == "" {
		return RunResult{}, fmt.Errorf("runtime: submission directory is required")
	}
	if req.Manifest == nil {
		return RunResult{}, fmt.Errorf("runtime: manifest is required")
	}
	if r.WorkerID == "" {
		return RunResult{}, fmt.Errorf("runtime: worker id is required")
	}

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultEvalTimeout
	}

	execRunner := r.exec
	if execRunner == nil {
		execRunner = osCommandExecutor{}
	}

	stagedSubmissionDir, cleanup, err := r.workspaces().StageSubmissionDir(req.SubmissionDir, req.Manifest.Submit.Files)
	if err != nil {
		return RunResult{}, labkit.WrapSystemError("stage submission workspace", err)
	}
	defer func() {
		_ = cleanup()
	}()

	containerID, err := createContainer(ctx, execRunner, r.WorkerID, req.Image, r.Memory, r.CPUs, r.CPUSet, r.SecurityOpts)
	if err != nil {
		return RunResult{}, labkit.WrapSystemError("create evaluator container", err)
	}
	defer removeContainer(execRunner, containerID)

	if err := copySubmission(ctx, execRunner, containerID, stagedSubmissionDir); err != nil {
		return RunResult{}, labkit.WrapSystemError("copy submission into evaluator container", err)
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stdout, err := startContainer(runCtx, execRunner, containerID)
	if errors.Is(runCtx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return RunResult{Stdout: stdout}, labkit.WrapSystemError("evaluator execution interrupted", context.Canceled)
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return RunResult{Stdout: stdout}, labkit.WrapEvaluatorError("evaluator timed out", context.DeadlineExceeded)
	}
	if err != nil {
		return RunResult{Stdout: stdout}, labkit.WrapEvaluatorError("evaluator exited abnormally", err)
	}

	result, err := evaluator.ParseResult(req.Manifest, stdout)
	if err != nil {
		return RunResult{Stdout: stdout}, labkit.WrapEvaluatorError("parse evaluator output", err)
	}

	return RunResult{
		Result: result,
		Stdout: stdout,
	}, nil
}

func (r DockerRunner) workspaces() TempDirManager {
	if r.Workspaces == (TempDirManager{}) {
		return TempDirManager{}
	}
	return r.Workspaces
}

func createContainer(ctx context.Context, execRunner commandExecutor, workerID, image, memory, cpus, cpuset string, securityOpts []string) (string, error) {
	var stdout bytes.Buffer
	if err := execRunner.Run(ctx, &stdout, io.Discard, "docker", createArgs(workerID, image, memory, cpus, cpuset, securityOpts)...); err != nil {
		return "", err
	}

	containerID := strings.TrimSpace(stdout.String())
	if containerID == "" {
		return "", fmt.Errorf("docker create returned empty container id")
	}
	return containerID, nil
}

func copySubmission(ctx context.Context, execRunner commandExecutor, containerID, submissionDir string) error {
	source := filepath.Clean(submissionDir)
	target := containerID + ":/"
	return execRunner.Run(ctx, io.Discard, io.Discard, "docker", "cp", source, target)
}

func startContainer(ctx context.Context, execRunner commandExecutor, containerID string) ([]byte, error) {
	var stdout bytes.Buffer
	err := execRunner.Run(ctx, &stdout, io.Discard, "docker", "start", "-a", containerID)
	return stdout.Bytes(), err
}

// RemoveWorkerContainers removes every evaluator container labelled with
// workerID. A worker calls it on startup, before it claims any job, so the
// containers it finds belong to evaluations its previous run abandoned.
func RemoveWorkerContainers(ctx context.Context, workerID string) error {
	return removeWorkerContainers(ctx, osCommandExecutor{}, workerID)
}

func removeWorkerContainers(ctx context.Context, execRunner commandExecutor, workerID string) error {
	if strings.TrimSpace(workerID) == "" {
		return fmt.Errorf("runtime: worker id is required")
	}
	var stdout bytes.Buffer
	if err := execRunner.Run(ctx, &stdout, io.Discard, "docker", "ps", "-aq", "--filter", "label="+workerLabel+"="+workerID); err != nil {
		return fmt.Errorf("list containers of worker %q: %w", workerID, err)
	}
	ids := strings.Fields(stdout.String())
	if len(ids) == 0 {
		return nil
	}
	if err := execRunner.Run(ctx, io.Discard, io.Discard, "docker", append([]string{"rm", "-f"}, ids...)...); err != nil {
		return fmt.Errorf("remove containers of worker %q: %w", workerID, err)
	}
	return nil
}

func removeContainer(execRunner commandExecutor, containerID string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = execRunner.Run(cleanupCtx, io.Discard, io.Discard, "docker", "rm", "-f", containerID)
}

func createArgs(workerID, image, memory, cpus, cpuset string, securityOpts []string) []string {
	args := []string{
		"create",
		"--network=none",
		"--label", workerLabel + "=" + workerID,
		"--memory", valueOrDefault(memory, defaultMemoryLimit),
		"--cpus", valueOrDefault(cpus, defaultCPULimit),
	}
	if cpuset != "" {
		args = append(args, "--cpuset-cpus", cpuset)
	}
	for _, opt := range securityOpts {
		args = append(args, "--security-opt", opt)
	}
	return append(args, image)
}

func valueOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
