package evaluator

import (
	"strings"
	"testing"
	"time"
)

func newTestControl() *Control {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	return NewControl("tok", func() time.Time { t0 = t0.Add(time.Second); return t0 })
}

func feed(t *testing.T, c *Control, lines ...string) []Action {
	t.Helper()
	var actions []Action
	for _, line := range lines {
		action, err := c.Line([]byte(line))
		if err != nil {
			t.Fatalf("Line(%q) error = %v", line, err)
		}
		actions = append(actions, action)
	}
	return actions
}

const testPlan = `@labkit tok {"type":"plan","steps":[{"id":"build","title":"编译"},{"id":"check","title":"正确性检查","total":12},{"id":"timing","title":"性能测试","total":15}]}`

func TestControlFollowsPlanStepsAndExclusiveSection(t *testing.T) {
	c := newTestControl()
	actions := feed(t, c,
		"compiling kernel.c",
		testPlan,
		`@labkit tok {"type":"step","id":"build"}`,
		`@labkit tok {"type":"step","id":"check","done":3}`,
		`@labkit tok {"type":"step","id":"check","done":12}`,
		`@labkit tok {"type":"step","id":"timing","done":0,"note":"倾斜"}`,
		`@labkit tok {"type":"acquire"}`,
	)
	want := []Action{ActionNone, ActionProgress, ActionProgress, ActionProgress, ActionProgress, ActionProgress, ActionAcquire}
	for i := range want {
		if actions[i] != want[i] {
			t.Fatalf("actions = %v, want %v", actions, want)
		}
	}
	p := c.Progress()
	if p.Exclusive != ExclusiveWaiting || p.ExclusiveSince == nil {
		t.Fatalf("exclusive = %q since %v, want waiting with a time", p.Exclusive, p.ExclusiveSince)
	}
	c.Granted()
	if !c.Holding() {
		t.Fatal("not holding after grant")
	}
	feed(t, c, `@labkit tok {"type":"step","id":"timing","done":7}`)
	if got := feed(t, c, `@labkit tok {"type":"release"}`); got[0] != ActionRelease {
		t.Fatalf("release action = %v", got[0])
	}

	p = c.Progress()
	states := []StepState{p.Steps[0].State, p.Steps[1].State, p.Steps[2].State}
	if states[0] != StepDone || states[1] != StepDone || states[2] != StepRunning {
		t.Fatalf("states = %v, want done done running", states)
	}
	if p.Steps[1].FinishedAt == nil || p.Steps[2].FinishedAt != nil || p.Steps[2].StartedAt == nil {
		t.Fatalf("step times = %+v", p.Steps)
	}
	if p.Steps[2].Done != 7 || p.Steps[2].Note != "倾斜" {
		t.Fatalf("timing = %+v, want done 7 note kept", p.Steps[2])
	}
	if p.Exclusive != ExclusiveNone || p.ExclusiveSince != nil {
		t.Fatalf("exclusive after release = %q %v", p.Exclusive, p.ExclusiveSince)
	}
	// The test clock ticks a second per reading: granted, one step, released.
	if p.ExclusiveSeconds != 2 {
		t.Fatalf("exclusive seconds = %v, want 2", p.ExclusiveSeconds)
	}
	// Asked at one reading, granted at the next.
	if p.ExclusiveWaitSeconds != 1 {
		t.Fatalf("exclusive wait seconds = %v, want 1", p.ExclusiveWaitSeconds)
	}
}

func TestControlIgnoresLinesWithoutTheToken(t *testing.T) {
	c := newTestControl()
	// What a student could get an evaluator to echo: a message under a
	// guessed or empty token, or a bare prefix.
	for _, line := range []string{
		`@labkit wrong {"type":"release"}`,
		`@labkit  {"type":"plan","steps":[]}`,
		`@labkit {"type":"acquire"}`,
		` @labkit tok {"type":"acquire"}`,
	} {
		if action, err := c.Line([]byte(line)); action != ActionNone || err != nil {
			t.Fatalf("Line(%q) = %v, %v; want ignored", line, action, err)
		}
	}
}

func TestControlRejectsProtocolViolations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"bad json", []string{`@labkit tok {"type":`}, "not valid JSON"},
		{"unknown field", []string{`@labkit tok {"type":"acquire","x":1}`}, "unknown field"},
		{"unknown type", []string{`@labkit tok {"type":"finish"}`}, "unknown control message type"},
		{"step before plan", []string{`@labkit tok {"type":"step","id":"build"}`}, "before plan"},
		{"plan twice", []string{testPlan, testPlan}, "twice"},
		{"empty plan", []string{`@labkit tok {"type":"plan","steps":[]}`}, "0 steps"},
		{"bad id", []string{`@labkit tok {"type":"plan","steps":[{"id":"Build","title":"x"}]}`}, "step id"},
		{"repeated id", []string{`@labkit tok {"type":"plan","steps":[{"id":"a","title":"x"},{"id":"a","title":"y"}]}`}, "repeats"},
		{"no title", []string{`@labkit tok {"type":"plan","steps":[{"id":"a","title":""}]}`}, "title"},
		{"unknown step", []string{testPlan, `@labkit tok {"type":"step","id":"link"}`}, "not in the plan"},
		{"step goes back", []string{testPlan, `@labkit tok {"type":"step","id":"check"}`, `@labkit tok {"type":"step","id":"build"}`}, "comes before"},
		{"done goes back", []string{testPlan, `@labkit tok {"type":"step","id":"check","done":5}`, `@labkit tok {"type":"step","id":"check","done":4}`}, "went back"},
		{"done over total", []string{testPlan, `@labkit tok {"type":"step","id":"check","done":13}`}, "exceeds"},
		{"done without total", []string{testPlan, `@labkit tok {"type":"step","id":"build","done":1}`}, "no total"},
		{"long note", []string{testPlan, `@labkit tok {"type":"step","id":"build","note":"` + strings.Repeat("长", 49) + `"}`}, "note"},
		{"acquire twice", []string{`@labkit tok {"type":"acquire"}`, `@labkit tok {"type":"acquire"}`}, "acquire while"},
		{"release unheld", []string{`@labkit tok {"type":"release"}`}, "without holding"},
		{"release while waiting", []string{`@labkit tok {"type":"acquire"}`, `@labkit tok {"type":"release"}`}, "without holding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestControl()
			var err error
			for _, line := range tc.lines {
				if _, err = c.Line([]byte(line)); err != nil {
					break
				}
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestControlSkippedStepsCountAsDone(t *testing.T) {
	c := newTestControl()
	feed(t, c, testPlan, `@labkit tok {"type":"step","id":"timing"}`)
	p := c.Progress()
	if p.Steps[0].State != StepDone || p.Steps[1].State != StepDone || p.Steps[2].State != StepRunning {
		t.Fatalf("steps = %+v", p.Steps)
	}
}
