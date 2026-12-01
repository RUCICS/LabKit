package leaderboard

import (
	"context"
	"time"

	submissionsvc "labkit.local/apps/api/internal/service/submissions"
	dbpkg "labkit.local/packages/go/db"
	"labkit.local/packages/go/db/sqlc"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type repo struct {
	*dbpkg.Store
}

func NewRepository(pool *pgxpool.Pool) Repository {
	return &repo{Store: dbpkg.New(pool)}
}

func (r *repo) CountSubmissionQuotaUsage(ctx context.Context, userID int64, ref submissionsvc.ProblemRef, start, end time.Time) (int64, error) {
	return r.Store.CountSubmissionQuotaUsage(ctx, sqlc.CountSubmissionQuotaUsageParams{
		UserID:      userID,
		LabID:       ref.LabID,
		ProblemID:   ref.ProblemID,
		CreatedAt:   pgtype.Timestamptz{Time: start, Valid: true},
		CreatedAt_2: pgtype.Timestamptz{Time: end, Valid: true},
	})
}
