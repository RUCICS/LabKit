package personal

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	queuesvc "labkit.local/apps/api/internal/service/queue"
	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	"labkit.local/packages/go/auth"
	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/crypto/ssh"
)

var (
	ErrLabNotFound            = errors.New("lab not found")
	ErrProblemNotFound        = errors.New("problem not found")
	ErrSubmissionNotFound     = errors.New("submission not found")
	ErrInvalidNickname        = errors.New("invalid nickname")
	ErrInvalidTrack           = errors.New("invalid track")
	ErrTrackSelectionDisabled = errors.New("track selection is disabled")
	ErrUnauthorized           = errors.New("unauthorized")
)

type Repository interface {
	dbpkg.LabReader
	ListSubmissionsByUserProblem(context.Context, sqlc.ListSubmissionsByUserProblemParams) ([]sqlc.Submissions, error)
	GetUserProfileByID(context.Context, int64) (sqlc.Users, error)
	UpdateUserNickname(context.Context, sqlc.UpdateUserNicknameParams) (sqlc.Users, error)
	ListRecentSubmissionsByUser(context.Context, sqlc.ListRecentSubmissionsByUserParams) ([]sqlc.Submissions, error)
	GetSubmission(context.Context, uuid.UUID) (sqlc.Submissions, error)
	ListScoresBySubmission(context.Context, uuid.UUID) ([]sqlc.Scores, error)
	ListScoresByUserProblem(context.Context, sqlc.ListScoresByUserProblemParams) ([]sqlc.Scores, error)
	GetUserKeyByFingerprint(context.Context, string) (sqlc.UserKeys, error)
	ReserveNonce(context.Context, string) (bool, error)
	UpsertProblemProfileTrack(context.Context, sqlc.UpsertProblemProfileTrackParams) (sqlc.ProblemProfiles, error)
	ListUserKeys(context.Context, int64) ([]sqlc.UserKeys, error)
	DeleteUserKey(context.Context, sqlc.DeleteUserKeyParams) error
}

type Service struct {
	repo          Repository
	queue         *queuesvc.Service
	quotaLocation *time.Location
	now           func() time.Time
}

// SetQueue gives the service the queue it reports pending submissions'
// progress from. History with a pending submission needs it.
func (s *Service) SetQueue(queue *queuesvc.Service) {
	s.queue = queue
}

type AuthInput struct {
	KeyFingerprint string
	Method         string
	Path           string
	Timestamp      time.Time
	Nonce          string
	Signature      []byte
	Body           []byte
}

type AuthenticatedUser struct {
	UserID int64
	KeyID  int64
}

type HistoryItem struct {
	ID         uuid.UUID  `json:"id"`
	Status     string     `json:"status"`
	Late       bool       `json:"late,omitempty"`
	Verdict    string     `json:"verdict,omitempty"`
	Message    string     `json:"message,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Scores lets the history list show each result without one detail
	// request per row; empty until the submission is scored.
	Scores []Score `json:"scores,omitempty"`
	// Progress says where a queued or running submission stands.
	Progress *queuesvc.Progress `json:"progress,omitempty"`
}

type Score struct {
	MetricID string  `json:"metric_id"`
	Value    float32 `json:"value"`
}

type SubmissionDetail struct {
	HistoryItem
	LabID       string                      `json:"lab_id"`
	ProblemID   string                      `json:"problem_id"`
	KeyID       *int64                      `json:"key_id"`
	Source      string                      `json:"source"`
	ArtifactKey string                      `json:"artifact_key"`
	ContentHash string                      `json:"content_hash"`
	QuotaState  string                      `json:"quota_state,omitempty"`
	Detail      json.RawMessage             `json:"detail,omitempty"`
	Quota       *submissionsvc.QuotaSummary `json:"quota,omitempty"`
}

type HistoryResponse struct {
	Submissions []HistoryItem               `json:"submissions"`
	Quota       *submissionsvc.QuotaSummary `json:"quota,omitempty"`
}

// TrackChoice is a user's chosen track on one problem.
type TrackChoice struct {
	LabID     string `json:"lab_id"`
	ProblemID string `json:"problem_id"`
	Track     string `json:"track,omitempty"`
	Pick      bool   `json:"pick"`
}

type Key struct {
	ID         int64     `json:"id"`
	PublicKey  string    `json:"public_key"`
	DeviceName string    `json:"device_name"`
	CreatedAt  time.Time `json:"created_at"`
}

type RecentSubmission struct {
	ID        uuid.UUID `json:"id"`
	LabID     string    `json:"lab_id"`
	ProblemID string    `json:"problem_id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type UserProfile struct {
	UserID         int64              `json:"user_id"`
	StudentID      string             `json:"student_id"`
	Nickname       string             `json:"nickname"`
	Keys           []Key              `json:"keys"`
	RecentActivity []RecentSubmission `json:"recent_activity,omitempty"`
	RecentLabs     []string           `json:"recent_labs,omitempty"`
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo, quotaLocation: submissionsvc.DefaultQuotaLocation(), now: time.Now}
}

func (s *Service) SetQuotaLocation(location *time.Location) {
	if location != nil {
		s.quotaLocation = location
	}
}

func (s *Service) SetNow(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

func (s *Service) Authenticate(ctx context.Context, in AuthInput) (AuthenticatedUser, error) {
	if s == nil || s.repo == nil {
		return AuthenticatedUser{}, fmt.Errorf("personal service unavailable")
	}
	key, err := s.repo.GetUserKeyByFingerprint(ctx, in.KeyFingerprint)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AuthenticatedUser{}, ErrUnauthorized
		}
		return AuthenticatedUser{}, err
	}
	publicKey, err := parseAuthorizedKey(key.PublicKey)
	if err != nil {
		return AuthenticatedUser{}, ErrUnauthorized
	}
	payload := auth.NewPayload(strings.ToUpper(strings.TrimSpace(in.Method))+" "+strings.TrimSpace(in.Path), in.Timestamp, in.Nonce, nil).
		WithContentHash(bodyHash(in.Body))
	verifier := auth.Verifier{Now: time.Now, Nonces: s.repo}
	if err := verifier.Verify(ctx, publicKey, payload, in.Signature); err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidSignature), errors.Is(err, auth.ErrExpiredTimestamp), errors.Is(err, auth.ErrNonceReplayed), errors.Is(err, auth.ErrNonceStoreRequired):
			return AuthenticatedUser{}, ErrUnauthorized
		default:
			return AuthenticatedUser{}, err
		}
	}
	return AuthenticatedUser{UserID: key.UserID, KeyID: key.ID}, nil
}

func (s *Service) ListSubmissionHistory(ctx context.Context, userID int64, ref submissionsvc.ProblemRef) (HistoryResponse, error) {
	problem, err := s.loadProblem(ctx, ref)
	if err != nil {
		return HistoryResponse{}, err
	}
	rows, err := s.repo.ListSubmissionsByUserProblem(ctx, sqlc.ListSubmissionsByUserProblemParams{
		UserID:    userID,
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
	})
	if err != nil {
		return HistoryResponse{}, err
	}
	scoreRows, err := s.repo.ListScoresByUserProblem(ctx, sqlc.ListScoresByUserProblemParams{
		UserID:    userID,
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
	})
	if err != nil {
		return HistoryResponse{}, err
	}
	scoresBySubmission := make(map[uuid.UUID][]sqlc.Scores)
	for _, score := range scoreRows {
		scoresBySubmission[score.SubmissionID] = append(scoresBySubmission[score.SubmissionID], score)
	}
	items := make([]HistoryItem, 0, len(rows))
	for _, row := range rows {
		item := historyItemFromSubmission(row)
		item.Scores = scoresFromRows(scoresBySubmission[row.ID])
		items = append(items, item)
	}
	if err := s.attachProgress(ctx, items); err != nil {
		return HistoryResponse{}, err
	}
	windowStart, windowEnd := submissionsvc.QuotaWindowForTime(s.nowUTC(), s.quotaLocationOrDefault())
	return HistoryResponse{
		Submissions: items,
		Quota:       submissionsvc.BuildQuotaSummary(problem, submissionsvc.CountQuotaUsage(rows, windowStart, windowEnd), s.quotaLocationOrDefault()),
	}, nil
}

func (s *Service) GetSubmissionDetail(ctx context.Context, userID int64, ref submissionsvc.ProblemRef, submissionID uuid.UUID) (SubmissionDetail, error) {
	problem, err := s.loadProblem(ctx, ref)
	if err != nil {
		return SubmissionDetail{}, err
	}
	row, err := s.repo.GetSubmission(ctx, submissionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SubmissionDetail{}, ErrSubmissionNotFound
		}
		return SubmissionDetail{}, err
	}
	if row.UserID != userID || row.LabID != ref.LabID || row.ProblemID != ref.ProblemID {
		return SubmissionDetail{}, ErrSubmissionNotFound
	}
	scores, err := s.repo.ListScoresBySubmission(ctx, submissionID)
	if err != nil {
		return SubmissionDetail{}, err
	}
	rows, err := s.repo.ListSubmissionsByUserProblem(ctx, sqlc.ListSubmissionsByUserProblemParams{
		UserID:    userID,
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
	})
	if err != nil {
		return SubmissionDetail{}, err
	}
	windowStart, windowEnd := submissionsvc.QuotaWindowForTime(s.nowUTC(), s.quotaLocationOrDefault())
	detail := submissionDetailFromRow(row, scores)
	items := []HistoryItem{detail.HistoryItem}
	if err := s.attachProgress(ctx, items); err != nil {
		return SubmissionDetail{}, err
	}
	detail.HistoryItem = items[0]
	detail.Quota = submissionsvc.BuildQuotaSummary(problem, submissionsvc.CountQuotaUsage(rows, windowStart, windowEnd), s.quotaLocationOrDefault())
	return detail, nil
}

func (s *Service) UpdateTrack(ctx context.Context, userID int64, ref submissionsvc.ProblemRef, track string) (TrackChoice, error) {
	problem, err := s.loadProblem(ctx, ref)
	if err != nil {
		return TrackChoice{}, err
	}
	if !problem.Board.Pick {
		return TrackChoice{}, ErrTrackSelectionDisabled
	}
	track = strings.TrimSpace(track)
	if track == "" || !trackExists(problem, track) {
		return TrackChoice{}, ErrInvalidTrack
	}
	row, err := s.repo.UpsertProblemProfileTrack(ctx, sqlc.UpsertProblemProfileTrackParams{
		UserID:    userID,
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
		Track:     pgtype.Text{String: track, Valid: true},
	})
	if err != nil {
		return TrackChoice{}, err
	}
	return TrackChoice{
		LabID:     row.LabID,
		ProblemID: row.ProblemID,
		Track:     textValue(row.Track),
		Pick:      problem.Board.Pick,
	}, nil
}

// loadProblem returns the named problem of a lab.
func (s *Service) loadProblem(ctx context.Context, ref submissionsvc.ProblemRef) (*manifest.Problem, error) {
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

func (s *Service) ListKeys(ctx context.Context, userID int64) ([]Key, error) {
	if s == nil || s.repo == nil {
		return nil, fmt.Errorf("personal service unavailable")
	}
	rows, err := s.repo.ListUserKeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	keys := make([]Key, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, keyFromRow(row))
	}
	return keys, nil
}

func (s *Service) RevokeKey(ctx context.Context, userID, keyID int64) error {
	if s == nil || s.repo == nil {
		return fmt.Errorf("personal service unavailable")
	}
	return s.repo.DeleteUserKey(ctx, sqlc.DeleteUserKeyParams{
		ID:     keyID,
		UserID: userID,
	})
}

func (s *Service) GetProfile(ctx context.Context, userID int64) (UserProfile, error) {
	if s == nil || s.repo == nil {
		return UserProfile{}, fmt.Errorf("personal service unavailable")
	}
	user, err := s.repo.GetUserProfileByID(ctx, userID)
	if err != nil {
		return UserProfile{}, err
	}
	keys, err := s.ListKeys(ctx, userID)
	if err != nil {
		return UserProfile{}, err
	}
	recentRows, err := s.repo.ListRecentSubmissionsByUser(ctx, sqlc.ListRecentSubmissionsByUserParams{
		UserID: userID,
		Limit:  20,
	})
	if err != nil {
		return UserProfile{}, err
	}
	activity := make([]RecentSubmission, 0, len(recentRows))
	recentLabs := make([]string, 0, 8)
	seenLabs := make(map[string]bool, 8)
	for _, row := range recentRows {
		activity = append(activity, RecentSubmission{
			ID:        row.ID,
			LabID:     row.LabID,
			ProblemID: row.ProblemID,
			Status:    row.Status,
			CreatedAt: row.CreatedAt.Time,
		})
		if row.LabID != "" && !seenLabs[row.LabID] {
			seenLabs[row.LabID] = true
			recentLabs = append(recentLabs, row.LabID)
		}
	}
	return UserProfile{
		UserID:         user.ID,
		StudentID:      user.StudentID,
		Nickname:       user.Nickname,
		Keys:           keys,
		RecentActivity: activity,
		RecentLabs:     recentLabs,
	}, nil
}

func (s *Service) UpdateUserProfile(ctx context.Context, userID int64, nickname string) (UserProfile, error) {
	if s == nil || s.repo == nil {
		return UserProfile{}, fmt.Errorf("personal service unavailable")
	}
	name := strings.TrimSpace(nickname)
	if name == "" {
		return UserProfile{}, ErrInvalidNickname
	}
	_, err := s.repo.UpdateUserNickname(ctx, sqlc.UpdateUserNicknameParams{
		ID:       userID,
		Nickname: name,
	})
	if err != nil {
		return UserProfile{}, err
	}
	return s.GetProfile(ctx, userID)
}

// attachProgress fills in the progress of the pending items, reading the
// queue once and only when some item is pending.
func (s *Service) attachProgress(ctx context.Context, items []HistoryItem) error {
	pending := false
	for _, item := range items {
		pending = pending || isPending(item.Status)
	}
	if !pending {
		return nil
	}
	if s.queue == nil {
		return fmt.Errorf("personal service: queue is not configured")
	}
	snapshot, err := s.queue.Snapshot(ctx)
	if err != nil {
		return err
	}
	for i := range items {
		if !isPending(items[i].Status) {
			continue
		}
		progress, err := snapshot.Progress(items[i].ID)
		if err != nil {
			return err
		}
		items[i].Progress = progress
	}
	return nil
}

func isPending(status string) bool {
	return status == "queued" || status == "running"
}

func historyItemFromSubmission(row sqlc.Submissions) HistoryItem {
	item := HistoryItem{
		ID:        row.ID,
		Status:    row.Status,
		Late:      row.Late,
		CreatedAt: row.CreatedAt.Time,
	}
	if row.Verdict.Valid {
		item.Verdict = row.Verdict.String
	}
	if row.Message.Valid {
		item.Message = row.Message.String
	}
	if row.FinishedAt.Valid {
		finished := row.FinishedAt.Time
		item.FinishedAt = &finished
	}
	return item
}

func submissionDetailFromRow(row sqlc.Submissions, scores []sqlc.Scores) SubmissionDetail {
	detail := SubmissionDetail{
		HistoryItem: historyItemFromSubmission(row),
		LabID:       row.LabID,
		ProblemID:   row.ProblemID,
		Source:      row.Source,
		ArtifactKey: row.ArtifactKey,
		ContentHash: row.ContentHash,
		QuotaState:  row.QuotaState,
	}
	if row.KeyID.Valid {
		keyID := row.KeyID.Int64
		detail.KeyID = &keyID
	}
	if len(row.Detail) > 0 {
		detail.Detail = append(json.RawMessage(nil), row.Detail...)
	}
	detail.Scores = scoresFromRows(scores)
	return detail
}

func scoresFromRows(rows []sqlc.Scores) []Score {
	if len(rows) == 0 {
		return nil
	}
	scores := make([]Score, 0, len(rows))
	for _, row := range rows {
		scores = append(scores, Score{MetricID: row.MetricID, Value: row.Value})
	}
	return scores
}

func (s *Service) quotaLocationOrDefault() *time.Location {
	if s != nil && s.quotaLocation != nil {
		return s.quotaLocation
	}
	return submissionsvc.DefaultQuotaLocation()
}

func (s *Service) nowUTC() time.Time {
	now := time.Now
	if s != nil && s.now != nil {
		now = s.now
	}
	return now().UTC()
}

func keyFromRow(row sqlc.UserKeys) Key {
	return Key{
		ID:         row.ID,
		PublicKey:  row.PublicKey,
		DeviceName: row.DeviceName,
		CreatedAt:  row.CreatedAt.Time,
	}
}

func trackExists(m *manifest.Problem, track string) bool {
	for _, metric := range m.Metrics {
		if metric.ID == track {
			return true
		}
	}
	return false
}

func textValue(v pgtype.Text) string {
	if !v.Valid {
		return ""
	}
	return v.String
}

func parseAuthorizedKey(raw string) (ed25519.PublicKey, error) {
	publicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(raw)))
	if err != nil {
		return nil, err
	}
	cryptoKey, ok := publicKey.(ssh.CryptoPublicKey)
	if !ok {
		return nil, errors.New("public key does not expose crypto key")
	}
	edKey, ok := cryptoKey.CryptoPublicKey().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("public key is not ed25519")
	}
	return edKey, nil
}

func bodyHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
