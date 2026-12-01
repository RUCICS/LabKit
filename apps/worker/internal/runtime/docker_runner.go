package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
	Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error
}

type osCommandExecutor struct{}

func (osCommandExecutor) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

type RunRequest struct {
	Image         string
	SubmissionDir string
	Timeout       time.Duration
	Manifest      *manifest.Problem
	// OnProgress, when set, receives the evaluator's progress each time a
	// control message changes it. It is called from the goroutine reading
	// the evaluator's stderr and must not block.
	OnProgress func(evaluator.Progress)
	// Order is when the submission was made; the exclusive section is
	// granted in this order.
	Order time.Time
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
	// Mems pins their memory to these NUMA nodes (docker --cpuset-mems).
	Mems string
	// CPUShares weights evaluator containers against other work on the
	// same cores (docker --cpu-shares; 1024 is docker's default). A low
	// value keeps concurrent evaluations from crowding out services that
	// share the cores. Empty leaves docker's default.
	CPUShares string
	// Exclusive, when set, is the section evaluators ask for over the
	// control channel; containers move onto it from CPUSet and back.
	Exclusive *Exclusive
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

	token, err := controlToken()
	if err != nil {
		return RunResult{}, labkit.WrapSystemError("create control token", err)
	}
	containerID, err := createContainer(ctx, execRunner, r.WorkerID, token, req.Image, r.Memory, r.CPUs, r.CPUSet, r.Mems, r.CPUShares, r.SecurityOpts)
	if err != nil {
		return RunResult{}, labkit.WrapSystemError("create evaluator container", err)
	}
	runCtx, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	hold := &exclusiveHold{
		section:     r.Exclusive,
		exec:        execRunner,
		containerID: containerID,
		order:       req.Order,
		shared:      cpuPlacement{cpus: r.CPUSet, mems: r.Mems, quota: valueOrDefault(r.CPUs, defaultCPULimit)},
		ctx:         runCtx,
		abort:       abort,
	}
	// The section is handed on only after the container is gone, so the
	// next evaluation never times alongside this one.
	defer hold.finish()
	defer removeContainer(execRunner, containerID)

	if err := copySubmission(ctx, execRunner, containerID, stagedSubmissionDir); err != nil {
		return RunResult{}, labkit.WrapSystemError("copy submission into evaluator container", err)
	}

	// The limit runs only while the evaluation does: waiting for the
	// exclusive section pauses it.
	hold.budget = startBudget(timeout, func() { abort(context.DeadlineExceeded) })
	defer hold.budget.stop()
	session := newControlSession(token, req.OnProgress, abort, hold)
	stdout, err := startContainer(runCtx, execRunner, containerID, session)
	cause := context.Cause(runCtx)
	switch violation := session.violation(); {
	case violation != nil:
		return RunResult{Stdout: stdout}, labkit.WrapEvaluatorError("evaluator broke the control protocol", violation)
	case ctx.Err() != nil:
		return RunResult{Stdout: stdout}, labkit.WrapSystemError("evaluator execution interrupted", ctx.Err())
	case errors.Is(cause, context.DeadlineExceeded):
		return RunResult{Stdout: stdout}, labkit.WrapEvaluatorError("evaluator timed out", context.DeadlineExceeded)
	case cause != nil:
		// The worker stopped it, e.g. failing to move it between cores.
		return RunResult{Stdout: stdout}, cause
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

func createContainer(ctx context.Context, execRunner commandExecutor, workerID, token, image, memory, cpus, cpuset, mems, shares string, securityOpts []string) (string, error) {
	var stdout bytes.Buffer
	if err := execRunner.Run(ctx, nil, &stdout, io.Discard, "docker", createArgs(workerID, token, image, memory, cpus, cpuset, mems, shares, securityOpts)...); err != nil {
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
	return execRunner.Run(ctx, nil, io.Discard, io.Discard, "docker", "cp", source, target)
}

// startContainer runs the evaluator attached: stdout is collected for the
// result, stderr goes to the control session line by line, and stdin
// carries the session's replies.
//
// stdin is an OS pipe, not an io.Pipe: exec.Cmd hands a file straight to
// the child, whereas for any other reader it copies on a goroutine that
// Wait waits for, and that copy would block on the reply pipe until after
// Wait returned.
func startContainer(ctx context.Context, execRunner commandExecutor, containerID string, session *controlSession) ([]byte, error) {
	stdin, replies, err := os.Pipe()
	if err != nil {
		return nil, labkit.WrapSystemError("create control pipe", err)
	}
	defer stdin.Close()
	session.replies = replies
	defer session.close()
	var stdout bytes.Buffer
	err = execRunner.Run(ctx, stdin, &stdout, session, "docker", "start", "-a", "-i", containerID)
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
	if err := execRunner.Run(ctx, nil, &stdout, io.Discard, "docker", "ps", "-aq", "--filter", "label="+workerLabel+"="+workerID); err != nil {
		return fmt.Errorf("list containers of worker %q: %w", workerID, err)
	}
	ids := strings.Fields(stdout.String())
	if len(ids) == 0 {
		return nil
	}
	if err := execRunner.Run(ctx, nil, io.Discard, io.Discard, "docker", append([]string{"rm", "-f"}, ids...)...); err != nil {
		return fmt.Errorf("remove containers of worker %q: %w", workerID, err)
	}
	return nil
}

func removeContainer(execRunner commandExecutor, containerID string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = execRunner.Run(cleanupCtx, nil, io.Discard, io.Discard, "docker", "rm", "-f", containerID)
}

func createArgs(workerID, token, image, memory, cpus, cpuset, mems, shares string, securityOpts []string) []string {
	args := []string{
		"create",
		"--network=none",
		"--label", workerLabel + "=" + workerID,
		// stdin stays open for the control channel's replies.
		"--interactive",
		"--env", evaluator.ControlEnv + "=" + token,
		"--memory", valueOrDefault(memory, defaultMemoryLimit),
		"--cpus", valueOrDefault(cpus, defaultCPULimit),
	}
	if cpuset != "" {
		args = append(args, "--cpuset-cpus", cpuset)
	}
	if mems != "" {
		args = append(args, "--cpuset-mems", mems)
	}
	if shares != "" {
		args = append(args, "--cpu-shares", shares)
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
