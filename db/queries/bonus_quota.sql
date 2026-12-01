-- name: GetBonusQuota :one
SELECT remaining
FROM user_problem_bonus_quota
WHERE user_id = $1 AND lab_id = $2 AND problem_id = $3;

-- name: ConsumeBonusQuota :one
UPDATE user_problem_bonus_quota
SET remaining = remaining - 1,
    updated_at = NOW()
WHERE user_id = $1
  AND lab_id = $2
  AND problem_id = $3
  AND remaining > 0
RETURNING remaining;

-- name: AdjustBonusQuotaForProblem :execrows
INSERT INTO user_problem_bonus_quota (user_id, lab_id, problem_id, remaining, updated_at)
SELECT s.user_id, sqlc.arg(lab_id)::text, sqlc.arg(problem_id)::text, GREATEST(0, sqlc.arg(delta)::int), NOW()
FROM (
    SELECT DISTINCT user_id
    FROM submissions
    WHERE lab_id = sqlc.arg(lab_id)::text AND problem_id = sqlc.arg(problem_id)::text
) AS s
ON CONFLICT (user_id, lab_id, problem_id)
DO UPDATE SET
    remaining = GREATEST(0, user_problem_bonus_quota.remaining + sqlc.arg(delta)::int),
    updated_at = NOW();

-- name: ResetBonusQuotaForProblem :execrows
UPDATE user_problem_bonus_quota
SET remaining = 0,
    updated_at = NOW()
WHERE lab_id = $1
  AND problem_id = $2
  AND remaining > 0;

-- name: RefundBonusSubmission :execrows
WITH flipped AS (
    UPDATE submissions
    SET quota_state = 'free'
    WHERE id = $1 AND quota_state = 'bonus'
    RETURNING user_id, lab_id, problem_id
)
UPDATE user_problem_bonus_quota upbq
SET remaining = remaining + 1,
    updated_at = NOW()
FROM flipped
WHERE upbq.user_id = flipped.user_id
  AND upbq.lab_id = flipped.lab_id
  AND upbq.problem_id = flipped.problem_id;

-- name: CountProblemParticipants :one
SELECT COUNT(DISTINCT user_id)
FROM submissions
WHERE lab_id = $1 AND problem_id = $2;
