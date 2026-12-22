package admin

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"labkit.local/apps/api/internal/service/submissions"
	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrLabNotFound     = errors.New("lab not found")
	ErrProblemNotFound = errors.New("problem not found")
)

const recentQueueLimit int32 = 20

type Repository interface {
	dbpkg.LabReader
	GetSubmission(context.Context, uuid.UUID) (sqlc.Submissions, error)
	GetUserByID(context.Context, int64) (sqlc.Users, error)
	ListLeaderboardByProblem(context.Context, submissions.ProblemRef) ([]sqlc.Leaderboard, error)
	ListProblemProfilesByProblem(context.Context, submissions.ProblemRef) ([]sqlc.ProblemProfiles, error)
	ListScoresByProblem(context.Context, submissions.ProblemRef) ([]sqlc.Scores, error)
	ListSubmittedAtByProblem(context.Context, submissions.ProblemRef) ([]sqlc.ListSubmittedAtByProblemRow, error)
	ListRecentEvaluationJobsByProblem(context.Context, submissions.ProblemRef, int32) ([]sqlc.ListRecentEvaluationJobsByProblemRow, error)
	AdminResetProblemQuotaToday(context.Context, submissions.ProblemRef, time.Time) (int64, error)
	CountProblemParticipants(context.Context, submissions.ProblemRef) (int64, error)
	AdjustBonusQuotaForProblem(context.Context, submissions.ProblemRef, int) (int64, error)
	ResetBonusQuotaForProblem(context.Context, submissions.ProblemRef) (int64, error)
	BeginTx(context.Context) (Tx, error)
}

type Tx interface {
	ListLeaderboardByProblem(context.Context, submissions.ProblemRef) ([]sqlc.Leaderboard, error)
	CreateFreeSubmission(context.Context, sqlc.CreateFreeSubmissionParams) (sqlc.Submissions, error)
	CreateEvaluationJob(context.Context, uuid.UUID) (sqlc.EvaluationJobs, error)
	Commit(context.Context) error
	Rollback(context.Context) error
}

type Service struct {
	repo          Repository
	now           func() time.Time
	quotaLocation *time.Location
}

type ExportRankingResult struct {
	LabID     string             `json:"lab_id"`
	ProblemID string             `json:"problem_id"`
	Filename  string             `json:"filename"`
	Columns   []string           `json:"columns"`
	Rows      []ExportRankingRow `json:"rows"`
}

// ExportRankingRow is one user's best on-time or best late submission. Late
// rows have no rank: they are off the board.
type ExportRankingRow struct {
	StudentID   string    `json:"student_id"`
	Rank        int       `json:"rank,omitempty"`
	Nickname    string    `json:"nickname"`
	Track       string    `json:"track"`
	Late        bool      `json:"late"`
	SubmittedAt time.Time `json:"submitted_at"`
	Scores      []string  `json:"scores"`
}

type ReevaluateResult struct {
	LabID       string `json:"lab_id"`
	ProblemID   string `json:"problem_id"`
	JobsCreated int    `json:"jobs_created"`
}

type QueueStatus struct {
	LabID     string     `json:"lab_id"`
	ProblemID string     `json:"problem_id"`
	Jobs      []QueueJob `json:"jobs"`
}

type QueueJob struct {
	ID           string    `json:"id"`
	SubmissionID string    `json:"submission_id"`
	UserID       int64     `json:"user_id"`
	Status       string    `json:"status"`
	Attempts     int32     `json:"attempts"`
	AvailableAt  time.Time `json:"available_at"`
	WorkerID     string    `json:"worker_id,omitempty"`
	LastError    string    `json:"last_error,omitempty"`
	StartedAt    time.Time `json:"started_at,omitempty"`
	FinishedAt   time.Time `json:"finished_at,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type gradeRow struct {
	userID       int64
	submissionID uuid.UUID
	sortValue    float64
	updatedAt    time.Time
	row          ExportRankingRow
}

func NewService(repo Repository) *Service {
	return &Service{
		repo:          repo,
		now:           time.Now,
		quotaLocation: submissions.DefaultQuotaLocation(),
	}
}

func (s *Service) nowUTC() time.Time {
	return s.now().UTC()
}

func (s *Service) quotaLocationOrDefault() *time.Location {
	if s.quotaLocation != nil {
		return s.quotaLocation
	}
	return submissions.DefaultQuotaLocation()
}

type ResetQuotaResult struct {
	RowsAffected int64 `json:"rows_affected"`
}

// ResetQuota clears today's charged submissions on one problem.
func (s *Service) ResetQuota(ctx context.Context, ref submissions.ProblemRef) (ResetQuotaResult, error) {
	if _, err := s.loadProblem(ctx, ref); err != nil {
		return ResetQuotaResult{}, err
	}
	windowStart, _ := submissions.QuotaWindowForTime(s.nowUTC(), s.quotaLocationOrDefault())
	n, err := s.repo.AdminResetProblemQuotaToday(ctx, ref, windowStart)
	if err != nil {
		return ResetQuotaResult{}, err
	}
	return ResetQuotaResult{RowsAffected: n}, nil
}

type AdjustBonusQuotaResult struct {
	LabID               string `json:"lab_id"`
	ProblemID           string `json:"problem_id"`
	Delta               int    `json:"delta"`
	UsersAffected       int64  `json:"users_affected"`
	ProblemParticipants int64  `json:"problem_participants"`
	Reset               bool   `json:"reset,omitempty"`
	DryRun              bool   `json:"dry_run,omitempty"`
}

func (s *Service) AdjustBonusQuota(ctx context.Context, ref submissions.ProblemRef, delta int, dryRun bool) (AdjustBonusQuotaResult, error) {
	if _, err := s.loadProblem(ctx, ref); err != nil {
		return AdjustBonusQuotaResult{}, err
	}
	if delta == 0 {
		return AdjustBonusQuotaResult{}, fmt.Errorf("delta must be non-zero")
	}
	participants, err := s.repo.CountProblemParticipants(ctx, ref)
	if err != nil {
		return AdjustBonusQuotaResult{}, err
	}
	result := AdjustBonusQuotaResult{
		LabID:               ref.LabID,
		ProblemID:           ref.ProblemID,
		Delta:               delta,
		UsersAffected:       participants,
		ProblemParticipants: participants,
		DryRun:              dryRun,
	}
	if dryRun {
		return result, nil
	}
	result.UsersAffected, err = s.repo.AdjustBonusQuotaForProblem(ctx, ref, delta)
	if err != nil {
		return AdjustBonusQuotaResult{}, err
	}
	return result, nil
}

func (s *Service) ResetBonusQuota(ctx context.Context, ref submissions.ProblemRef, dryRun bool) (AdjustBonusQuotaResult, error) {
	if _, err := s.loadProblem(ctx, ref); err != nil {
		return AdjustBonusQuotaResult{}, err
	}
	participants, err := s.repo.CountProblemParticipants(ctx, ref)
	if err != nil {
		return AdjustBonusQuotaResult{}, err
	}
	result := AdjustBonusQuotaResult{
		LabID:               ref.LabID,
		ProblemID:           ref.ProblemID,
		UsersAffected:       participants,
		ProblemParticipants: participants,
		Reset:               true,
		DryRun:              dryRun,
	}
	if dryRun {
		return result, nil
	}
	result.UsersAffected, err = s.repo.ResetBonusQuotaForProblem(ctx, ref)
	if err != nil {
		return AdjustBonusQuotaResult{}, err
	}
	return result, nil
}

// ExportRanking returns one problem's ranking with every metric, followed by
// the best late submission of each user who has one, for grading outside
// LabKit. A user with both an on-time and a late result has two rows.
func (s *Service) ExportRanking(ctx context.Context, ref submissions.ProblemRef) (ExportRankingResult, error) {
	parsed, err := s.loadProblem(ctx, ref)
	if err != nil {
		return ExportRankingResult{}, err
	}
	rows, profiles, scoresBySubmission, usersByID, err := s.loadRankingInputs(ctx, ref)
	if err != nil {
		return ExportRankingResult{}, err
	}
	rankMetric, err := resolveMetric(parsed, parsed.Board.RankBy)
	if err != nil {
		return ExportRankingResult{}, err
	}
	submittedRows, err := s.repo.ListSubmittedAtByProblem(ctx, ref)
	if err != nil {
		return ExportRankingResult{}, err
	}
	submittedAt := make(map[uuid.UUID]time.Time, len(submittedRows))
	for _, row := range submittedRows {
		submittedAt[row.ID] = row.SubmittedAt.Time.In(s.quotaLocationOrDefault())
	}

	exportRows := make([]gradeRow, 0, len(rows))
	for _, row := range rows {
		scoreRows := scoresBySubmission[row.SubmissionID]
		scoreMap := make(map[string]float32, len(scoreRows))
		for _, score := range scoreRows {
			scoreMap[score.MetricID] = score.Value
		}
		rowMetric := rankMetric
		if parsed.Board.Pick {
			if profile, ok := profiles[row.UserID]; ok && profile.Track.Valid && strings.TrimSpace(profile.Track.String) != "" {
				// Tracks are validated when chosen and metrics cannot be
				// removed from a problem, so an unknown track is corrupt data.
				metric, err := resolveMetric(parsed, strings.TrimSpace(profile.Track.String))
				if err != nil {
					return ExportRankingResult{}, fmt.Errorf("user %d track: %w", row.UserID, err)
				}
				rowMetric = metric
			}
		}
		exportRow := ExportRankingRow{
			StudentID:   usersByID[row.UserID].StudentID,
			Nickname:    "匿名",
			Track:       "",
			Late:        row.Late,
			SubmittedAt: submittedAt[row.SubmissionID],
			Scores:      make([]string, 0, len(parsed.Metrics)),
		}
		if nickname := strings.TrimSpace(usersByID[row.UserID].Nickname); nickname != "" {
			exportRow.Nickname = nickname
		}
		if profile, ok := profiles[row.UserID]; ok {
			if profile.Track.Valid && strings.TrimSpace(profile.Track.String) != "" {
				exportRow.Track = strings.TrimSpace(profile.Track.String)
			}
		}
		for _, metric := range parsed.Metrics {
			exportRow.Scores = append(exportRow.Scores, scoreText(scoreMap[metric.ID]))
		}
		exportRows = append(exportRows, gradeRow{
			userID:       row.UserID,
			submissionID: row.SubmissionID,
			sortValue:    normalizedScore(scoreMap[rowMetric.ID], rowMetric.Sort),
			updatedAt:    row.UpdatedAt.Time.UTC(),
			row:          exportRow,
		})
	}

	sortGradeRows(exportRows)

	result := ExportRankingResult{
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
		Filename:  fmt.Sprintf("%s-%s-ranking.csv", ref.LabID, ref.ProblemID),
		Columns:   gradeColumns(parsed.Metrics),
		Rows:      make([]ExportRankingRow, 0, len(exportRows)),
	}
	for i := range exportRows {
		if !exportRows[i].row.Late {
			exportRows[i].row.Rank = i + 1
		}
		result.Rows = append(result.Rows, exportRows[i].row)
	}
	return result, nil
}

func (s *Service) Reevaluate(ctx context.Context, ref submissions.ProblemRef) (ReevaluateResult, error) {
	if _, err := s.loadProblem(ctx, ref); err != nil {
		return ReevaluateResult{}, err
	}
	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return ReevaluateResult{}, err
	}

	committed := false
	defer func() {
		if committed {
			return
		}
		_ = tx.Rollback(ctx)
	}()

	rows, err := tx.ListLeaderboardByProblem(ctx, ref)
	if err != nil {
		return ReevaluateResult{}, err
	}

	created := 0
	for _, row := range rows {
		submission, err := s.repo.GetSubmission(ctx, row.SubmissionID)
		if err != nil {
			return ReevaluateResult{}, err
		}
		createdSubmission, err := tx.CreateFreeSubmission(ctx, sqlc.CreateFreeSubmissionParams{
			UserID:      submission.UserID,
			LabID:       submission.LabID,
			ProblemID:   submission.ProblemID,
			KeyID:       submission.KeyID,
			Source:      submission.Source,
			Late:        submission.Late,
			SubmittedAt: submission.SubmittedAt,
			ArtifactKey: submission.ArtifactKey,
			ContentHash: submission.ContentHash,
			Status:      "queued",
			Verdict:     pgtype.Text{},
			Message:     pgtype.Text{},
			Detail:      nil,
			ImageDigest: pgtype.Text{},
			StartedAt:   pgtype.Timestamptz{},
			FinishedAt:  pgtype.Timestamptz{},
		})
		if err != nil {
			return ReevaluateResult{}, err
		}
		if _, err := tx.CreateEvaluationJob(ctx, createdSubmission.ID); err != nil {
			return ReevaluateResult{}, err
		}
		created++
	}
	if err := tx.Commit(ctx); err != nil {
		return ReevaluateResult{}, err
	}
	committed = true

	return ReevaluateResult{LabID: ref.LabID, ProblemID: ref.ProblemID, JobsCreated: created}, nil
}

func (s *Service) QueueStatus(ctx context.Context, ref submissions.ProblemRef) (QueueStatus, error) {
	if _, err := s.loadProblem(ctx, ref); err != nil {
		return QueueStatus{}, err
	}
	rows, err := s.repo.ListRecentEvaluationJobsByProblem(ctx, ref, recentQueueLimit)
	if err != nil {
		return QueueStatus{}, err
	}

	result := QueueStatus{
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
		Jobs:      make([]QueueJob, 0, len(rows)),
	}
	for _, row := range rows {
		result.Jobs = append(result.Jobs, QueueJob{
			ID:           row.ID.String(),
			SubmissionID: row.SubmissionID.String(),
			UserID:       row.UserID,
			Status:       row.Status,
			Attempts:     row.Attempts,
			AvailableAt:  row.AvailableAt.Time.UTC(),
			WorkerID:     textValue(row.WorkerID),
			LastError:    textValue(row.LastError),
			StartedAt:    timestamptzValue(row.StartedAt),
			FinishedAt:   timestamptzValue(row.FinishedAt),
			CreatedAt:    row.CreatedAt.Time.UTC(),
			UpdatedAt:    row.UpdatedAt.Time.UTC(),
		})
	}
	return result, nil
}

// loadProblem returns the named problem of a lab.
func (s *Service) loadProblem(ctx context.Context, ref submissions.ProblemRef) (*manifest.Problem, error) {
	_, lab, err := dbpkg.LoadLab(ctx, s.repo, ref.LabID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrLabNotFound
		}
		return nil, err
	}
	problem := lab.Problem(ref.ProblemID)
	if problem == nil {
		return nil, ErrProblemNotFound
	}
	return problem, nil
}

func (s *Service) loadRankingInputs(ctx context.Context, ref submissions.ProblemRef) ([]sqlc.Leaderboard, map[int64]sqlc.ProblemProfiles, map[uuid.UUID][]sqlc.Scores, map[int64]sqlc.Users, error) {
	leaderboardRows, err := s.repo.ListLeaderboardByProblem(ctx, ref)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	profileRows, err := s.repo.ListProblemProfilesByProblem(ctx, ref)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	scoreRows, err := s.repo.ListScoresByProblem(ctx, ref)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	profiles := make(map[int64]sqlc.ProblemProfiles, len(profileRows))
	for _, profile := range profileRows {
		profiles[profile.UserID] = profile
	}
	scoresBySubmission := make(map[uuid.UUID][]sqlc.Scores)
	for _, score := range scoreRows {
		scoresBySubmission[score.SubmissionID] = append(scoresBySubmission[score.SubmissionID], score)
	}
	usersByID := make(map[int64]sqlc.Users, len(leaderboardRows))
	for _, row := range leaderboardRows {
		user, err := s.repo.GetUserByID(ctx, row.UserID)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		usersByID[row.UserID] = user
	}

	return leaderboardRows, profiles, scoresBySubmission, usersByID, nil
}

// resolveMetric finds a metric by id. Manifest validation guarantees that
// rank_by names a metric; a track naming an unknown metric is an error.
func resolveMetric(m *manifest.Problem, id string) (manifest.MetricSection, error) {
	for _, metric := range m.Metrics {
		if metric.ID == id {
			return metric, nil
		}
	}
	return manifest.MetricSection{}, fmt.Errorf("problem %q has no metric %q", m.ID, id)
}

func sortGradeRows(rows []gradeRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		left := rows[i]
		right := rows[j]
		if left.row.Late != right.row.Late {
			return !left.row.Late
		}
		if left.sortValue != right.sortValue {
			return left.sortValue > right.sortValue
		}
		if !left.updatedAt.Equal(right.updatedAt) {
			return left.updatedAt.After(right.updatedAt)
		}
		return left.userID < right.userID
	})
}

func normalizedScore(value float32, sortDir manifest.MetricSort) float64 {
	score := float64(value)
	if sortDir == manifest.MetricSortAsc {
		return -score
	}
	return score
}

func scoreText(value float32) string {
	return strconv.FormatFloat(float64(value), 'f', -1, 32)
}

func gradeColumns(metrics []manifest.MetricSection) []string {
	columns := []string{"student_id", "rank", "nickname", "track", "late", "submitted_at"}
	for _, metric := range metrics {
		columns = append(columns, metric.ID)
	}
	return columns
}

func textValue(v pgtype.Text) string {
	if !v.Valid {
		return ""
	}
	return strings.TrimSpace(v.String)
}

func timestamptzValue(v pgtype.Timestamptz) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return v.Time.UTC()
}
