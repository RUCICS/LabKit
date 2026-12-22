package manifest

import (
	"fmt"
	"strings"
)

// reservedProblemIDs are path segments the web app uses under /labs/{lab}/.
// "board" is held for the future lab-wide leaderboard.
var reservedProblemIDs = map[string]struct{}{"grade": {}, "board": {}}

// Validate checks that a lab manifest is complete and internally consistent.
func (m *LabManifest) Validate() error {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if m.Lab.ID == "" {
		add("lab.id is required")
	} else if !urlSafeID.MatchString(m.Lab.ID) {
		add("lab.id must be URL-safe")
	}
	if m.Lab.Name == "" {
		add("lab.name is required")
	}
	for _, issue := range materialIssues(m.Lab.Materials) {
		add("lab.%s", issue)
	}
	if m.Schedule.Open.IsZero() {
		add("schedule.open is required")
	}
	if m.Schedule.Close.IsZero() {
		add("schedule.close is required")
	}
	if len(m.Problems) == 0 {
		add("at least one problem is required")
	}

	seen := map[string]struct{}{}
	for i := range m.Problems {
		p := &m.Problems[i]
		label := fmt.Sprintf("problem[%d]", i)
		if p.ID != "" {
			label = fmt.Sprintf("problem %q", p.ID)
		}
		switch {
		case p.ID == "":
			add("%s: id is required", label)
		case !urlSafeID.MatchString(p.ID):
			add("%s: id must be URL-safe", label)
		default:
			if _, ok := reservedProblemIDs[p.ID]; ok {
				add("%s: id is reserved", label)
			}
			if _, ok := seen[p.ID]; ok {
				add("duplicate problem id %q", p.ID)
			}
			seen[p.ID] = struct{}{}
		}
		for _, issue := range p.issues() {
			add("%s: %s", label, issue)
		}
		if m.Schedule.Open.IsZero() || m.Schedule.Close.IsZero() {
			continue
		}
		eff := m.Schedule.For(p)
		if eff.Open.After(eff.Close) {
			add("%s: open must be before or equal to close", label)
		}
		if eff.Visible.After(eff.Open) {
			add("%s: open must not be before schedule.visible", label)
		}
		if !eff.LateClose.IsZero() && eff.LateClose.Before(eff.Close) {
			add("%s: late_close must not be before close (set it equal to close for no late submissions)", label)
		}
	}

	if !m.Schedule.Open.IsZero() && !m.Schedule.Close.IsZero() && m.Schedule.Open.After(m.Schedule.Close) {
		add("schedule.open must be before or equal to schedule.close")
	}
	if !m.Schedule.LateClose.IsZero() && m.Schedule.LateClose.Before(m.Schedule.Close) {
		add("schedule.late_close must not be before schedule.close")
	}
	if !m.Schedule.Visible.IsZero() && !m.Schedule.Open.IsZero() && m.Schedule.Visible.After(m.Schedule.Open) {
		add("schedule.visible must be before or equal to schedule.open")
	}

	if len(problems) > 0 {
		return fmt.Errorf("invalid lab manifest: %s", strings.Join(problems, "; "))
	}
	return nil
}

// issues lists the per-problem rule violations.
func (p *Problem) issues() []string {
	var out []string
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }

	if p.Name == "" {
		add("name is required")
	}
	out = append(out, materialIssues(p.Materials)...)
	if len(p.Submit.Files) == 0 {
		add("submit.files is required")
	}
	if p.Eval.Image == "" {
		add("eval.image is required")
	}
	if p.Quota.Daily <= 0 {
		add("quota.daily must be positive")
	}
	for i, verdict := range p.Quota.Free {
		if verdict != "build_failed" && verdict != "rejected" {
			add("quota.free[%d] must be build_failed or rejected", i)
		}
	}
	if len(p.Metrics) == 0 {
		add("at least one metric is required")
	}
	metrics := map[string]struct{}{}
	for i := range p.Metrics {
		metric := &p.Metrics[i]
		if metric.ID == "" {
			add("metric[%d].id is required", i)
		}
		if metric.Sort != MetricSortAsc && metric.Sort != MetricSortDesc {
			add("metric[%d].sort must be asc or desc", i)
		}
		switch metric.Kind {
		case MetricKindScore:
		case MetricKindPass:
			if metric.Sort != MetricSortDesc {
				add("metric[%d]: a pass metric ranks passed first; sort must be desc", i)
			}
		default:
			add("metric[%d].kind must be empty or pass", i)
		}
		if metric.ID != "" {
			if _, ok := metrics[metric.ID]; ok {
				add("duplicate metric id %q", metric.ID)
			}
			metrics[metric.ID] = struct{}{}
		}
	}
	if p.Board.RankBy == "" {
		add("board.rank_by is required")
	} else if _, ok := metrics[p.Board.RankBy]; !ok {
		add("board.rank_by %q does not match any metric id", p.Board.RankBy)
	}
	return out
}
