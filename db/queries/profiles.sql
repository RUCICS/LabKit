-- name: UpsertProblemProfileTrack :one
INSERT INTO problem_profiles (user_id, lab_id, problem_id, track)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, lab_id, problem_id)
DO UPDATE SET track = EXCLUDED.track
RETURNING *;

-- name: ListProblemProfilesByProblem :many
SELECT *
FROM problem_profiles
WHERE lab_id = $1 AND problem_id = $2
ORDER BY user_id;
