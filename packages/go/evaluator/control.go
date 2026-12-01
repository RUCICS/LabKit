package evaluator

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"
)

// The control channel lets an evaluator report its progress and ask for the
// host's exclusive section while it runs. The platform enables it by
// setting ControlEnv to a random token in the evaluator's environment; an
// evaluator that finds the variable unset (run by hand, or by a platform
// without the channel) must stay silent and never wait for a grant.
//
// The evaluator writes one message per stderr line:
//
//	@labkit <token> {"type":"plan","steps":[{"id":"build","title":"编译"},{"id":"check","title":"正确性检查","total":12}]}
//	@labkit <token> {"type":"step","id":"check","done":3}
//	@labkit <token> {"type":"step","id":"timing","done":0,"note":"倾斜"}
//	@labkit <token> {"type":"acquire"}
//	@labkit <token> {"type":"release"}
//
// After "acquire" it blocks reading a line from stdin until the platform
// writes {"type":"granted"}; end of input there means the platform is gone
// and must be treated as an error, not a grant. Other stderr lines are
// ignored. The token keeps a line the evaluator copies from student output
// from being taken as a message.
const (
	ControlEnv    = "LABKIT_CONTROL"
	controlPrefix = "@labkit "
)

// GrantLine is what the platform writes to the evaluator's stdin to grant
// the exclusive section.
const GrantLine = `{"type":"granted"}` + "\n"

const (
	maxSteps      = 16
	maxStepTotal  = 1_000_000
	maxTitleRunes = 32
	maxNoteRunes  = 48
)

var stepIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// StepState is where a step stands.
type StepState string

const (
	StepPending StepState = "pending"
	StepRunning StepState = "running"
	StepDone    StepState = "done"
)

// ExclusiveState is where an evaluation stands with the exclusive section.
type ExclusiveState string

const (
	ExclusiveNone    ExclusiveState = ""
	ExclusiveWaiting ExclusiveState = "waiting"
	ExclusiveHeld    ExclusiveState = "held"
)

// Step is one step of an evaluator's plan. Total 0 means the step has no
// count, only a start and an end.
type Step struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Total      int        `json:"total,omitempty"`
	Done       int        `json:"done,omitempty"`
	Note       string     `json:"note,omitempty"`
	State      StepState  `json:"state"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Progress is what the platform knows about a running evaluation. It is
// stored with the job and shown to the student as it changes.
type Progress struct {
	Steps          []Step         `json:"steps,omitempty"`
	Exclusive      ExclusiveState `json:"exclusive,omitempty"`
	ExclusiveSince *time.Time     `json:"exclusive_since,omitempty"`
	// ExclusiveSeconds is how long the evaluation has held the exclusive
	// section so far, not counting a hold in progress. The platform uses
	// it to estimate waits: the section, not the slots, is the bottleneck.
	ExclusiveSeconds float64 `json:"exclusive_seconds,omitempty"`
	// ExclusiveWaitSeconds is how long the evaluation waited for the
	// section. It depends on the queue, not the submission, so the
	// platform leaves it out of how long evaluations usually take.
	ExclusiveWaitSeconds float64 `json:"exclusive_wait_seconds,omitempty"`
}

// Action tells the runner what a control message asks of it.
type Action int

const (
	// ActionNone: the line was not a control message.
	ActionNone Action = iota
	// ActionProgress: the progress changed.
	ActionProgress
	// ActionAcquire: the evaluator waits for the exclusive section.
	ActionAcquire
	// ActionRelease: the evaluator gave the exclusive section back.
	ActionRelease
)

// Control follows one evaluation's control channel. It is not safe for
// concurrent use.
type Control struct {
	prefix   []byte
	now      func() time.Time
	progress Progress
	planned  bool
	current  int // index of the running step, -1 before the first
}

func NewControl(token string, now func() time.Time) *Control {
	return &Control{prefix: []byte(controlPrefix + token + " "), now: now, current: -1}
}

type controlMessage struct {
	Type  string `json:"type"`
	Steps []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Total int    `json:"total"`
	} `json:"steps"`
	ID   string  `json:"id"`
	Done *int    `json:"done"`
	Note *string `json:"note"`
}

// Line handles one stderr line (without its newline). A line that does not
// carry this channel's prefix is not a message: ActionNone. A message that
// breaks the protocol is an error; the evaluation must then stop, since an
// evaluator that misreports its progress may misreport its result too.
func (c *Control) Line(line []byte) (Action, error) {
	payload, ok := bytes.CutPrefix(line, c.prefix)
	if !ok {
		return ActionNone, nil
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	var msg controlMessage
	if err := dec.Decode(&msg); err != nil {
		return ActionNone, fmt.Errorf("control message is not valid JSON: %w", err)
	}
	if dec.More() {
		return ActionNone, fmt.Errorf("control message has trailing data")
	}
	switch msg.Type {
	case "plan":
		return c.plan(msg)
	case "step":
		return c.step(msg)
	case "acquire":
		if msg.Steps != nil || msg.ID != "" || msg.Done != nil || msg.Note != nil {
			return ActionNone, fmt.Errorf("acquire takes no fields")
		}
		if c.progress.Exclusive != ExclusiveNone {
			return ActionNone, fmt.Errorf("acquire while the exclusive section is %s", c.progress.Exclusive)
		}
		c.setExclusive(ExclusiveWaiting)
		return ActionAcquire, nil
	case "release":
		if msg.Steps != nil || msg.ID != "" || msg.Done != nil || msg.Note != nil {
			return ActionNone, fmt.Errorf("release takes no fields")
		}
		if c.progress.Exclusive != ExclusiveHeld {
			return ActionNone, fmt.Errorf("release without holding the exclusive section")
		}
		c.setExclusive(ExclusiveNone)
		return ActionRelease, nil
	default:
		return ActionNone, fmt.Errorf("unknown control message type %q", msg.Type)
	}
}

// Granted records that the runner granted the exclusive section.
func (c *Control) Granted() {
	if c.progress.Exclusive != ExclusiveWaiting {
		panic("evaluator: grant without a pending acquire")
	}
	c.setExclusive(ExclusiveHeld)
}

// Holding reports whether the evaluator holds the exclusive section.
func (c *Control) Holding() bool {
	return c.progress.Exclusive == ExclusiveHeld
}

// Progress returns a copy of the current progress.
func (c *Control) Progress() Progress {
	out := c.progress
	out.Steps = append([]Step(nil), c.progress.Steps...)
	return out
}

func (c *Control) plan(msg controlMessage) (Action, error) {
	if c.planned {
		return ActionNone, fmt.Errorf("plan sent twice")
	}
	if msg.ID != "" || msg.Done != nil || msg.Note != nil {
		return ActionNone, fmt.Errorf("plan takes only steps")
	}
	if len(msg.Steps) == 0 || len(msg.Steps) > maxSteps {
		return ActionNone, fmt.Errorf("plan has %d steps, want 1 to %d", len(msg.Steps), maxSteps)
	}
	seen := map[string]bool{}
	steps := make([]Step, 0, len(msg.Steps))
	for _, s := range msg.Steps {
		if !stepIDPattern.MatchString(s.ID) {
			return ActionNone, fmt.Errorf("step id %q is not 1-32 of [a-z0-9_-]", s.ID)
		}
		if seen[s.ID] {
			return ActionNone, fmt.Errorf("step id %q repeats", s.ID)
		}
		seen[s.ID] = true
		if n := utf8.RuneCountInString(s.Title); n == 0 || n > maxTitleRunes {
			return ActionNone, fmt.Errorf("step %q title has %d characters, want 1 to %d", s.ID, n, maxTitleRunes)
		}
		if s.Total < 0 || s.Total > maxStepTotal {
			return ActionNone, fmt.Errorf("step %q total %d is out of range", s.ID, s.Total)
		}
		steps = append(steps, Step{ID: s.ID, Title: s.Title, Total: s.Total, State: StepPending})
	}
	c.planned = true
	c.progress.Steps = steps
	return ActionProgress, nil
}

func (c *Control) step(msg controlMessage) (Action, error) {
	if !c.planned {
		return ActionNone, fmt.Errorf("step before plan")
	}
	if msg.Steps != nil {
		return ActionNone, fmt.Errorf("step takes no steps")
	}
	index := -1
	for i, s := range c.progress.Steps {
		if s.ID == msg.ID {
			index = i
		}
	}
	if index < 0 {
		return ActionNone, fmt.Errorf("step %q is not in the plan", msg.ID)
	}
	if index < c.current {
		return ActionNone, fmt.Errorf("step %q comes before the running step %q", msg.ID, c.progress.Steps[c.current].ID)
	}
	now := c.now().UTC()
	if index > c.current {
		for i := max(c.current, 0); i < index; i++ {
			if c.progress.Steps[i].State != StepDone {
				c.progress.Steps[i].State = StepDone
				if c.progress.Steps[i].StartedAt == nil {
					c.progress.Steps[i].StartedAt = &now
				}
				c.progress.Steps[i].FinishedAt = &now
			}
		}
		c.current = index
		c.progress.Steps[index].State = StepRunning
		c.progress.Steps[index].StartedAt = &now
	}
	step := &c.progress.Steps[index]
	if msg.Done != nil {
		if *msg.Done < step.Done {
			return ActionNone, fmt.Errorf("step %q done went back from %d to %d", step.ID, step.Done, *msg.Done)
		}
		if step.Total == 0 && *msg.Done != 0 {
			return ActionNone, fmt.Errorf("step %q has no total but reports done %d", step.ID, *msg.Done)
		}
		if *msg.Done > step.Total {
			return ActionNone, fmt.Errorf("step %q done %d exceeds total %d", step.ID, *msg.Done, step.Total)
		}
		step.Done = *msg.Done
	}
	if msg.Note != nil {
		if n := utf8.RuneCountInString(*msg.Note); n > maxNoteRunes {
			return ActionNone, fmt.Errorf("step %q note has %d characters, want at most %d", step.ID, n, maxNoteRunes)
		}
		step.Note = *msg.Note
	}
	return ActionProgress, nil
}

func (c *Control) setExclusive(state ExclusiveState) {
	if c.progress.Exclusive == ExclusiveHeld && state == ExclusiveNone {
		c.progress.ExclusiveSeconds += c.now().UTC().Sub(*c.progress.ExclusiveSince).Seconds()
	}
	if c.progress.Exclusive == ExclusiveWaiting && state == ExclusiveHeld {
		c.progress.ExclusiveWaitSeconds += c.now().UTC().Sub(*c.progress.ExclusiveSince).Seconds()
	}
	c.progress.Exclusive = state
	if state == ExclusiveNone {
		c.progress.ExclusiveSince = nil
		return
	}
	now := c.now().UTC()
	c.progress.ExclusiveSince = &now
}
