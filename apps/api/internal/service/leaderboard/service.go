package leaderboard

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrLabNotFound     = errors.New("lab not found")
	ErrProblemNotFound = errors.New("problem not found")
	ErrLabHidden       = errors.New("lab hidden")
	ErrMetricNotFound  = errors.New("metric not found")
)

type Repository interface {
	dbpkg.LabReader
	ListLeaderboardByProblemAndMetricAsc(context.Context, sqlc.ListLeaderboardByProblemAndMetricAscParams) ([]sqlc.ListLeaderboardByProblemAndMetricAscRow, error)
	ListLeaderboardByProblemAndMetricDesc(context.Context, sqlc.ListLeaderboardByProblemAndMetricDescParams) ([]sqlc.ListLeaderboardByProblemAndMetricDescRow, error)
	ListLateScoresByUserProblem(context.Context, sqlc.ListLateScoresByUserProblemParams) ([]sqlc.Scores, error)
	ListScoresByProblem(context.Context, sqlc.ListScoresByProblemParams) ([]sqlc.Scores, error)
	ListProblemProfilesByProblem(context.Context, sqlc.ListProblemProfilesByProblemParams) ([]sqlc.ProblemProfiles, error)
	CountSubmissionQuotaUsage(context.Context, int64, submissionsvc.ProblemRef, time.Time, time.Time) (int64, error)
}

type Service struct {
	repo          Repository
	now           func() time.Time
	quotaLocation *time.Location
}

type Board struct {
	LabID          string                      `json:"lab_id"`
	ProblemID      string                      `json:"problem_id"`
	SelectedMetric string                      `json:"selected_metric"`
	RankAll        bool                        `json:"rank_all"`
	Metrics        []BoardMetric               `json:"metrics"`
	Rows           []BoardRow                  `json:"rows"`
	Quota          *submissionsvc.QuotaSummary `json:"quota,omitempty"`
	// LateScores are the viewer's best late result, which holds no place on
	// the board.
	LateScores []BoardScore `json:"late_scores,omitempty"`
}

type BoardMetric struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Sort     string `json:"sort"`
	Kind     string `json:"kind,omitempty"`
	Selected bool   `json:"selected,omitempty"`
}

type BoardRow struct {
	Rank        int          `json:"rank"`
	Nickname    string       `json:"nickname"`
	Track       string       `json:"track,omitempty"`
	Scores      []BoardScore `json:"scores"`
	UpdatedAt   time.Time    `json:"updated_at"`
	CurrentUser bool         `json:"current_user,omitempty"`
}

type BoardScore struct {
	MetricID string  `json:"metric_id"`
	Value    float32 `json:"value"`
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo, now: time.Now, quotaLocation: submissionsvc.DefaultQuotaLocation()}
}

func (s *Service) SetQuotaLocation(location *time.Location) {
	if location != nil {
		s.quotaLocation = location
	}
}

// Standing is a user's position on one problem's default board.
type Standing struct {
	ProblemID string                      `json:"problem_id"`
	Rank      int                         `json:"rank,omitempty"`
	Ranked    int                         `json:"ranked"`
	Score     *BoardScore                 `json:"score,omitempty"`
	LateScore *BoardScore                 `json:"late_score,omitempty"`
	Quota     *submissionsvc.QuotaSummary `json:"quota,omitempty"`
}

// Standings returns the viewer's standing on every problem of a visible lab,
// in problem order, so a lab overview needs one request.
func (s *Service) Standings(ctx context.Context, labID string, viewerUserID int64) ([]Standing, error) {
	lab, err := s.loadVisibleLab(ctx, labID)
	if err != nil {
		return nil, err
	}
	out := make([]Standing, 0, len(lab.Problems))
	for i := range lab.Problems {
		problem := &lab.Problems[i]
		board, err := s.boardFor(ctx, submissionsvc.ProblemRef{LabID: labID, ProblemID: problem.ID}, problem, "", viewerUserID)
		if err != nil {
			return nil, err
		}
		standing := Standing{ProblemID: problem.ID, Quota: board.Quota}
		for _, row := range board.Rows {
			if row.Rank > 0 {
				standing.Ranked++
			}
			if row.CurrentUser {
				standing.Rank = row.Rank
				score := BoardScore{MetricID: board.SelectedMetric, Value: metricValueFor(row.Scores, board.SelectedMetric)}
				standing.Score = &score
			}
		}
		if len(board.LateScores) > 0 {
			standing.LateScore = &BoardScore{MetricID: board.SelectedMetric, Value: metricValueFor(board.LateScores, board.SelectedMetric)}
		}
		out = append(out, standing)
	}
	return out, nil
}

func (s *Service) GetBoard(ctx context.Context, ref submissionsvc.ProblemRef, by string, viewerUserID int64) (Board, error) {
	lab, err := s.loadVisibleLab(ctx, ref.LabID)
	if err != nil {
		return Board{}, err
	}
	problem := lab.Problem(ref.ProblemID)
	if problem == nil {
		return Board{}, ErrProblemNotFound
	}
	return s.boardFor(ctx, ref, problem, by, viewerUserID)
}

func (s *Service) loadVisibleLab(ctx context.Context, labID string) (*manifest.LabManifest, error) {
	_, lab, err := dbpkg.LoadLab(ctx, s.repo, labID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrLabNotFound
		}
		return nil, err
	}
	if !lab.Schedule.VisibleAt(s.nowUTC()) {
		return nil, ErrLabHidden
	}
	return lab, nil
}

func (s *Service) boardFor(ctx context.Context, ref submissionsvc.ProblemRef, parsed *manifest.Problem, by string, viewerUserID int64) (Board, error) {
	selectedMetric, err := resolveMetric(parsed, by)
	if err != nil {
		return Board{}, err
	}

	leaderboardRows, err := s.listLeaderboardRows(ctx, ref, selectedMetric)
	if err != nil {
		return Board{}, err
	}
	scoresBySubmission, err := s.listScoresByProblem(ctx, ref)
	if err != nil {
		return Board{}, err
	}

	profiles, err := s.repo.ListProblemProfilesByProblem(ctx, sqlc.ListProblemProfilesByProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
	if err != nil {
		return Board{}, err
	}
	profileByUser := make(map[int64]sqlc.ProblemProfiles, len(profiles))
	for _, profile := range profiles {
		profileByUser[profile.UserID] = profile
	}

	rows := make([]boardEntry, 0, len(leaderboardRows))
	for _, row := range leaderboardRows {
		scoreRows := scoresBySubmission[row.submissionID]
		rowScores := scoresForMetrics(parsed.Metrics, scoreRows)
		selectedValue := metricValueFor(rowScores, selectedMetric.ID)
		nickname := "匿名"
		if strings.TrimSpace(row.nickname) != "" {
			nickname = strings.TrimSpace(row.nickname)
		}
		boardRow := BoardRow{
			Nickname:    nickname,
			Scores:      rowScores,
			UpdatedAt:   row.updatedAt,
			CurrentUser: viewerUserID != 0 && row.userID == viewerUserID,
		}
		if parsed.Board.Pick {
			if profile, ok := profileByUser[row.userID]; ok && profile.Track.Valid && strings.TrimSpace(profile.Track.String) != "" {
				boardRow.Track = strings.TrimSpace(profile.Track.String)
			}
		}
		rows = append(rows, boardEntry{
			userID:        row.userID,
			selectedValue: selectedValue,
			updatedAt:     row.updatedAt,
			row:           boardRow,
		})
	}

	sort.SliceStable(rows, func(i, j int) bool {
		left := rows[i]
		right := rows[j]
		switch selectedMetric.Sort {
		case manifest.MetricSortAsc:
			if left.selectedValue != right.selectedValue {
				return left.selectedValue < right.selectedValue
			}
			if !left.updatedAt.Equal(right.updatedAt) {
				return left.updatedAt.Before(right.updatedAt)
			}
		default:
			if left.selectedValue != right.selectedValue {
				return left.selectedValue > right.selectedValue
			}
			// Equal scores: whoever reached it first ranks higher. On a
			// pass metric that orders those who passed by when.
			if !left.updatedAt.Equal(right.updatedAt) {
				return left.updatedAt.Before(right.updatedAt)
			}
		}
		return left.userID < right.userID
	})

	board := Board{
		LabID:          ref.LabID,
		ProblemID:      ref.ProblemID,
		SelectedMetric: selectedMetric.ID,
		Metrics:        make([]BoardMetric, 0, len(parsed.Metrics)),
		Rows:           make([]BoardRow, 0, len(rows)),
	}
	for _, metric := range parsed.Metrics {
		board.Metrics = append(board.Metrics, BoardMetric{
			ID:       metric.ID,
			Name:     metric.Name,
			Sort:     string(metric.Sort),
			Kind:     string(metric.Kind),
			Selected: metric.ID == selectedMetric.ID,
		})
	}
	rankAll := parsed.Board.IsRankAll()
	board.RankAll = rankAll
	nextRank := 1
	for i := range rows {
		trackMatches := !parsed.Board.Pick ||
			strings.EqualFold(rows[i].row.Track, board.SelectedMetric)
		// On a pass metric only those who passed hold a place.
		passed := selectedMetric.Kind != manifest.MetricKindPass || rows[i].selectedValue == 1
		if (rankAll || trackMatches) && passed {
			rows[i].row.Rank = nextRank
			nextRank++
		}
		board.Rows = append(board.Rows, rows[i].row)
	}
	if viewerUserID != 0 {
		late, err := s.repo.ListLateScoresByUserProblem(ctx, sqlc.ListLateScoresByUserProblemParams{
			UserID:    viewerUserID,
			LabID:     ref.LabID,
			ProblemID: ref.ProblemID,
		})
		if err != nil {
			return Board{}, err
		}
		if len(late) > 0 {
			board.LateScores = scoresForMetrics(parsed.Metrics, late)
		}
		windowStart, windowEnd := submissionsvc.QuotaWindowForTime(s.nowUTC(), s.quotaLocationOrDefault())
		used, err := s.repo.CountSubmissionQuotaUsage(ctx, viewerUserID, ref, windowStart, windowEnd)
		if err != nil {
			return Board{}, err
		}
		board.Quota = submissionsvc.BuildQuotaSummary(parsed, int(used), s.quotaLocationOrDefault())
	}
	return board, nil
}

func (s *Service) nowUTC() time.Time {
	now := s.now
	if now == nil {
		now = time.Now
	}
	return now().UTC()
}

func (s *Service) quotaLocationOrDefault() *time.Location {
	if s != nil && s.quotaLocation != nil {
		return s.quotaLocation
	}
	return submissionsvc.DefaultQuotaLocation()
}

func resolveMetric(m *manifest.Problem, by string) (manifest.MetricSection, error) {
	wanted := strings.TrimSpace(by)
	if wanted == "" {
		wanted = m.Board.RankBy
	}
	for _, metric := range m.Metrics {
		if metric.ID == wanted {
			return metric, nil
		}
	}
	return manifest.MetricSection{}, ErrMetricNotFound
}

func (s *Service) listLeaderboardRows(ctx context.Context, ref submissionsvc.ProblemRef, metric manifest.MetricSection) ([]leaderboardRow, error) {
	switch metric.Sort {
	case manifest.MetricSortAsc:
		rows, err := s.repo.ListLeaderboardByProblemAndMetricAsc(ctx, sqlc.ListLeaderboardByProblemAndMetricAscParams{
			LabID:     ref.LabID,
			ProblemID: ref.ProblemID,
			MetricID:  metric.ID,
		})
		if err != nil {
			return nil, err
		}
		out := make([]leaderboardRow, 0, len(rows))
		for _, row := range rows {
			out = append(out, leaderboardRow{
				userID:       row.UserID,
				nickname:     row.Nickname,
				submissionID: row.SubmissionID,
				updatedAt:    row.UpdatedAt.Time.UTC(),
			})
		}
		return out, nil
	case manifest.MetricSortDesc:
		rows, err := s.repo.ListLeaderboardByProblemAndMetricDesc(ctx, sqlc.ListLeaderboardByProblemAndMetricDescParams{
			LabID:     ref.LabID,
			ProblemID: ref.ProblemID,
			MetricID:  metric.ID,
		})
		if err != nil {
			return nil, err
		}
		out := make([]leaderboardRow, 0, len(rows))
		for _, row := range rows {
			out = append(out, leaderboardRow{
				userID:       row.UserID,
				nickname:     row.Nickname,
				submissionID: row.SubmissionID,
				updatedAt:    row.UpdatedAt.Time.UTC(),
			})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported metric sort: %s", metric.Sort)
	}
}

func (s *Service) listScoresByProblem(ctx context.Context, ref submissionsvc.ProblemRef) (map[uuid.UUID][]sqlc.Scores, error) {
	rows, err := s.repo.ListScoresByProblem(ctx, sqlc.ListScoresByProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID][]sqlc.Scores)
	for _, row := range rows {
		score := sqlc.Scores{
			SubmissionID: row.SubmissionID,
			MetricID:     row.MetricID,
			Value:        row.Value,
		}
		out[row.SubmissionID] = append(out[row.SubmissionID], score)
	}
	return out, nil
}

type leaderboardRow struct {
	userID       int64
	nickname     string
	submissionID uuid.UUID
	updatedAt    time.Time
}

type boardEntry struct {
	userID        int64
	selectedValue float32
	updatedAt     time.Time
	row           BoardRow
}

func scoresForMetrics(metrics []manifest.MetricSection, scores []sqlc.Scores) []BoardScore {
	scoreByMetric := make(map[string]float32, len(scores))
	for _, score := range scores {
		scoreByMetric[score.MetricID] = score.Value
	}
	items := make([]BoardScore, 0, len(metrics))
	for _, metric := range metrics {
		items = append(items, BoardScore{
			MetricID: metric.ID,
			Value:    scoreByMetric[metric.ID],
		})
	}
	return items
}

func metricValueFor(scores []BoardScore, metricID string) float32 {
	for _, score := range scores {
		if score.MetricID == metricID {
			return score.Value
		}
	}
	return 0
}
