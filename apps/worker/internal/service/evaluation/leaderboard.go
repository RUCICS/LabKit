package evaluation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"labkit.local/packages/go/db/sqlc"
	"labkit.local/packages/go/manifest"
)

// refreshLeaderboard keeps each user's best submission, on-time and late ones
// apart so that late work never replaces an on-time result: a new
// result replaces the entry only when it is strictly better on the ranking
// metric, so trying something that turns out slower never costs a place.
// On a tie the earlier entry stays, so the entry's time is when that score
// was first reached; for a pass metric, when the user first passed.
func refreshLeaderboard(ctx context.Context, tx Tx, submission sqlc.Submissions, problem *manifest.Problem, scores map[string]float64) error {
	metric, err := rankingMetric(problem)
	if err != nil {
		return err
	}
	current, err := tx.GetLeaderboardMetricValue(ctx, sqlc.GetLeaderboardMetricValueParams{
		UserID:    submission.UserID,
		LabID:     submission.LabID,
		ProblemID: submission.ProblemID,
		MetricID:  metric.ID,
		Late:      submission.Late,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// No entry yet: the first scored submission goes on the board.
	case err != nil:
		return err
	default:
		// Scores are stored as float32; compare in the same precision.
		if !better(metric.Sort, float32(scores[metric.ID]), current) {
			return nil
		}
	}
	_, err = tx.UpsertLeaderboardEntry(ctx, sqlc.UpsertLeaderboardEntryParams{
		UserID:       submission.UserID,
		LabID:        submission.LabID,
		ProblemID:    submission.ProblemID,
		SubmissionID: submission.ID,
		Late:         submission.Late,
	})
	return err
}

func rankingMetric(problem *manifest.Problem) (manifest.MetricSection, error) {
	for _, metric := range problem.Metrics {
		if metric.ID == problem.Board.RankBy {
			return metric, nil
		}
	}
	return manifest.MetricSection{}, fmt.Errorf("problem %q ranks by unknown metric %q", problem.ID, problem.Board.RankBy)
}

func better(sort manifest.MetricSort, next, current float32) bool {
	if sort == manifest.MetricSortAsc {
		return next < current
	}
	return next > current
}
