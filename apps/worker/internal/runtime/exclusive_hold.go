package runtime

import (
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"

	"labkit.local/packages/go/labkit"
)

// budget is an evaluation's time limit that can be paused: time spent
// waiting for the exclusive section is not the evaluation's.
type budget struct {
	mu        sync.Mutex
	remaining time.Duration
	since     time.Time
	timer     *time.Timer
	paused    bool
	expire    func()
}

func startBudget(limit time.Duration, expire func()) *budget {
	return &budget{remaining: limit, since: time.Now(), timer: time.AfterFunc(limit, expire), expire: expire}
}

func (b *budget) pause() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.paused {
		return
	}
	b.paused = true
	if b.timer.Stop() {
		b.remaining -= time.Since(b.since)
	}
}

func (b *budget) resume() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.paused {
		return
	}
	b.paused = false
	b.since = time.Now()
	b.timer = time.AfterFunc(max(b.remaining, 0), b.expire)
}

func (b *budget) stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.timer.Stop()
}

// exclusiveHold carries one evaluation through the exclusive section: it
// waits its turn, moves the container onto the section's cores, and moves
// it back when the evaluator releases them.
type exclusiveHold struct {
	section     *Exclusive // nil: no section configured, grants are immediate
	exec        commandExecutor
	containerID string
	order       time.Time
	shared      cpuPlacement
	ctx         context.Context
	abort       context.CancelCauseFunc
	budget      *budget

	acquiring sync.WaitGroup
	mu        sync.Mutex
	holding   bool
}

// cpuPlacement is where a container runs: docker's --cpuset-cpus,
// --cpuset-mems and --cpus. Empty fields are left as they are.
type cpuPlacement struct {
	cpus  string
	mems  string
	quota string
}

func (p cpuPlacement) updateArgs(containerID string) []string {
	args := []string{"update"}
	if p.cpus != "" {
		args = append(args, "--cpuset-cpus", p.cpus)
	}
	if p.mems != "" {
		args = append(args, "--cpuset-mems", p.mems)
	}
	if p.quota != "" {
		args = append(args, "--cpus", p.quota)
	}
	return append(args, containerID)
}

// acquire waits for the section on a goroutine and calls granted once the
// container runs on it. On failure it aborts the evaluation instead.
func (h *exclusiveHold) acquire(granted func()) {
	h.acquiring.Add(1)
	go func() {
		defer h.acquiring.Done()
		if h.section == nil {
			granted()
			return
		}
		h.budget.pause()
		err := h.section.Acquire(h.ctx, h.order)
		h.budget.resume()
		if err != nil {
			return // the evaluation already ended
		}
		h.mu.Lock()
		h.holding = true
		h.mu.Unlock()
		quota, err := h.section.CPUCount()
		if err != nil {
			h.abort(labkit.WrapSystemError("exclusive section", err))
			return
		}
		onSection := cpuPlacement{cpus: h.section.CPUs, mems: h.section.Mems, quota: strconv.Itoa(quota)}
		if err := h.exec.Run(h.ctx, nil, io.Discard, io.Discard, "docker", onSection.updateArgs(h.containerID)...); err != nil {
			h.abort(labkit.WrapSystemError("move evaluator onto the exclusive section", err))
			return
		}
		granted()
	}()
}

// release moves the container back to the shared cores and hands the
// section on. If the move fails the evaluation stops and the section stays
// held until finish, when the container is gone: handing it on earlier
// would let the next timing share cores with this evaluator.
func (h *exclusiveHold) release() {
	if h.section == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.holding {
		return
	}
	if err := h.exec.Run(h.ctx, nil, io.Discard, io.Discard, "docker", h.shared.updateArgs(h.containerID)...); err != nil {
		h.abort(labkit.WrapSystemError("move evaluator back to the shared cores", err))
		return
	}
	h.holding = false
	h.section.Release()
}

// finish ends the evaluation's claim on the section: it stops a pending
// acquire, waits for it to settle, and hands the section on if the
// evaluation holds it, including when the grant landed just as the
// evaluation ended. Call it once the container has been removed.
func (h *exclusiveHold) finish() {
	if h.section == nil {
		return
	}
	h.abort(errEvaluationFinished)
	h.acquiring.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.holding {
		h.holding = false
		h.section.Release()
	}
}

// errEvaluationFinished ends a pending acquire once the evaluation is over.
var errEvaluationFinished = errors.New("evaluation finished")
