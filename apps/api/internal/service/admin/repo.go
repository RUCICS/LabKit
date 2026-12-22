package admin

import (
	"context"
	"time"

	"labkit.local/apps/api/internal/service/submissions"
	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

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

func (r *repo) GetSubmission(ctx context.Context, id uuid.UUID) (sqlc.Submissions, error) {
	return r.store.GetSubmission(ctx, id)
}

func (r *repo) GetUserByID(ctx context.Context, id int64) (sqlc.Users, error) {
	return r.store.GetUserByID(ctx, id)
}

func (r *repo) ListLeaderboardByProblem(ctx context.Context, ref submissions.ProblemRef) ([]sqlc.Leaderboard, error) {
	return r.store.ListLeaderboardByProblem(ctx, sqlc.ListLeaderboardByProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
}

func (r *repo) ListProblemProfilesByProblem(ctx context.Context, ref submissions.ProblemRef) ([]sqlc.ProblemProfiles, error) {
	return r.store.ListProblemProfilesByProblem(ctx, sqlc.ListProblemProfilesByProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
}

func (r *repo) ListScoresByProblem(ctx context.Context, ref submissions.ProblemRef) ([]sqlc.Scores, error) {
	return r.store.ListScoresByProblem(ctx, sqlc.ListScoresByProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
}

func (r *repo) ListSubmittedAtByProblem(ctx context.Context, ref submissions.ProblemRef) ([]sqlc.ListSubmittedAtByProblemRow, error) {
	return r.store.ListSubmittedAtByProblem(ctx, sqlc.ListSubmittedAtByProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
}

func (r *repo) ListRecentEvaluationJobsByProblem(ctx context.Context, ref submissions.ProblemRef, limit int32) ([]sqlc.ListRecentEvaluationJobsByProblemRow, error) {
	return r.store.ListRecentEvaluationJobsByProblem(ctx, sqlc.ListRecentEvaluationJobsByProblemParams{
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
		Limit:     limit,
	})
}

func (r *repo) AdminResetProblemQuotaToday(ctx context.Context, ref submissions.ProblemRef, windowStart time.Time) (int64, error) {
	return r.store.AdminResetProblemQuotaToday(ctx, sqlc.AdminResetProblemQuotaTodayParams{
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
		CreatedAt: pgtype.Timestamptz{Time: windowStart, Valid: true},
	})
}

func (r *repo) CountProblemParticipants(ctx context.Context, ref submissions.ProblemRef) (int64, error) {
	return r.store.CountProblemParticipants(ctx, sqlc.CountProblemParticipantsParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
}

func (r *repo) AdjustBonusQuotaForProblem(ctx context.Context, ref submissions.ProblemRef, delta int) (int64, error) {
	return r.store.AdjustBonusQuotaForProblem(ctx, sqlc.AdjustBonusQuotaForProblemParams{
		LabID:     ref.LabID,
		ProblemID: ref.ProblemID,
		Delta:     int32(delta),
	})
}

func (r *repo) ResetBonusQuotaForProblem(ctx context.Context, ref submissions.ProblemRef) (int64, error) {
	return r.store.ResetBonusQuotaForProblem(ctx, sqlc.ResetBonusQuotaForProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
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

func (tx *storeTx) ListLeaderboardByProblem(ctx context.Context, ref submissions.ProblemRef) ([]sqlc.Leaderboard, error) {
	return tx.store.ListLeaderboardByProblem(ctx, sqlc.ListLeaderboardByProblemParams{LabID: ref.LabID, ProblemID: ref.ProblemID})
}

func (tx *storeTx) CreateFreeSubmission(ctx context.Context, arg sqlc.CreateFreeSubmissionParams) (sqlc.Submissions, error) {
	return tx.store.CreateFreeSubmission(ctx, arg)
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
