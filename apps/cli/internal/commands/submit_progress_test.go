package commands

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"labkit.local/apps/cli/internal/ui"
)

func intp(v int) *int { return &v }

var runningSteps = []progressStep{
	{ID: "build", Title: "编译", State: "done"},
	{ID: "check", Title: "正确性检查", Total: 12, Done: 12, State: "done"},
	{ID: "timing", Title: "性能测试", Total: 15, Done: 7, Note: "倾斜", State: "running"},
}

func TestDescribeProgress(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    *submissionProgress
		want string
	}{
		{"nothing reported", nil, ""},
		{"queued with estimate", &submissionProgress{State: "queued", Attempt: 1, MaxAttempts: 3, Ahead: intp(7), WaitSeconds: intp(170)}, "Queued · 7 ahead · about 3 min"},
		{"queued without history", &submissionProgress{State: "queued", Attempt: 1, MaxAttempts: 3, Ahead: intp(2)}, "Queued · 2 ahead"},
		{"next up", &submissionProgress{State: "queued", Attempt: 1, MaxAttempts: 3, Ahead: intp(0), WaitSeconds: intp(0)}, "Queued · starting shortly"},
		{"retrying", &submissionProgress{State: "queued", Attempt: 2, MaxAttempts: 3, Ahead: intp(0)}, "Retrying (attempt 2 of 3) · previous run hit a system error"},
		{"running a step", &submissionProgress{State: "running", Attempt: 1, MaxAttempts: 3, Steps: runningSteps}, "Running · 性能测试 7/15 · 倾斜"},
		{"waiting for the exclusive section", &submissionProgress{State: "running", Attempt: 1, MaxAttempts: 3, Steps: runningSteps, Exclusive: "waiting"}, "Running · 性能测试: queued"},
		{"behind others for the section", &submissionProgress{State: "running", Attempt: 1, MaxAttempts: 3, Steps: runningSteps, Exclusive: "waiting", ExclusiveAhead: intp(1)}, "Running · 性能测试: queued, 1 ahead"},
		{"running without steps", &submissionProgress{State: "running", Attempt: 2, MaxAttempts: 3}, "Running (attempt 2 of 3)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := describeProgress(tc.p); got != tc.want {
				t.Fatalf("describeProgress() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStepFraction(t *testing.T) {
	got, ok := stepFraction(&submissionProgress{State: "running", Steps: runningSteps})
	if !ok || got < 0.82 || got > 0.83 {
		t.Fatalf("stepFraction() = %v, %v; want (2 + 7/15) / 3", got, ok)
	}
	if _, ok := stepFraction(&submissionProgress{State: "queued"}); ok {
		t.Fatal("stepFraction() of a queued submission reported a fraction")
	}
}

func TestLiveRendererShowsReportedProgress(t *testing.T) {
	var buf bytes.Buffer
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	r := newSubmitLiveRenderer(&buf, func() time.Time { return now }, now, "running")
	if err := r.UpdateProgress(&submissionProgress{State: "running", Attempt: 1, MaxAttempts: 3, Steps: runningSteps}); err != nil {
		t.Fatalf("UpdateProgress() error = %v", err)
	}
	lines := r.renderLines()
	if got := ui.StripANSI(lines[1]); !strings.Contains(got, "Running · 性能测试 7/15 · 倾斜") {
		t.Fatalf("status line = %q", got)
	}
	// Two of four stages done, the running one 82% through its steps.
	if got := ui.StripANSI(lines[2]); !strings.HasSuffix(strings.TrimSpace(got), "70%") {
		t.Fatalf("bar line = %q, want 70%%", got)
	}

	// A report for another state (the status moved on first) is not shown.
	if err := r.Update("scoring"); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	if got := ui.StripANSI(r.renderLines()[1]); strings.Contains(got, "性能测试") {
		t.Fatalf("status line after the status moved on = %q", got)
	}
}
