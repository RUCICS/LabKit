-- name: UpsertLeaderboardEntry :one
INSERT INTO leaderboard (user_id, lab_id, problem_id, submission_id, late, updated_at)
VALUES ($1, $2, $3, $4, $5, NOW())
ON CONFLICT (user_id, lab_id, problem_id, late)
DO UPDATE SET submission_id = EXCLUDED.submission_id,
              updated_at = NOW()
RETURNING *;

-- name: ListLeaderboardByProblem :many
-- Every entry, on time and late.
SELECT *
FROM leaderboard
WHERE lab_id = $1 AND problem_id = $2
ORDER BY updated_at DESC;

-- name: ListLeaderboardByProblemAndMetricAsc :many
SELECT
    lb.user_id,
    u.nickname,
    lb.lab_id,
    lb.problem_id,
    lb.submission_id,
    lb.updated_at,
    s.metric_id,
    s.value
FROM leaderboard lb
JOIN users u ON u.id = lb.user_id
JOIN scores s ON s.submission_id = lb.submission_id
WHERE lb.lab_id = $1 AND lb.problem_id = $2 AND s.metric_id = $3 AND NOT lb.late
ORDER BY s.value ASC, lb.updated_at ASC;

-- name: ListLeaderboardByProblemAndMetricDesc :many
SELECT
    lb.user_id,
    u.nickname,
    lb.lab_id,
    lb.problem_id,
    lb.submission_id,
    lb.updated_at,
    s.metric_id,
    s.value
FROM leaderboard lb
JOIN users u ON u.id = lb.user_id
JOIN scores s ON s.submission_id = lb.submission_id
WHERE lb.lab_id = $1 AND lb.problem_id = $2 AND s.metric_id = $3 AND NOT lb.late
ORDER BY s.value DESC, lb.updated_at ASC;

-- name: GetLeaderboardMetricValue :one
-- The value of one metric on a user's current on-time or late entry.
SELECT s.value
FROM leaderboard lb
JOIN scores s ON s.submission_id = lb.submission_id
WHERE lb.user_id = $1 AND lb.lab_id = $2 AND lb.problem_id = $3 AND s.metric_id = $4 AND lb.late = $5;

-- name: ListScoresByProblem :many
SELECT
    s.submission_id,
    s.metric_id,
    s.value
FROM leaderboard lb
JOIN scores s ON s.submission_id = lb.submission_id
WHERE lb.lab_id = $1 AND lb.problem_id = $2
ORDER BY s.submission_id, s.metric_id;

-- name: ListLateScoresByUserProblem :many
-- The scores of a user's best late submission.
SELECT
    s.submission_id,
    s.metric_id,
    s.value
FROM leaderboard lb
JOIN scores s ON s.submission_id = lb.submission_id
WHERE lb.user_id = $1 AND lb.lab_id = $2 AND lb.problem_id = $3 AND lb.late
ORDER BY s.metric_id;

-- name: ListSubmittedAtByProblem :many
-- When each leaderboard entry's submission was handed in.
SELECT s.id, s.submitted_at
FROM leaderboard lb
JOIN submissions s ON s.id = lb.submission_id
WHERE lb.lab_id = $1 AND lb.problem_id = $2;
