package submissions

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"labkit.local/apps/api/internal/storage"
	"labkit.local/packages/go/auth"
	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/ssh"
)

var (
	ErrLabNotFound        = errors.New("lab not found")
	ErrProblemNotFound    = errors.New("problem not found")
	ErrMissingFiles       = errors.New("missing required files")
	ErrInvalidSignature   = errors.New("invalid signature")
	ErrProblemClosed      = errors.New("problem is not open for submissions")
	ErrSubmissionKey      = errors.New("submission key not found")
	ErrInvalidSubmission  = errors.New("invalid submission")
	ErrSubmissionTooLarge = errors.New("submission exceeds manifest max_size")
	ErrDailyQuotaExceeded = errors.New("daily quota exceeded")
)

type UploadFile struct {
	Name    string
	Content []byte
}

const (
	// SourceCLI marks a submission signed by a CLI key.
	SourceCLI = "cli"
	// SourceWeb marks a submission made from a browser session.
	SourceWeb = "web"
)

type SessionSubmitInput struct {
	LabID     string
	ProblemID string
	UserID    int64
	Files     []UploadFile
}

type SubmitInput struct {
	LabID          string
	ProblemID      string
	KeyFingerprint string
	Timestamp      time.Time
	Nonce          string
	Signature      []byte
	Files          []UploadFile
}

type Submission struct {
	ID          uuid.UUID     `json:"id"`
	Status      string        `json:"status"`
	ArtifactKey string        `json:"artifact_key"`
	ContentHash string        `json:"content_hash"`
	Late        bool          `json:"late,omitempty"`
	Quota       *QuotaSummary `json:"quota,omitempty"`
}

type ArtifactStore interface {
	Save(context.Context, string, []byte) error
	Delete(context.Context, string) error
}

// ProblemRef names one problem of one lab.
type ProblemRef struct {
	LabID     string
	ProblemID string
}

type Repository interface {
	dbpkg.LabReader
	GetUserKeyByFingerprint(context.Context, string) (sqlc.UserKeys, error)
	ListUserKeys(context.Context, int64) ([]sqlc.UserKeys, error)
	ReserveNonce(context.Context, string) (bool, error)
	CountSubmissionQuotaUsage(context.Context, int64, ProblemRef, time.Time, time.Time) (int64, error)
	GetBonusQuotaRemaining(context.Context, int64, ProblemRef) (int, error)
	GetLatestSubmissionByUserProblem(context.Context, int64, ProblemRef) (sqlc.Submissions, error)
	BeginTx(context.Context) (Tx, error)
}

type Tx interface {
	LockSubmissionQuota(context.Context, int64, ProblemRef, time.Time) error
	CountSubmissionQuotaUsage(context.Context, int64, ProblemRef, time.Time, time.Time) (int64, error)
	ConsumeBonusQuota(context.Context, int64, ProblemRef) (int, bool, error)
	ReserveNonce(context.Context, string) (bool, error)
	CreateSubmission(context.Context, sqlc.CreateSubmissionParams) (sqlc.Submissions, error)
	CreateBonusSubmission(context.Context, sqlc.CreateSubmissionParams) (sqlc.Submissions, error)
	CreateEvaluationJob(context.Context, uuid.UUID) (sqlc.EvaluationJobs, error)
	Commit(context.Context) error
	Rollback(context.Context) error
}

type Service struct {
	repo          Repository
	artifacts     ArtifactStore
	now           func() time.Time
	verifier      auth.Verifier
	quotaLocation *time.Location
}

type dailyQuotaExceededError struct {
	daily    int
	used     int
	location *time.Location
}

func (e *dailyQuotaExceededError) Error() string {
	return fmt.Sprintf(
		"Daily submission limit reached (%d/%d). Quota resets at 00:00 %s.",
		e.used,
		e.daily,
		quotaLocationName(e.location),
	)
}

func (e *dailyQuotaExceededError) Is(target error) bool {
	return target == ErrDailyQuotaExceeded
}

func NewService(repo Repository, artifacts ArtifactStore) *Service {
	return &Service{
		repo:          repo,
		artifacts:     artifacts,
		now:           time.Now,
		verifier:      auth.Verifier{Now: time.Now},
		quotaLocation: defaultQuotaLocation(),
	}
}

func (s *Service) SetQuotaLocation(location *time.Location) {
	if location == nil {
		return
	}
	s.quotaLocation = location
}

// Intake accepts a submission signed by a CLI key.
func (s *Service) Intake(ctx context.Context, input SubmitInput) (Submission, error) {
	ref := ProblemRef{LabID: input.LabID, ProblemID: input.ProblemID}
	prepared, err := s.prepare(ctx, ref, input.Files)
	if err != nil {
		return Submission{}, err
	}

	key, err := s.repo.GetUserKeyByFingerprint(ctx, input.KeyFingerprint)
	if err != nil {
		return Submission{}, err
	}
	publicKey, err := parseAuthorizedKey(key.PublicKey)
	if err != nil {
		return Submission{}, fmt.Errorf("%w: %v", ErrInvalidSignature, err)
	}
	verifier := s.verifier
	verifier.Now = s.nowUTC
	payload := auth.NewPayload(input.LabID, input.Timestamp, input.Nonce, prepared.fileNames).
		WithProblem(input.ProblemID).
		WithContentHash(prepared.contentHash)
	if err := verifier.VerifySignature(publicKey, payload, input.Signature); err != nil {
		if errors.Is(err, auth.ErrInvalidSignature) {
			return Submission{}, ErrInvalidSignature
		}
		return Submission{}, err
	}

	return s.enqueue(ctx, enqueueInput{
		ref:      ref,
		userID:   key.UserID,
		keyID:    pgtype.Int8{Int64: key.ID, Valid: true},
		source:   SourceCLI,
		nonce:    input.Nonce,
		prepared: prepared,
	})
}

// IntakeFromSession accepts a submission from an authenticated browser
// session. The session already proves who the user is, and TLS protects the
// upload, so there is no signature or replay nonce to check.
func (s *Service) IntakeFromSession(ctx context.Context, input SessionSubmitInput) (Submission, error) {
	if input.UserID <= 0 {
		return Submission{}, fmt.Errorf("session submission without user")
	}
	ref := ProblemRef{LabID: input.LabID, ProblemID: input.ProblemID}
	prepared, err := s.prepare(ctx, ref, input.Files)
	if err != nil {
		return Submission{}, err
	}
	return s.enqueue(ctx, enqueueInput{
		ref:      ref,
		userID:   input.UserID,
		source:   SourceWeb,
		prepared: prepared,
	})
}

type preparedSubmission struct {
	problem     *manifest.Problem
	late        bool
	fileNames   []string
	archive     []byte
	contentHash string
}

// prepare checks the problem takes submissions now, validates the files against its
// manifest and archives them.
func (s *Service) prepare(ctx context.Context, ref ProblemRef, files []UploadFile) (preparedSubmission, error) {
	lab, problem, err := s.loadProblem(ctx, ref)
	if err != nil {
		return preparedSubmission{}, err
	}
	phase := lab.Schedule.For(problem).PhaseAt(s.nowUTC())
	if phase != manifest.PhaseOpen && phase != manifest.PhaseLate {
		return preparedSubmission{}, ErrProblemClosed
	}
	if err := validateFiles(problem.Submit.Files, problem.Submit.MaxSize, files); err != nil {
		return preparedSubmission{}, err
	}

	fileNames := make([]string, 0, len(files))
	artifactFiles := make([]storage.ArtifactFile, 0, len(files))
	for _, file := range files {
		fileNames = append(fileNames, file.Name)
		artifactFiles = append(artifactFiles, storage.ArtifactFile{Name: file.Name, Content: file.Content})
	}
	archive, contentHash, err := storage.Archive(artifactFiles)
	if err != nil {
		return preparedSubmission{}, fmt.Errorf("archive submission: %w", err)
	}
	return preparedSubmission{
		problem:     problem,
		late:        phase == manifest.PhaseLate,
		fileNames:   fileNames,
		archive:     archive,
		contentHash: contentHash,
	}, nil
}

type enqueueInput struct {
	ref      ProblemRef
	userID   int64
	keyID    pgtype.Int8
	source   string
	nonce    string // empty for session submissions, which have no nonce
	prepared preparedSubmission
}

// enqueue charges quota, stores the artifact and queues the evaluation job.
func (s *Service) enqueue(ctx context.Context, in enqueueInput) (result Submission, err error) {
	problem := in.prepared.problem
	artifactKey := buildArtifactKey(in.ref, in.userID, in.prepared.fileNames, in.prepared.contentHash)
	savedArtifact := false
	committed := false
	defer func() {
		if !savedArtifact || committed {
			return
		}
		if deleteErr := s.artifacts.Delete(ctx, artifactKey); deleteErr != nil {
			err = errors.Join(err, deleteErr)
		}
	}()

	tx, err := s.repo.BeginTx(ctx)
	if err != nil {
		return Submission{}, err
	}
	defer func() {
		if !committed {
			_ = tx.Rollback(ctx)
		}
	}()
	windowStart, windowEnd := quotaWindowForTime(s.nowUTC(), s.quotaLocationOrDefault())
	if err := tx.LockSubmissionQuota(ctx, in.userID, in.ref, windowStart); err != nil {
		return Submission{}, err
	}
	usedBefore, dailyExhausted, err := s.checkDailyQuota(ctx, tx, problem, in.userID, in.ref, windowStart, windowEnd)
	if err != nil {
		return Submission{}, err
	}
	bonusUsed := false
	bonusRemainingAfter := 0
	if dailyExhausted {
		remaining, consumed, err := tx.ConsumeBonusQuota(ctx, in.userID, in.ref)
		if err != nil {
			return Submission{}, err
		}
		if !consumed {
			return Submission{}, NewDailyQuotaExceededError(problem.Quota.Daily, int(usedBefore), s.quotaLocationOrDefault())
		}
		bonusUsed = true
		bonusRemainingAfter = remaining
	}
	if err := s.artifacts.Save(ctx, artifactKey, in.prepared.archive); err != nil {
		return Submission{}, fmt.Errorf("persist artifact: %w", err)
	}
	savedArtifact = true
	if in.nonce != "" {
		if reserved, err := tx.ReserveNonce(ctx, in.nonce); err != nil {
			return Submission{}, err
		} else if !reserved {
			return Submission{}, auth.ErrNonceReplayed
		}
	}

	createParams := sqlc.CreateSubmissionParams{
		UserID:      in.userID,
		LabID:       in.ref.LabID,
		ProblemID:   in.ref.ProblemID,
		KeyID:       in.keyID,
		ArtifactKey: artifactKey,
		ContentHash: in.prepared.contentHash,
		Status:      "queued",
		Source:      in.source,
		Late:        in.prepared.late,
	}
	var submissionRow sqlc.Submissions
	if bonusUsed {
		submissionRow, err = tx.CreateBonusSubmission(ctx, createParams)
	} else {
		submissionRow, err = tx.CreateSubmission(ctx, createParams)
	}
	if err != nil {
		return Submission{}, err
	}
	if _, err := tx.CreateEvaluationJob(ctx, submissionRow.ID); err != nil {
		return Submission{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Submission{}, err
	}
	committed = true
	savedArtifact = false

	usedAfter := int(usedBefore)
	if !bonusUsed {
		usedAfter++
	}
	return Submission{
		ID:          submissionRow.ID,
		Status:      submissionRow.Status,
		ArtifactKey: submissionRow.ArtifactKey,
		ContentHash: submissionRow.ContentHash,
		Late:        submissionRow.Late,
		Quota:       BuildQuotaSummaryWithBonus(problem, usedAfter, bonusRemainingAfter, s.quotaLocationOrDefault()),
	}, nil
}

func (s *Service) GetSubmitPrecheck(ctx context.Context, userID int64, ref ProblemRef) (SubmitPrecheck, error) {
	_, problem, err := s.loadProblem(ctx, ref)
	if err != nil {
		return SubmitPrecheck{}, err
	}

	windowStart, windowEnd := QuotaWindowForTime(s.nowUTC(), s.quotaLocationOrDefault())
	used, err := s.repo.CountSubmissionQuotaUsage(ctx, userID, ref, windowStart, windowEnd)
	if err != nil {
		return SubmitPrecheck{}, err
	}
	bonusRemaining, err := s.repo.GetBonusQuotaRemaining(ctx, userID, ref)
	if err != nil {
		return SubmitPrecheck{}, err
	}

	precheck := SubmitPrecheck{
		Quota: BuildQuotaSummaryWithBonus(problem, int(used), bonusRemaining, s.quotaLocationOrDefault()),
	}
	latest, err := s.repo.GetLatestSubmissionByUserProblem(ctx, userID, ref)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return precheck, nil
		}
		return SubmitPrecheck{}, err
	}
	precheck.LatestSubmission = LatestSubmissionHintFromRow(latest)
	return precheck, nil
}

func (s *Service) nowUTC() time.Time {
	now := s.now
	if now == nil {
		now = time.Now
	}
	return now().UTC()
}

// loadProblem reads the lab and returns it with the named problem.
func (s *Service) loadProblem(ctx context.Context, ref ProblemRef) (*manifest.LabManifest, *manifest.Problem, error) {
	_, lab, err := dbpkg.LoadLab(ctx, s.repo, ref.LabID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, ErrLabNotFound
		}
		return nil, nil, err
	}
	problem := lab.Problem(ref.ProblemID)
	if problem == nil {
		return nil, nil, ErrProblemNotFound
	}
	return lab, problem, nil
}

// checkDailyQuota returns today's charged submissions for the problem and
// whether the daily quota is used up. Manifest validation guarantees a
// positive daily quota.
func (s *Service) checkDailyQuota(ctx context.Context, tx Tx, problem *manifest.Problem, userID int64, ref ProblemRef, windowStart, windowEnd time.Time) (int64, bool, error) {
	used, err := tx.CountSubmissionQuotaUsage(ctx, userID, ref, windowStart, windowEnd)
	if err != nil {
		return 0, false, err
	}
	return used, used >= int64(problem.Quota.Daily), nil
}

func (s *Service) quotaLocationOrDefault() *time.Location {
	if s.quotaLocation != nil {
		return s.quotaLocation
	}
	return defaultQuotaLocation()
}

func quotaWindowForTime(now time.Time, location *time.Location) (time.Time, time.Time) {
	localNow := now.In(location)
	start := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, location)
	return start, start.AddDate(0, 0, 1)
}

func quotaLocationName(location *time.Location) string {
	if location == nil || strings.TrimSpace(location.String()) == "" {
		return "Asia/Shanghai"
	}
	return location.String()
}

func submissionQuotaLockKey(userID int64, ref ProblemRef, dayStart time.Time) int64 {
	hash := fnv.New64a()
	_, _ = fmt.Fprintf(hash, "%d|%s|%s|%s", userID, ref.LabID, ref.ProblemID, dayStart.Format(time.RFC3339))
	return int64(hash.Sum64())
}

func NewDailyQuotaExceededError(daily, used int, location *time.Location) error {
	return &dailyQuotaExceededError{
		daily:    daily,
		used:     used,
		location: location,
	}
}

func defaultQuotaLocation() *time.Location {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err == nil {
		return location
	}
	return time.FixedZone("Asia/Shanghai", 8*60*60)
}

func validateFiles(expected []string, maxSize string, files []UploadFile) error {
	if len(files) == 0 {
		return ErrMissingFiles
	}
	limit, err := parseMaxSize(maxSize)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSubmission, err)
	}
	expectedSet := make(map[string]struct{}, len(expected))
	for _, name := range expected {
		expectedSet[name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(files))
	for _, file := range files {
		name := file.Name
		if strings.TrimSpace(name) != name {
			return ErrInvalidSubmission
		}
		if name == "" || strings.Contains(name, "/") || strings.Contains(name, "\\") {
			return ErrInvalidSubmission
		}
		if _, ok := expectedSet[name]; !ok {
			return ErrInvalidSubmission
		}
		if _, ok := seen[name]; ok {
			return ErrInvalidSubmission
		}
		if int64(len(file.Content)) > limit {
			return ErrSubmissionTooLarge
		}
		seen[name] = struct{}{}
	}
	for _, required := range expected {
		if _, ok := seen[required]; !ok {
			return ErrMissingFiles
		}
	}
	return nil
}

func parseMaxSize(raw string) (int64, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return 0, errors.New("max size is required")
	}

	units := []struct {
		suffix string
		scale  int64
	}{
		{suffix: "GB", scale: 1000 * 1000 * 1000},
		{suffix: "MB", scale: 1000 * 1000},
		{suffix: "KB", scale: 1000},
		{suffix: "B", scale: 1},
	}
	for _, unit := range units {
		suffix := unit.suffix
		if !strings.HasSuffix(s, suffix) {
			continue
		}
		valuePart := strings.TrimSpace(strings.TrimSuffix(s, suffix))
		if valuePart == "" {
			return 0, fmt.Errorf("invalid max size %q", raw)
		}
		value, err := strconv.ParseFloat(valuePart, 64)
		if err != nil || value <= 0 {
			return 0, fmt.Errorf("invalid max size %q", raw)
		}
		size := value * float64(unit.scale)
		if size > math.MaxInt64 {
			return 0, fmt.Errorf("invalid max size %q", raw)
		}
		return int64(size), nil
	}
	return 0, fmt.Errorf("unsupported max size unit in %q", raw)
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

func buildArtifactKey(ref ProblemRef, userID int64, fileNames []string, contentHash string) string {
	names := append([]string(nil), fileNames...)
	slices.Sort(names)
	fingerprint := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return fmt.Sprintf("%s/%s/%d/%s-%s.tar.gz", ref.LabID, ref.ProblemID, userID, hex.EncodeToString(fingerprint[:8]), contentHash[:16])
}

type repo struct {
	store *dbpkg.Store
	pool  *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repo{
		store: dbpkg.New(pool),
		pool:  pool,
	}
}

func (r *repo) GetLab(ctx context.Context, labID string) (sqlc.Labs, error) {
	return r.store.GetLab(ctx, labID)
}

func (r *repo) ListProblemsByLab(ctx context.Context, labID string) ([]sqlc.Problems, error) {
	return r.store.ListProblemsByLab(ctx, labID)
}

func (r *repo) GetUserKeyByFingerprint(ctx context.Context, fingerprint string) (sqlc.UserKeys, error) {
	fingerprintText := pgtype.Text{String: fingerprint, Valid: strings.TrimSpace(fingerprint) != ""}
	row, err := r.store.GetUserKeyByFingerprint(ctx, fingerprintText)
	if err == nil {
		return row, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return sqlc.UserKeys{}, err
	}
	// Only keys registered before fingerprints were stored need the slow path;
	// scanning every active key here made each unknown fingerprint cost O(keys).
	rows, err := r.store.ListActiveUserKeysWithoutFingerprint(ctx)
	if err != nil {
		return sqlc.UserKeys{}, err
	}
	for _, row := range rows {
		publicKey, err := parseAuthorizedKey(row.PublicKey)
		if err != nil {
			continue
		}
		if auth.PublicKeyFingerprint(publicKey) == fingerprint {
			_ = r.store.UpdateUserKeyFingerprint(ctx, sqlc.UpdateUserKeyFingerprintParams{
				ID:          row.ID,
				Fingerprint: fingerprintText,
			})
			return row, nil
		}
	}
	return sqlc.UserKeys{}, pgx.ErrNoRows
}

func (r *repo) ListUserKeys(ctx context.Context, userID int64) ([]sqlc.UserKeys, error) {
	return r.store.ListUserKeys(ctx, userID)
}

func (r *repo) ReserveNonce(ctx context.Context, nonce string) (bool, error) {
	tag, err := r.pool.Exec(ctx, `INSERT INTO used_nonces (nonce) VALUES ($1) ON CONFLICT DO NOTHING`, nonce)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (r *repo) CountSubmissionQuotaUsage(ctx context.Context, userID int64, ref ProblemRef, start, end time.Time) (int64, error) {
	return r.store.CountSubmissionQuotaUsage(ctx, sqlc.CountSubmissionQuotaUsageParams{
		UserID:      userID,
		LabID:       ref.LabID,
		ProblemID:   ref.ProblemID,
		CreatedAt:   pgtype.Timestamptz{Time: start, Valid: true},
		CreatedAt_2: pgtype.Timestamptz{Time: end, Valid: true},
	})
}

func (r *repo) GetBonusQuotaRemaining(ctx context.Context, userID int64, ref ProblemRef) (int, error) {
	remaining, err := r.store.GetBonusQuota(ctx, sqlc.GetBonusQuotaParams{
		UserID:    userID,
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return int(remaining), nil
}

func (r *repo) GetLatestSubmissionByUserProblem(ctx context.Context, userID int64, ref ProblemRef) (sqlc.Submissions, error) {
	return r.store.GetLatestSubmissionByUserProblem(ctx, sqlc.GetLatestSubmissionByUserProblemParams{
		UserID:    userID,
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
	})
}

func (r *repo) BeginTx(ctx context.Context) (Tx, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return &storeTx{tx: tx, store: dbpkg.New(tx)}, nil
}

type storeTx struct {
	tx    pgx.Tx
	store *dbpkg.Store
}

func (tx *storeTx) LockSubmissionQuota(ctx context.Context, userID int64, ref ProblemRef, dayStart time.Time) error {
	_, err := tx.tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, submissionQuotaLockKey(userID, ref, dayStart))
	return err
}

func (tx *storeTx) CountSubmissionQuotaUsage(ctx context.Context, userID int64, ref ProblemRef, start, end time.Time) (int64, error) {
	return tx.store.CountSubmissionQuotaUsage(ctx, sqlc.CountSubmissionQuotaUsageParams{
		UserID:      userID,
		LabID:       ref.LabID,
		ProblemID:   ref.ProblemID,
		CreatedAt:   pgtype.Timestamptz{Time: start, Valid: true},
		CreatedAt_2: pgtype.Timestamptz{Time: end, Valid: true},
	})
}

func (tx *storeTx) ReserveNonce(ctx context.Context, nonce string) (bool, error) {
	tag, err := tx.tx.Exec(ctx, `INSERT INTO used_nonces (nonce) VALUES ($1) ON CONFLICT DO NOTHING`, nonce)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (tx *storeTx) CreateSubmission(ctx context.Context, arg sqlc.CreateSubmissionParams) (sqlc.Submissions, error) {
	return tx.store.CreateSubmission(ctx, arg)
}

func (tx *storeTx) CreateBonusSubmission(ctx context.Context, arg sqlc.CreateSubmissionParams) (sqlc.Submissions, error) {
	return tx.store.CreateBonusSubmission(ctx, sqlc.CreateBonusSubmissionParams{
		UserID:      arg.UserID,
		LabID:       arg.LabID,
		ProblemID:   arg.ProblemID,
		KeyID:       arg.KeyID,
		ArtifactKey: arg.ArtifactKey,
		ContentHash: arg.ContentHash,
		Status:      arg.Status,
		Verdict:     arg.Verdict,
		Message:     arg.Message,
		Detail:      arg.Detail,
		ImageDigest: arg.ImageDigest,
		StartedAt:   arg.StartedAt,
		FinishedAt:  arg.FinishedAt,
		Source:      arg.Source,
		Late:        arg.Late,
	})
}

func (tx *storeTx) ConsumeBonusQuota(ctx context.Context, userID int64, ref ProblemRef) (int, bool, error) {
	remaining, err := tx.store.ConsumeBonusQuota(ctx, sqlc.ConsumeBonusQuotaParams{
		UserID:    userID,
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return int(remaining), true, nil
}

func (tx *storeTx) CreateEvaluationJob(ctx context.Context, submissionID uuid.UUID) (sqlc.EvaluationJobs, error) {
	return tx.store.CreateEvaluationJob(ctx, submissionID)
}

func (tx *storeTx) Commit(ctx context.Context) error {
	return tx.tx.Commit(ctx)
}

func (tx *storeTx) Rollback(ctx context.Context) error {
	return tx.tx.Rollback(ctx)
}
