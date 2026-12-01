package runtime

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"labkit.local/packages/go/evaluator"
)

func TestExclusiveGrantsInSubmissionOrder(t *testing.T) {
	t.Parallel()

	e := &Exclusive{CPUs: "1,3,5,7"}
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	if err := e.Acquire(ctx, base.Add(5*time.Second)); err != nil {
		t.Fatalf("first Acquire() error = %v", err)
	}

	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup
	// The later submission asks first; the earlier one must still go first.
	for i, w := range []struct {
		name string
		at   time.Time
	}{{"later", base.Add(9 * time.Second)}, {"earlier", base.Add(7 * time.Second)}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.Acquire(ctx, w.at); err != nil {
				t.Errorf("Acquire(%s) error = %v", w.name, err)
				return
			}
			mu.Lock()
			order = append(order, w.name)
			mu.Unlock()
			e.Release()
		}()
		waitFor(t, func() bool { return e.Waiting() == i+1 })
	}
	e.Release()
	wg.Wait()
	if strings.Join(order, ",") != "earlier,later" {
		t.Fatalf("grant order = %v, want earlier,later", order)
	}
}

func TestExclusiveDropsAWaiterWhoseEvaluationEnded(t *testing.T) {
	t.Parallel()

	e := &Exclusive{CPUs: "1"}
	if err := e.Acquire(context.Background(), time.Now()); err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Acquire(ctx, time.Now()) }()
	waitFor(t, func() bool { return e.Waiting() == 1 })
	stop := errors.New("evaluation over")
	cancel(stop)
	if err := <-done; !errors.Is(err, stop) {
		t.Fatalf("Acquire() error = %v, want the cancel cause", err)
	}
	if e.Waiting() != 0 {
		t.Fatalf("waiting = %d after the waiter left", e.Waiting())
	}
	// The section is not stuck: release and take it again.
	e.Release()
	if err := e.Acquire(context.Background(), time.Now()); err != nil {
		t.Fatalf("Acquire() after release error = %v", err)
	}
}

func TestCpusetSize(t *testing.T) {
	t.Parallel()

	for list, want := range map[string]int{"1,3,5,7": 4, "0-3,8": 5, "2": 1} {
		if got, err := cpusetSize(list); err != nil || got != want {
			t.Fatalf("cpusetSize(%q) = %d, %v; want %d", list, got, err, want)
		}
	}
	for _, bad := range []string{"", "1,,2", "3-1", "x"} {
		if _, err := cpusetSize(bad); err == nil {
			t.Fatalf("cpusetSize(%q) accepted", bad)
		}
	}
}

func TestBudgetDoesNotCountPausedTime(t *testing.T) {
	t.Parallel()

	expired := make(chan time.Time, 1)
	start := time.Now()
	b := startBudget(150*time.Millisecond, func() { expired <- time.Now() })
	time.Sleep(50 * time.Millisecond)
	b.pause()
	time.Sleep(200 * time.Millisecond) // longer than the whole limit
	select {
	case <-expired:
		t.Fatal("budget expired while paused")
	default:
	}
	b.resume()
	at := <-expired
	if took := at.Sub(start); took < 330*time.Millisecond {
		t.Fatalf("budget expired after %v, want about 150ms of running time plus the 200ms pause", took)
	}
}

// sectionExecutor records docker calls and plays an evaluator that asks
// for the exclusive section when started.
type sectionExecutor struct {
	mu      sync.Mutex
	updates [][]string
	token   string
	hold    time.Duration // how long the evaluator keeps the section
}

func (e *sectionExecutor) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, _ string, args ...string) error {
	switch args[0] {
	case "create":
		for _, arg := range args {
			if strings.HasPrefix(arg, evaluator.ControlEnv+"=") {
				e.mu.Lock()
				e.token = strings.TrimPrefix(arg, evaluator.ControlEnv+"=")
				e.mu.Unlock()
			}
		}
		_, err := io.WriteString(stdout, "container-1\n")
		return err
	case "update":
		e.mu.Lock()
		e.updates = append(e.updates, append([]string(nil), args...))
		e.mu.Unlock()
		return nil
	case "start":
		e.mu.Lock()
		token := e.token
		e.mu.Unlock()
		fmt.Fprintf(stderr, "@labkit %s {\"type\":\"acquire\"}\n", token)
		if _, err := bufio.NewReader(stdin).ReadString('\n'); err != nil {
			return err
		}
		select {
		case <-time.After(e.hold):
		case <-ctx.Done():
			return ctx.Err()
		}
		fmt.Fprintf(stderr, "@labkit %s {\"type\":\"release\"}\n", token)
		_, err := io.WriteString(stdout, "{\"verdict\":\"build_failed\"}\n")
		return err
	default:
		return nil
	}
}

func TestDockerRunnerMovesTheContainerOntoTheSectionAndBack(t *testing.T) {
	t.Parallel()

	submissionDir := t.TempDir()
	writeSubmissionFile(t, submissionDir, "kernel.c", "int x;")
	exec := &sectionExecutor{}
	section := &Exclusive{CPUs: "1,3,5,7", Mems: "1"}
	runner := DockerRunner{
		exec: exec, WorkerID: "worker-1", CPUs: "2", CPUSet: "0,2,4,6,8,10", Mems: "0",
		Exclusive: section, Workspaces: TempDirManager{Root: t.TempDir()},
	}
	if _, err := runner.Evaluate(context.Background(), RunRequest{
		Image: "labkit-perf:latest", SubmissionDir: submissionDir, Timeout: 5 * time.Second,
		Manifest: manifestWithFiles("kernel.c"),
	}); err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	want := [][]string{
		{"update", "--cpuset-cpus", "1,3,5,7", "--cpuset-mems", "1", "--cpus", "4", "container-1"},
		{"update", "--cpuset-cpus", "0,2,4,6,8,10", "--cpuset-mems", "0", "--cpus", "2", "container-1"},
	}
	if fmt.Sprint(exec.updates) != fmt.Sprint(want) {
		t.Fatalf("updates = %v, want %v", exec.updates, want)
	}
	// Released: another evaluation can take it at once.
	if err := section.Acquire(context.Background(), time.Now()); err != nil {
		t.Fatalf("section not released: %v", err)
	}
}

func TestDockerRunnerDoesNotChargeTheWaitForTheSectionToTheTimeout(t *testing.T) {
	t.Parallel()

	submissionDir := t.TempDir()
	writeSubmissionFile(t, submissionDir, "kernel.c", "int x;")
	section := &Exclusive{CPUs: "1,3,5,7"}
	// Another evaluation holds the section for longer than this one's limit.
	if err := section.Acquire(context.Background(), time.Now()); err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	go func() {
		time.Sleep(400 * time.Millisecond)
		section.Release()
	}()
	runner := DockerRunner{
		exec: &sectionExecutor{hold: 50 * time.Millisecond}, WorkerID: "worker-1", CPUSet: "0,2",
		Exclusive: section, Workspaces: TempDirManager{Root: t.TempDir()},
	}
	if _, err := runner.Evaluate(context.Background(), RunRequest{
		Image: "labkit-perf:latest", SubmissionDir: submissionDir, Timeout: 300 * time.Millisecond,
		Manifest: manifestWithFiles("kernel.c"), Order: time.Now(),
	}); err != nil {
		t.Fatalf("Evaluate() error = %v, want the wait not counted", err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// endingExecutor plays an evaluator that asks for the section and exits
// without waiting for the grant.
type endingExecutor struct{ sectionExecutor }

func (e *endingExecutor) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, name string, args ...string) error {
	if args[0] != "start" {
		return e.sectionExecutor.Run(ctx, stdin, stdout, stderr, name, args...)
	}
	e.mu.Lock()
	token := e.token
	e.mu.Unlock()
	fmt.Fprintf(stderr, "@labkit %s {\"type\":\"acquire\"}\n", token)
	_, err := io.WriteString(stdout, "{\"verdict\":\"build_failed\"}\n")
	return err
}

func TestAnEvaluationThatEndsWhileWaitingNeverKeepsTheSection(t *testing.T) {
	t.Parallel()

	for i := 0; i < 50; i++ {
		submissionDir := t.TempDir()
		writeSubmissionFile(t, submissionDir, "kernel.c", "int x;")
		section := &Exclusive{CPUs: "1,3,5,7"}
		// Another evaluation holds the section and releases it at about
		// the moment this one ends, so the grant races the ending.
		if err := section.Acquire(context.Background(), time.Now()); err != nil {
			t.Fatalf("Acquire() error = %v", err)
		}
		go func() {
			time.Sleep(time.Duration(i%5) * time.Millisecond)
			section.Release()
		}()
		runner := DockerRunner{
			exec: &endingExecutor{}, WorkerID: "worker-1", CPUSet: "0,2",
			Exclusive: section, Workspaces: TempDirManager{Root: t.TempDir()},
		}
		if _, err := runner.Evaluate(context.Background(), RunRequest{
			Image: "labkit-perf:latest", SubmissionDir: submissionDir, Timeout: 5 * time.Second,
			Manifest: manifestWithFiles("kernel.c"), Order: time.Now(),
		}); err != nil {
			t.Fatalf("Evaluate() error = %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := section.Acquire(ctx, time.Now())
		cancel()
		if err != nil {
			t.Fatalf("round %d: section still held after the evaluation ended: %v", i, err)
		}
	}
}
