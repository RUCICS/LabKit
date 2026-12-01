package commands

import "fmt"

// submissionProgress is where a pending submission stands, as the API
// reports it. Estimates are nil when the platform has too little history.
type submissionProgress struct {
	State          string         `json:"state"`
	Attempt        int            `json:"attempt"`
	MaxAttempts    int            `json:"max_attempts"`
	Ahead          *int           `json:"ahead,omitempty"`
	WaitSeconds    *int           `json:"wait_seconds,omitempty"`
	ElapsedSeconds *int           `json:"elapsed_seconds,omitempty"`
	TypicalSeconds *int           `json:"typical_seconds,omitempty"`
	Steps          []progressStep `json:"steps,omitempty"`
	Exclusive      string         `json:"exclusive,omitempty"`
	ExclusiveAhead *int           `json:"exclusive_ahead,omitempty"`
}

type progressStep struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Total int    `json:"total,omitempty"`
	Done  int    `json:"done,omitempty"`
	Note  string `json:"note,omitempty"`
	State string `json:"state"`
}

// describeProgress is the status line of a pending submission. Step titles
// and notes come from the lab and are shown as written.
func describeProgress(p *submissionProgress) string {
	if p == nil {
		return ""
	}
	switch p.State {
	case "queued":
		if p.Attempt > 1 {
			return fmt.Sprintf("Retrying (attempt %d of %d) · previous run hit a system error", p.Attempt, p.MaxAttempts)
		}
		if p.Ahead == nil {
			return "Queued"
		}
		if *p.Ahead == 0 {
			return "Queued · starting shortly"
		}
		line := fmt.Sprintf("Queued · %d ahead", *p.Ahead)
		if p.WaitSeconds != nil {
			line += " · about " + formatEstimateEnglish(*p.WaitSeconds)
		}
		return line
	case "running":
		line := "Running"
		if p.Attempt > 1 {
			line = fmt.Sprintf("Running (attempt %d of %d)", p.Attempt, p.MaxAttempts)
		}
		if step := runningStep(p); step != nil {
			line += " · " + step.Title
			if p.Exclusive == "waiting" {
				if p.ExclusiveAhead != nil && *p.ExclusiveAhead > 0 {
					return fmt.Sprintf("%s: queued, %d ahead", line, *p.ExclusiveAhead)
				}
				return line + ": queued"
			}
			if step.Total > 0 {
				line += fmt.Sprintf(" %d/%d", step.Done, step.Total)
			}
			if step.Note != "" {
				line += " · " + step.Note
			}
		}
		return line
	}
	return ""
}

func runningStep(p *submissionProgress) *progressStep {
	for i := range p.Steps {
		if p.Steps[i].State == "running" {
			return &p.Steps[i]
		}
	}
	return nil
}

// stepFraction is how far through its steps a running evaluation is: steps
// count equally, a counted step fills in as it goes. ok is false when the
// evaluator reported no steps.
func stepFraction(p *submissionProgress) (fraction float64, ok bool) {
	if p == nil || p.State != "running" || len(p.Steps) == 0 {
		return 0, false
	}
	sum := 0.0
	for _, step := range p.Steps {
		switch {
		case step.State == "done":
			sum++
		case step.State == "running" && step.Total > 0:
			sum += float64(step.Done) / float64(step.Total)
		}
	}
	return sum / float64(len(p.Steps)), true
}

func formatEstimateEnglish(seconds int) string {
	if seconds < 60 {
		return fmt.Sprintf("%d s", max(1, seconds))
	}
	minutes := (seconds + 59) / 60
	return fmt.Sprintf("%d min", minutes)
}
