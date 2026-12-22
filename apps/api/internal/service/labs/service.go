package labs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrLabNotFound           = errors.New("lab not found")
	ErrLabAlreadyExists      = errors.New("lab already exists")
	ErrInvalidManifest       = errors.New("invalid manifest")
	ErrStructuralUpdate      = errors.New("structural lab update rejected")
	ErrProblemHasSubmissions = errors.New("problem has submissions")
)

// Repository reads labs outside a transaction and opens transactions for
// writes.
type Repository interface {
	dbpkg.LabReader
	ListLabs(context.Context) ([]sqlc.Labs, error)
	ListProblems(context.Context) ([]sqlc.Problems, error)
	WithTx(context.Context, func(TxRepository) error) error
}

// TxRepository is the write surface used inside a transaction.
type TxRepository interface {
	dbpkg.LabReader
	CreateLab(context.Context, sqlc.CreateLabParams) (sqlc.Labs, error)
	UpdateLab(context.Context, sqlc.UpdateLabParams) error
	CreateProblem(context.Context, sqlc.CreateProblemParams) (sqlc.Problems, error)
	UpdateProblem(context.Context, sqlc.UpdateProblemParams) error
	ProblemHasSubmissions(context.Context, sqlc.ProblemHasSubmissionsParams) (bool, error)
	DeleteProblemProfiles(context.Context, sqlc.DeleteProblemProfilesParams) error
	DeleteProblemBonusQuota(context.Context, sqlc.DeleteProblemBonusQuotaParams) error
	DeleteProblem(context.Context, sqlc.DeleteProblemParams) error
}

type Service struct {
	repo      Repository
	now       func() time.Time
	materials MaterialStore
}

// MaterialStore reports which declared material files have not been
// uploaded. Materials live in a directory named after the lab.
type MaterialStore interface {
	Missing(dir string, names []string) ([]string, error)
}

// SetMaterials enables manifests that declare materials. Without a store,
// such a manifest is rejected rather than accepted with dead links.
func (s *Service) SetMaterials(store MaterialStore) {
	s.materials = store
}

// Lab is the client view of a lab: identity, schedule, its current phase and
// its problems in authored order. Evaluator images are never included.
type Lab struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Description       string            `json:"description"`
	Materials         []string          `json:"materials"`
	Schedule          manifest.Schedule `json:"schedule"`
	Phase             manifest.Phase    `json:"phase"`
	Visible           bool              `json:"visible"`
	Problems          []Problem         `json:"problems"`
	ManifestUpdatedAt time.Time         `json:"manifest_updated_at"`
}

// Problem is the client view of one problem. Schedule is the effective
// window; ScheduleOverride holds only what the problem sets itself.
type Problem struct {
	ID               string                   `json:"id"`
	Name             string                   `json:"name"`
	Description      string                   `json:"description"`
	Materials        []string                 `json:"materials"`
	Submit           manifest.SubmitSection   `json:"submit"`
	Eval             EvalInfo                 `json:"eval"`
	Quota            manifest.QuotaSection    `json:"quota"`
	Metrics          []manifest.MetricSection `json:"metrics"`
	Board            manifest.BoardSection    `json:"board"`
	Schedule         Window                   `json:"schedule"`
	ScheduleOverride manifest.ProblemSchedule `json:"schedule_override"`
	Phase            manifest.Phase           `json:"phase"`
}

// EvalInfo is the part of the evaluator configuration students may see.
type EvalInfo struct {
	Timeout int `json:"timeout"`
}

// Window is a problem's effective schedule. LateClose is present only when
// late submissions are accepted after Close.
type Window struct {
	Open      time.Time `json:"open"`
	Close     time.Time `json:"close"`
	LateClose time.Time `json:"late_close,omitzero"`
}

// LabManifest is the complete, editable manifest of a lab, for admins.
type LabManifest struct {
	ID                string               `json:"id"`
	Name              string               `json:"name"`
	Manifest          manifest.LabManifest `json:"manifest"`
	ManifestUpdatedAt time.Time            `json:"manifest_updated_at"`
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo, now: time.Now}
}

func (s *Service) RegisterLab(ctx context.Context, rawManifest []byte) (Lab, error) {
	parsed, err := parseManifest(rawManifest)
	if err != nil {
		return Lab{}, err
	}
	if err := s.checkMaterials(parsed); err != nil {
		return Lab{}, err
	}
	err = s.repo.WithTx(ctx, func(tx TxRepository) error {
		if _, err := tx.GetLab(ctx, parsed.Lab.ID); err == nil {
			return ErrLabAlreadyExists
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		header, err := json.Marshal(parsed.Header())
		if err != nil {
			return fmt.Errorf("marshal lab header: %w", err)
		}
		if _, err := tx.CreateLab(ctx, sqlc.CreateLabParams{ID: parsed.Lab.ID, Name: parsed.Lab.Name, Manifest: header}); err != nil {
			if isUniqueViolation(err) {
				return ErrLabAlreadyExists
			}
			return err
		}
		for i := range parsed.Problems {
			if err := createProblem(ctx, tx, parsed.Lab.ID, &parsed.Problems[i], i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Lab{}, err
	}
	return s.loadView(ctx, s.repo, parsed.Lab.ID)
}

// UpdateLab replaces a lab's manifest. Problems with submissions must keep
// their structure (files, size limit, metrics, ranking metric) because
// stored submissions and scores depend on it. New problems may be added; a problem
// may be removed only while it has no submissions.
func (s *Service) UpdateLab(ctx context.Context, id string, rawManifest []byte) (Lab, error) {
	parsed, err := parseManifest(rawManifest)
	if err != nil {
		return Lab{}, err
	}
	if parsed.Lab.ID != id {
		return Lab{}, fmt.Errorf("%w: lab.id %q does not match %q", ErrStructuralUpdate, parsed.Lab.ID, id)
	}
	if err := s.checkMaterials(parsed); err != nil {
		return Lab{}, err
	}
	err = s.repo.WithTx(ctx, func(tx TxRepository) error {
		_, current, err := dbpkg.LoadLab(ctx, tx, id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrLabNotFound
			}
			return err
		}
		for _, old := range current.Problems {
			if parsed.Problem(old.ID) != nil {
				continue
			}
			has, err := tx.ProblemHasSubmissions(ctx, sqlc.ProblemHasSubmissionsParams{LabID: id, ProblemID: old.ID})
			if err != nil {
				return err
			}
			if has {
				return fmt.Errorf("%w: %q", ErrProblemHasSubmissions, old.ID)
			}
			if err := tx.DeleteProblemProfiles(ctx, sqlc.DeleteProblemProfilesParams{LabID: id, ProblemID: old.ID}); err != nil {
				return err
			}
			if err := tx.DeleteProblemBonusQuota(ctx, sqlc.DeleteProblemBonusQuotaParams{LabID: id, ProblemID: old.ID}); err != nil {
				return err
			}
			if err := tx.DeleteProblem(ctx, sqlc.DeleteProblemParams{LabID: id, ID: old.ID}); err != nil {
				return err
			}
		}
		header, err := json.Marshal(parsed.Header())
		if err != nil {
			return fmt.Errorf("marshal lab header: %w", err)
		}
		if err := tx.UpdateLab(ctx, sqlc.UpdateLabParams{ID: id, Name: parsed.Lab.Name, Manifest: header}); err != nil {
			return err
		}
		for i := range parsed.Problems {
			next := &parsed.Problems[i]
			old := current.Problem(next.ID)
			if old == nil {
				if err := createProblem(ctx, tx, id, next, i); err != nil {
					return err
				}
				continue
			}
			// Stored submissions, scores and rankings depend on a problem's
			// structure; one nobody has submitted to can still change.
			if reason := structureChange(old, next); reason != "" {
				has, err := tx.ProblemHasSubmissions(ctx, sqlc.ProblemHasSubmissionsParams{LabID: id, ProblemID: old.ID})
				if err != nil {
					return err
				}
				if has {
					return fmt.Errorf("%w: problem %q: %s", ErrStructuralUpdate, next.ID, reason)
				}
			}
			stored, err := json.Marshal(next)
			if err != nil {
				return fmt.Errorf("marshal problem %q: %w", next.ID, err)
			}
			if err := tx.UpdateProblem(ctx, sqlc.UpdateProblemParams{
				LabID:    id,
				ID:       next.ID,
				Name:     next.Name,
				Manifest: stored,
				Position: int32(i),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Lab{}, err
	}
	return s.loadView(ctx, s.repo, id)
}

// ListPublicLabs returns the labs students can see.
func (s *Service) ListPublicLabs(ctx context.Context) ([]Lab, error) {
	labs, err := s.listViews(ctx)
	if err != nil {
		return nil, err
	}
	visible := labs[:0]
	for _, lab := range labs {
		if lab.Visible {
			visible = append(visible, lab)
		}
	}
	return visible, nil
}

// ListAllLabs returns every lab, including those not yet visible, for admins.
func (s *Service) ListAllLabs(ctx context.Context) ([]Lab, error) {
	return s.listViews(ctx)
}

// GetPublicLab returns a visible lab. A hidden lab is reported as missing.
func (s *Service) GetPublicLab(ctx context.Context, id string) (Lab, error) {
	lab, err := s.loadView(ctx, s.repo, id)
	if err != nil {
		return Lab{}, err
	}
	if !lab.Visible {
		return Lab{}, ErrLabNotFound
	}
	return lab, nil
}

// GetLabManifest returns the full manifest of any lab, for admins.
func (s *Service) GetLabManifest(ctx context.Context, id string) (LabManifest, error) {
	row, m, err := dbpkg.LoadLab(ctx, s.repo, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LabManifest{}, ErrLabNotFound
		}
		return LabManifest{}, err
	}
	return LabManifest{ID: row.ID, Name: row.Name, Manifest: *m, ManifestUpdatedAt: row.ManifestUpdatedAt.Time}, nil
}

func (s *Service) loadView(ctx context.Context, r dbpkg.LabReader, id string) (Lab, error) {
	row, m, err := dbpkg.LoadLab(ctx, r, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Lab{}, ErrLabNotFound
		}
		return Lab{}, err
	}
	return View(row, m, s.nowUTC()), nil
}

func (s *Service) listViews(ctx context.Context) ([]Lab, error) {
	rows, err := s.repo.ListLabs(ctx)
	if err != nil {
		return nil, err
	}
	problems, err := s.repo.ListProblems(ctx)
	if err != nil {
		return nil, err
	}
	byLab := map[string][]sqlc.Problems{}
	for _, p := range problems {
		byLab[p.LabID] = append(byLab[p.LabID], p)
	}
	now := s.nowUTC()
	labs := make([]Lab, 0, len(rows))
	for _, row := range rows {
		m, err := dbpkg.AssembleLab(row, byLab[row.ID])
		if err != nil {
			return nil, err
		}
		labs = append(labs, View(row, m, now))
	}
	return labs, nil
}

// View builds the client view of a lab at now.
func View(row sqlc.Labs, m *manifest.LabManifest, now time.Time) Lab {
	lab := Lab{
		ID:                row.ID,
		Name:              m.Lab.Name,
		Description:       m.Lab.Description,
		Materials:         nonNil(m.Lab.Materials),
		Schedule:          m.Schedule,
		Phase:             m.PhaseAt(now),
		Visible:           m.Schedule.VisibleAt(now),
		Problems:          make([]Problem, len(m.Problems)),
		ManifestUpdatedAt: row.ManifestUpdatedAt.Time,
	}
	for i := range m.Problems {
		p := m.Problems[i].Public()
		eff := m.Schedule.For(&p)
		window := Window{Open: eff.Open, Close: eff.Close}
		if eff.LateClose.After(eff.Close) {
			window.LateClose = eff.LateClose
		}
		lab.Problems[i] = Problem{
			ID:               p.ID,
			Name:             p.Name,
			Description:      p.Description,
			Materials:        nonNil(p.Materials),
			Submit:           p.Submit,
			Eval:             EvalInfo{Timeout: p.Eval.Timeout},
			Quota:            p.Quota,
			Metrics:          p.Metrics,
			Board:            p.Board,
			Schedule:         window,
			ScheduleOverride: p.Schedule,
			Phase:            eff.PhaseAt(now),
		}
	}
	return lab
}

// checkMaterials requires every declared material to have been uploaded, so
// the web never offers a download that 404s.
func (s *Service) checkMaterials(m *manifest.LabManifest) error {
	names := m.MaterialNames()
	if len(names) == 0 {
		return nil
	}
	if s.materials == nil {
		return fmt.Errorf("%w: this server has no materials storage configured (LABKIT_MATERIALS_ROOT)", ErrInvalidManifest)
	}
	missing, err := s.materials.Missing(m.Lab.ID, names)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: materials not uploaded: %s", ErrInvalidManifest, strings.Join(missing, ", "))
	}
	return nil
}

func nonNil(names []string) []string {
	if names == nil {
		return []string{}
	}
	return append([]string(nil), names...)
}

func (s *Service) nowUTC() time.Time {
	return s.now().UTC()
}

func createProblem(ctx context.Context, tx TxRepository, labID string, p *manifest.Problem, position int) error {
	stored, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("marshal problem %q: %w", p.ID, err)
	}
	_, err = tx.CreateProblem(ctx, sqlc.CreateProblemParams{
		LabID:    labID,
		ID:       p.ID,
		Name:     p.Name,
		Manifest: stored,
		Position: int32(position),
	})
	return err
}

func parseManifest(rawManifest []byte) (*manifest.LabManifest, error) {
	parsed, err := manifest.ParseLab(rawManifest)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	return parsed, nil
}

// structureChange describes why next cannot replace current, or returns "".
// Submissions are stored against the file list and size limit, and scores
// and rankings against the metric ids and directions.
func structureChange(current, next *manifest.Problem) string {
	switch {
	case current.Submit.MaxSize != next.Submit.MaxSize:
		return "submit.max_size changed"
	case !slices.Equal(current.Submit.Files, next.Submit.Files):
		return "submit.files changed"
	case current.Board.RankBy != next.Board.RankBy:
		return "board.rank_by changed"
	case len(current.Metrics) != len(next.Metrics):
		return "metrics changed"
	}
	for i := range current.Metrics {
		if current.Metrics[i].ID != next.Metrics[i].ID || current.Metrics[i].Sort != next.Metrics[i].Sort ||
			current.Metrics[i].Kind != next.Metrics[i].Kind {
			return "metrics changed"
		}
	}
	return ""
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
