-- name: CreateLab :one
INSERT INTO labs (id, name, manifest, manifest_updated_at)
VALUES ($1, $2, $3, NOW())
RETURNING *;

-- name: GetLab :one
SELECT *
FROM labs
WHERE id = $1
LIMIT 1;

-- name: ListLabs :many
SELECT *
FROM labs
ORDER BY created_at DESC, id;

-- name: UpdateLab :exec
UPDATE labs
SET name = $2,
    manifest = $3,
    manifest_updated_at = NOW()
WHERE id = $1;

-- name: CreateProblem :one
INSERT INTO problems (lab_id, id, name, manifest, position, manifest_updated_at)
VALUES ($1, $2, $3, $4, $5, NOW())
RETURNING *;

-- name: GetProblem :one
SELECT *
FROM problems
WHERE lab_id = $1 AND id = $2
LIMIT 1;

-- name: ListProblemsByLab :many
SELECT *
FROM problems
WHERE lab_id = $1
ORDER BY position;

-- name: ListProblems :many
SELECT *
FROM problems
ORDER BY lab_id, position;

-- name: UpdateProblem :exec
UPDATE problems
SET name = $3,
    manifest = $4,
    position = $5,
    manifest_updated_at = NOW()
WHERE lab_id = $1 AND id = $2;

-- name: ProblemHasSubmissions :one
SELECT EXISTS (
    SELECT 1
    FROM submissions
    WHERE lab_id = $1 AND problem_id = $2
);

-- name: DeleteProblemProfiles :exec
DELETE FROM problem_profiles
WHERE lab_id = $1 AND problem_id = $2;

-- name: DeleteProblemBonusQuota :exec
DELETE FROM user_problem_bonus_quota
WHERE lab_id = $1 AND problem_id = $2;

-- name: DeleteProblem :exec
DELETE FROM problems
WHERE lab_id = $1 AND id = $2;
