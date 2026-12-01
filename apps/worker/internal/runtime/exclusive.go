package runtime

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Exclusive is the worker's exclusive section: a set of cores (and their
// memory nodes) that one evaluation at a time moves onto for the phase it
// asks to run undisturbed, typically timing. Evaluations run everywhere
// else on the shared cores, several at once.
//
// It is granted in submission order, not in the order evaluations ask:
// an evaluation that reached its timing phase faster must not overtake an
// earlier submission that is also waiting.
type Exclusive struct {
	// CPUs and Mems are the cores and memory nodes of the section, in
	// docker's --cpuset-cpus / --cpuset-mems syntax.
	CPUs string
	Mems string

	mu      sync.Mutex
	held    bool
	waiters []*exclusiveWaiter
}

type exclusiveWaiter struct {
	order   time.Time
	granted chan struct{}
}

// CPUCount is how many cores the section has, the CPU quota an evaluation
// gets while it holds the section.
func (e *Exclusive) CPUCount() (int, error) {
	return cpusetSize(e.CPUs)
}

// Acquire blocks until the section is the caller's or ctx ends. order is
// the submission time of the evaluation asking.
func (e *Exclusive) Acquire(ctx context.Context, order time.Time) error {
	w := &exclusiveWaiter{order: order, granted: make(chan struct{})}
	e.mu.Lock()
	e.waiters = append(e.waiters, w)
	sort.SliceStable(e.waiters, func(i, j int) bool { return e.waiters[i].order.Before(e.waiters[j].order) })
	e.grantLocked()
	e.mu.Unlock()

	select {
	case <-w.granted:
		return nil
	case <-ctx.Done():
		e.mu.Lock()
		defer e.mu.Unlock()
		select {
		case <-w.granted:
			// Granted just as ctx ended: hand the section on.
			e.held = false
			e.grantLocked()
		default:
			for i, other := range e.waiters {
				if other == w {
					e.waiters = append(e.waiters[:i], e.waiters[i+1:]...)
					break
				}
			}
		}
		return context.Cause(ctx)
	}
}

// Release gives the section back; the earliest waiting submission gets it.
func (e *Exclusive) Release() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.held {
		panic("runtime: release of an exclusive section nobody holds")
	}
	e.held = false
	e.grantLocked()
}

// Waiting reports how many evaluations wait for the section.
func (e *Exclusive) Waiting() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.waiters)
}

func (e *Exclusive) grantLocked() {
	if e.held || len(e.waiters) == 0 {
		return
	}
	next := e.waiters[0]
	e.waiters = e.waiters[1:]
	e.held = true
	close(next.granted)
}

// cpusetSize counts the cores in a cpuset list such as "1,3,5,7" or "0-3,8".
func cpusetSize(list string) (int, error) {
	n := 0
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, fmt.Errorf("cpuset %q has an empty entry", list)
		}
		var lo, hi int
		if strings.Contains(part, "-") {
			if _, err := fmt.Sscanf(part, "%d-%d", &lo, &hi); err != nil || hi < lo {
				return 0, fmt.Errorf("cpuset %q: bad range %q", list, part)
			}
		} else {
			if _, err := fmt.Sscanf(part, "%d", &lo); err != nil {
				return 0, fmt.Errorf("cpuset %q: bad core %q", list, part)
			}
			hi = lo
		}
		n += hi - lo + 1
	}
	return n, nil
}
