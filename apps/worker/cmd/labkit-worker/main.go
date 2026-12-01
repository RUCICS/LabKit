package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"labkit.local/apps/worker/internal/runtime"
	"labkit.local/apps/worker/internal/service/evaluation"
	db "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/jobs"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Getenv("LABKIT_WORKER_ID")); err != nil {
		log.Fatal(err)
	}
}

type loopRunner interface {
	Run(ctx context.Context) error
}

type loopRunnerFunc func(ctx context.Context) error

func (f loopRunnerFunc) Run(ctx context.Context) error {
	return f(ctx)
}

type loopConfig struct {
	workerID     string
	pollInterval time.Duration
	queue        runtime.JobClaimer
	handler      runtime.JobHandler
}

type devWorkerOptions struct {
	workerID     string
	pollInterval time.Duration
	runOnce      bool
}

type realWorkerOptions struct {
	workerID      string
	pollInterval  time.Duration
	runOnce       bool
	workspaceRoot string
	memoryLimit   string
	cpuLimit      string
	cpuSet        string
	mems          string
	cpuShares     string
	securityOpts  []string
	// slots is how many evaluations run at once.
	slots int
	// exclusiveCPUs and exclusiveMems name the exclusive section; empty
	// means none, and every request for it is granted at once.
	exclusiveCPUs string
	exclusiveMems string
}

var newLoop = func(cfg loopConfig) loopRunner {
	return runtime.Loop{
		Queue:        cfg.queue,
		WorkerID:     cfg.workerID,
		PollInterval: cfg.pollInterval,
		Handler:      cfg.handler,
	}
}

var runDevWorker = defaultRunDevWorker
var runRealWorker = defaultRunRealWorker

func run(ctx context.Context, workerID string) error {
	resolvedWorkerID, err := resolveWorkerID(workerID)
	if err != nil {
		return err
	}

	pollInterval, err := resolvePollInterval()
	if err != nil {
		return err
	}

	if os.Getenv("LABKIT_WORKER_BOOTSTRAP_ONLY") == "true" {
		log.Printf("labkit worker bootstrap ready for worker %q; bootstrap-only polling mode is explicitly enabled", resolvedWorkerID)

		loop := newLoop(loopConfig{
			workerID:     resolvedWorkerID,
			pollInterval: pollInterval,
			queue:        bootstrapQueue{},
			handler:      bootstrapHandler{},
		})
		return loop.Run(ctx)
	}

	runOnce := strings.EqualFold(strings.TrimSpace(os.Getenv("LABKIT_WORKER_RUN_ONCE")), "true")
	if strings.EqualFold(strings.TrimSpace(os.Getenv("LABKIT_DEV_MODE")), "true") && strings.EqualFold(strings.TrimSpace(os.Getenv("LABKIT_WORKER_DEV_FAKE_EVALUATION")), "true") {
		return runDevWorker(ctx, devWorkerOptions{
			workerID:     resolvedWorkerID,
			pollInterval: pollInterval,
			runOnce:      runOnce,
		})
	}

	slots, err := resolveSlots()
	if err != nil {
		return err
	}
	opts := realWorkerOptions{
		workerID:      resolvedWorkerID,
		pollInterval:  pollInterval,
		runOnce:       runOnce,
		workspaceRoot: strings.TrimSpace(os.Getenv("LABKIT_WORKER_WORKSPACE_ROOT")),
		memoryLimit:   strings.TrimSpace(os.Getenv("LABKIT_WORKER_MEMORY_LIMIT")),
		cpuLimit:      strings.TrimSpace(os.Getenv("LABKIT_WORKER_CPU_LIMIT")),
		cpuSet:        strings.TrimSpace(os.Getenv("LABKIT_WORKER_CPUSET")),
		mems:          strings.TrimSpace(os.Getenv("LABKIT_WORKER_MEMS")),
		cpuShares:     strings.TrimSpace(os.Getenv("LABKIT_WORKER_CPU_SHARES")),
		securityOpts:  splitList(os.Getenv("LABKIT_WORKER_SECURITY_OPTS")),
		slots:         slots,
		exclusiveCPUs: strings.TrimSpace(os.Getenv("LABKIT_WORKER_EXCLUSIVE_CPUSET")),
		exclusiveMems: strings.TrimSpace(os.Getenv("LABKIT_WORKER_EXCLUSIVE_MEMS")),
	}
	// A container moves back from the exclusive section to the shared
	// cores, so those must be named.
	if opts.exclusiveCPUs != "" && opts.cpuSet == "" {
		return fmt.Errorf("LABKIT_WORKER_EXCLUSIVE_CPUSET needs LABKIT_WORKER_CPUSET for the shared cores")
	}
	if opts.exclusiveMems != "" && opts.exclusiveCPUs == "" {
		return fmt.Errorf("LABKIT_WORKER_EXCLUSIVE_MEMS needs LABKIT_WORKER_EXCLUSIVE_CPUSET")
	}
	return runRealWorker(ctx, opts)
}

func defaultRunDevWorker(ctx context.Context, opts devWorkerOptions) error {
	if strings.TrimSpace(opts.workerID) == "" {
		return fmt.Errorf("worker id is required")
	}

	artifactRoot := strings.TrimSpace(os.Getenv("LABKIT_ARTIFACT_ROOT"))
	if artifactRoot == "" {
		artifactRoot = "artifacts"
	}

	poolConfig, err := db.ResolvePoolConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return err
	}

	queue := jobs.New(pool)
	handler := &devFakeHandler{
		workerID:     opts.workerID,
		queue:        queue,
		queries:      sqlc.New(pool),
		persister:    evaluation.NewService(evaluation.NewRepository(pool)),
		artifactRoot: artifactRoot,
		now:          time.Now,
	}
	if err := reclaim(ctx, queue, opts.workerID); err != nil {
		return err
	}

	if opts.runOnce {
		log.Printf("labkit worker dev fake evaluation processing one job for worker %q", opts.workerID)
		return runOneShot(ctx, queue, opts.workerID, handler)
	}

	log.Printf("labkit worker dev fake evaluation ready for worker %q", opts.workerID)

	loop := newLoop(loopConfig{
		workerID:     opts.workerID,
		pollInterval: opts.pollInterval,
		queue:        queue,
		handler:      handler,
	})
	return loop.Run(ctx)
}

func defaultRunRealWorker(ctx context.Context, opts realWorkerOptions) error {
	if strings.TrimSpace(opts.workerID) == "" {
		return fmt.Errorf("worker id is required")
	}

	artifactRoot := strings.TrimSpace(os.Getenv("LABKIT_ARTIFACT_ROOT"))
	if artifactRoot == "" {
		artifactRoot = "artifacts"
	}

	poolConfig, err := db.ResolvePoolConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return err
	}

	queue := jobs.New(pool)
	runner := runtime.DockerRunner{
		WorkerID:     opts.workerID,
		Memory:       opts.memoryLimit,
		CPUs:         opts.cpuLimit,
		CPUSet:       opts.cpuSet,
		Mems:         opts.mems,
		CPUShares:    opts.cpuShares,
		SecurityOpts: opts.securityOpts,
		Workspaces: runtime.TempDirManager{
			Root: opts.workspaceRoot,
		},
	}
	if opts.exclusiveCPUs != "" {
		runner.Exclusive = &runtime.Exclusive{CPUs: opts.exclusiveCPUs, Mems: opts.exclusiveMems}
		if _, err := runner.Exclusive.CPUCount(); err != nil {
			return fmt.Errorf("LABKIT_WORKER_EXCLUSIVE_CPUSET: %w", err)
		}
	}
	// Each slot claims jobs under its own id, so a job always names the
	// slot running it; containers carry the worker's id for cleanup.
	handlerFor := func(slotID string) *runtimeHandler {
		return &runtimeHandler{
			workerID:       slotID,
			queue:          queue,
			queries:        sqlc.New(pool),
			persister:      evaluation.NewService(evaluation.NewRepository(pool)),
			artifactRoot:   artifactRoot,
			now:            time.Now,
			runner:         runner,
			imageInspector: dockerImageInspector{},
		}
	}
	if err := runtime.RemoveWorkerContainers(ctx, opts.workerID); err != nil {
		return err
	}
	if err := reclaim(ctx, queue, opts.workerID); err != nil {
		return err
	}

	if opts.runOnce {
		slotID := slotWorkerID(opts.workerID, 1)
		log.Printf("labkit worker processing one job for worker %q", slotID)
		return runOneShot(ctx, queue, slotID, handlerFor(slotID))
	}

	log.Printf("labkit worker ready for worker %q with %d slot(s), exclusive section %q", opts.workerID, opts.slots, opts.exclusiveCPUs)
	loops := make([]loopRunner, opts.slots)
	for i := range loops {
		slotID := slotWorkerID(opts.workerID, i+1)
		loops[i] = newLoop(loopConfig{
			workerID:     slotID,
			pollInterval: opts.pollInterval,
			queue:        queue,
			handler:      handlerFor(slotID),
		})
	}
	return runLoops(ctx, loops)
}

func slotWorkerID(workerID string, slot int) string {
	return fmt.Sprintf("%s/%d", workerID, slot)
}

// runLoops runs the slots' loops until one fails or ctx ends; a failure
// stops the others, since the worker exits and restarts as a whole.
func runLoops(ctx context.Context, loops []loopRunner) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, len(loops))
	for _, loop := range loops {
		go func() { errs <- loop.Run(ctx) }()
	}
	var first error
	for range loops {
		if err := <-errs; err != nil && first == nil {
			first = err
			cancel()
		}
	}
	return first
}

// resolveSlots reads LABKIT_WORKER_SLOTS, the number of evaluations run at
// once; unset means one.
func resolveSlots() (int, error) {
	raw := strings.TrimSpace(os.Getenv("LABKIT_WORKER_SLOTS"))
	if raw == "" {
		return 1, nil
	}
	slots, err := strconv.Atoi(raw)
	if err != nil || slots < 1 {
		return 0, fmt.Errorf("invalid LABKIT_WORKER_SLOTS: %q", raw)
	}
	return slots, nil
}

// reclaim requeues the jobs a previous run of this worker was evaluating
// when it stopped; without it they would stay running forever.
func reclaim(ctx context.Context, queue *jobs.Queue, workerID string) error {
	n, err := queue.Reclaim(ctx, workerID)
	if err != nil {
		return fmt.Errorf("reclaim jobs of worker %q: %w", workerID, err)
	}
	if n > 0 {
		log.Printf("labkit worker %q requeued %d interrupted job(s)", workerID, n)
	}
	return nil
}

func runOneShot(ctx context.Context, queue runtime.JobClaimer, workerID string, handler runtime.JobHandler) error {
	if strings.TrimSpace(workerID) == "" {
		return jobs.ErrInvalidWorkerID
	}
	if queue == nil {
		return fmt.Errorf("runtime: queue is required")
	}
	if handler == nil {
		return fmt.Errorf("runtime: handler is required")
	}

	job, err := queue.Claim(ctx, workerID)
	if err != nil {
		return err
	}
	if job == nil {
		return nil
	}
	return handler.Handle(ctx, job)
}

func resolveWorkerID(workerID string) (string, error) {
	if workerID != "" {
		return workerID, nil
	}

	host, err := os.Hostname()
	if err != nil || host == "" {
		return "", fmt.Errorf("LABKIT_WORKER_ID is required")
	}
	return host, nil
}

func resolvePollInterval() (time.Duration, error) {
	raw := os.Getenv("LABKIT_WORKER_POLL_INTERVAL_MS")
	if raw == "" {
		return time.Second, nil
	}

	ms, err := strconv.Atoi(raw)
	if err != nil || ms <= 0 {
		return 0, fmt.Errorf("invalid LABKIT_WORKER_POLL_INTERVAL_MS: %q", raw)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

type bootstrapQueue struct{}

func (bootstrapQueue) Claim(context.Context, string) (*sqlc.EvaluationJobs, error) {
	return nil, nil
}

type bootstrapHandler struct{}

func (bootstrapHandler) Handle(context.Context, *sqlc.EvaluationJobs) error {
	return nil
}

// splitList parses a comma-separated environment value, dropping blanks.
func splitList(raw string) []string {
	var items []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}
