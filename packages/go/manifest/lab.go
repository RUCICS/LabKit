package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// LabManifest describes one lab and every problem in it. Labs are authored,
// imported and edited as a whole; each problem keeps its own submission,
// evaluation, quota and ranking rules.
type LabManifest struct {
	Lab      LabInfo   `toml:"lab" json:"lab"`
	Schedule Schedule  `toml:"schedule" json:"schedule"`
	Problems []Problem `toml:"problem" json:"problems"`
}

// LabInfo is the identity and description of a lab.
type LabInfo struct {
	ID          string `toml:"id" json:"id"`
	Name        string `toml:"name" json:"name"`
	Description string `toml:"description" json:"description"`
	// Materials are files students download for the whole lab, uploaded
	// separately and named here so the web can offer them.
	Materials []string `toml:"materials" json:"materials,omitempty"`
}

// Schedule is the lab-wide time window. Problems inherit it unless they
// override open, close or late_close.
type Schedule struct {
	Visible time.Time `toml:"visible" json:"visible"`
	Open    time.Time `toml:"open" json:"open"`
	Close   time.Time `toml:"close" json:"close"`
	// LateClose ends the late window that follows close. Submissions in it
	// are evaluated but recorded as late and kept off the leaderboard. Zero,
	// or equal to close, means no late submissions.
	LateClose time.Time `toml:"late_close" json:"late_close,omitzero"`
}

// ProblemSchedule overrides the lab schedule for one problem. A zero time
// inherits the lab value. Visibility is lab-wide and cannot be overridden.
type ProblemSchedule struct {
	Open      time.Time `toml:"open" json:"open,omitzero"`
	Close     time.Time `toml:"close" json:"close,omitzero"`
	LateClose time.Time `toml:"late_close" json:"late_close,omitzero"`
}

// Problem is one ranked task inside a lab.
type Problem struct {
	ID          string          `toml:"id" json:"id"`
	Name        string          `toml:"name" json:"name"`
	Description string          `toml:"description" json:"description"`
	Materials   []string        `toml:"materials" json:"materials,omitempty"`
	Submit      SubmitSection   `toml:"submit" json:"submit"`
	Eval        EvalSection     `toml:"eval" json:"eval"`
	Quota       QuotaSection    `toml:"quota" json:"quota"`
	Metrics     []MetricSection `toml:"metric" json:"metrics"`
	Board       BoardSection    `toml:"board" json:"board"`
	Schedule    ProblemSchedule `toml:"schedule" json:"schedule"`
}

// LabHeader is the lab-level part of a manifest, stored apart from the
// problems.
type LabHeader struct {
	Lab      LabInfo  `json:"lab"`
	Schedule Schedule `json:"schedule"`
}

// Phase is where a schedule stands relative to a moment in time.
type Phase string

const (
	PhaseUpcoming Phase = "upcoming"
	PhaseOpen     Phase = "open"
	PhaseLate     Phase = "late"
	PhaseClosed   Phase = "closed"
)

// ParseLab decodes, normalizes and validates a lab manifest. It accepts TOML,
// or JSON when the document starts with '{'.
func ParseLab(data []byte) (*LabManifest, error) {
	var m LabManifest
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		if err := decodeStrict(data, &m); err != nil {
			return nil, fmt.Errorf("parse lab manifest: %w", err)
		}
	} else {
		md, err := toml.NewDecoder(bytes.NewReader(data)).Decode(&m)
		if err != nil {
			return nil, fmt.Errorf("parse lab manifest: %w", err)
		}
		// A misspelt key, or visible under [problem.schedule], would
		// otherwise be dropped without a word.
		if undecoded := md.Undecoded(); len(undecoded) > 0 {
			keys := make([]string, len(undecoded))
			for i, key := range undecoded {
				keys[i] = key.String()
			}
			return nil, fmt.Errorf("parse lab manifest: unknown keys: %s", strings.Join(keys, ", "))
		}
	}
	m.normalize()
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// AssembleLab rebuilds a lab manifest from its stored header and problems,
// normalizing and validating the result.
func AssembleLab(header LabHeader, problems []Problem) (*LabManifest, error) {
	m := LabManifest{Lab: header.Lab, Schedule: header.Schedule, Problems: problems}
	m.normalize()
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// DecodeHeader strictly decodes a stored lab header.
func DecodeHeader(raw []byte) (LabHeader, error) {
	var h LabHeader
	if err := decodeStrict(raw, &h); err != nil {
		return LabHeader{}, fmt.Errorf("decode lab header: %w", err)
	}
	return h, nil
}

// DecodeProblem strictly decodes a stored problem.
func DecodeProblem(raw []byte) (Problem, error) {
	var p Problem
	if err := decodeStrict(raw, &p); err != nil {
		return Problem{}, fmt.Errorf("decode problem: %w", err)
	}
	return p, nil
}

// decodeStrict rejects unknown keys so that a stored document whose keys
// drifted from the json tags fails instead of silently losing fields.
func decodeStrict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// MaterialNames lists every material the lab declares, its own and its
// problems', once each in declaration order.
func (m *LabManifest) MaterialNames() []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(names []string) {
		for _, name := range names {
			if _, ok := seen[name]; !ok {
				seen[name] = struct{}{}
				out = append(out, name)
			}
		}
	}
	add(m.Lab.Materials)
	for i := range m.Problems {
		add(m.Problems[i].Materials)
	}
	return out
}

// Header returns the lab-level part of the manifest.
func (m *LabManifest) Header() LabHeader {
	return LabHeader{Lab: m.Lab, Schedule: m.Schedule}
}

// Problem returns the problem with the given id, or nil.
func (m *LabManifest) Problem(id string) *Problem {
	for i := range m.Problems {
		if m.Problems[i].ID == id {
			return &m.Problems[i]
		}
	}
	return nil
}

// For returns the effective schedule of a problem: its overrides on top of
// the lab schedule.
func (s Schedule) For(p *Problem) Schedule {
	out := s
	if !p.Schedule.Open.IsZero() {
		out.Open = p.Schedule.Open
	}
	if !p.Schedule.Close.IsZero() {
		out.Close = p.Schedule.Close
	}
	if !p.Schedule.LateClose.IsZero() {
		out.LateClose = p.Schedule.LateClose
	}
	return out
}

// PhaseAt reports whether the window is upcoming, open, late or closed at now.
// Open, close and late_close are all inclusive.
func (s Schedule) PhaseAt(now time.Time) Phase {
	switch {
	case now.Before(s.Open):
		return PhaseUpcoming
	case !now.After(s.Close):
		return PhaseOpen
	case !now.After(s.LateClose):
		return PhaseLate
	default:
		return PhaseClosed
	}
}

// VisibleAt reports whether the lab is visible to students at now.
func (s Schedule) VisibleAt(now time.Time) bool {
	return !now.Before(s.Visible)
}

// PhaseAt summarizes the lab by the most active of its problems: open, then
// late, then upcoming, and closed once every problem has closed.
func (m *LabManifest) PhaseAt(now time.Time) Phase {
	anyLate, anyUpcoming := false, false
	for i := range m.Problems {
		switch m.Schedule.For(&m.Problems[i]).PhaseAt(now) {
		case PhaseOpen:
			return PhaseOpen
		case PhaseLate:
			anyLate = true
		case PhaseUpcoming:
			anyUpcoming = true
		}
	}
	if anyLate {
		return PhaseLate
	}
	if anyUpcoming {
		return PhaseUpcoming
	}
	return PhaseClosed
}

// Public returns a copy that is safe to show students: evaluator images are
// removed and no slice is shared with the receiver.
func (m *LabManifest) Public() LabManifest {
	pub := LabManifest{Lab: m.Lab, Schedule: m.Schedule, Problems: make([]Problem, len(m.Problems))}
	pub.Lab.Materials = append([]string(nil), m.Lab.Materials...)
	for i := range m.Problems {
		pub.Problems[i] = m.Problems[i].Public()
	}
	return pub
}

// Public returns a copy of the problem without its evaluator image.
func (p *Problem) Public() Problem {
	out := *p
	out.Eval.Image = ""
	out.Materials = append([]string(nil), p.Materials...)
	out.Submit.Files = append([]string(nil), p.Submit.Files...)
	out.Quota.Free = append([]string{}, p.Quota.Free...)
	out.Metrics = append([]MetricSection(nil), p.Metrics...)
	if p.Board.RankAll != nil {
		rankAll := *p.Board.RankAll
		out.Board.RankAll = &rankAll
	}
	return out
}

func (m *LabManifest) normalize() {
	if m.Schedule.Visible.IsZero() {
		m.Schedule.Visible = m.Schedule.Open
	}
	for i := range m.Problems {
		m.Problems[i].normalize()
	}
}

func (p *Problem) normalize() {
	if p.Submit.MaxSize == "" {
		p.Submit.MaxSize = "1MB"
	}
	if p.Eval.Timeout == 0 {
		p.Eval.Timeout = 300
	}
	if p.Quota.Free == nil {
		p.Quota.Free = []string{}
	}
	for i := range p.Metrics {
		if p.Metrics[i].Name == "" {
			p.Metrics[i].Name = p.Metrics[i].ID
		}
		// A pass mark ranks passed (1) above not passed (0).
		if p.Metrics[i].Kind == MetricKindPass && p.Metrics[i].Sort == "" {
			p.Metrics[i].Sort = MetricSortDesc
		}
	}
	if p.Board.RankBy == "" && len(p.Metrics) > 0 {
		p.Board.RankBy = p.Metrics[0].ID
	}
	if p.Board.Pick && p.Board.RankAll == nil {
		t := true
		p.Board.RankAll = &t
	}
}
