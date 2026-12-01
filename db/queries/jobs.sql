-- name: CreateEvaluationJob :one
INSERT INTO evaluation_jobs (submission_id)
VALUES ($1)
RETURNING *;

-- name: GetNextQueuedEvaluationJob :one
SELECT *
FROM evaluation_jobs
WHERE status = 'queued' AND available_at <= NOW()
ORDER BY created_at
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: MarkEvaluationJobRunning :exec
UPDATE evaluation_jobs
SET status = 'running',
    attempts = attempts + 1,
    worker_id = $2,
    started_at = NOW(),
    progress = NULL,
    updated_at = NOW()
WHERE id = $1;

-- name: MarkEvaluationJobDone :execrows
UPDATE evaluation_jobs
SET status = $2,
    last_error = $4,
    finished_at = NOW(),
    updated_at = NOW()
WHERE id = $1
  AND status = 'running'
  AND worker_id = $3;

-- name: RequeueEvaluationJob :execrows
UPDATE evaluation_jobs
SET status = 'queued',
    available_at = $3,
    worker_id = NULL,
    started_at = NULL,
    finished_at = NULL,
    last_error = $4,
    progress = NULL,
    updated_at = NOW()
WHERE id = $1
  AND status = 'running'
  AND worker_id = $2;

-- name: UpdateEvaluationJobProgress :execrows
UPDATE evaluation_jobs
SET progress = $3
WHERE id = $1
  AND status = 'running'
  AND worker_id = $2;

-- name: ReclaimWorkerEvaluationJobs :many
-- Requeue the jobs a worker held when it stopped: those claimed under its
-- id or one of its slots' ids ("<id>/<n>"). The claim still counts as an
-- attempt, so a job that stops the worker every time it runs ends after
-- the attempts run out instead of stopping it forever.
WITH reclaimed AS (
    UPDATE evaluation_jobs
    SET status = 'queued',
        worker_id = NULL,
        started_at = NULL,
        progress = NULL,
        updated_at = NOW()
    WHERE status = 'running'
      AND (worker_id = sqlc.arg(worker_id)::text OR starts_with(worker_id, sqlc.arg(worker_id)::text || '/'))
    RETURNING submission_id
)
UPDATE submissions
SET status = 'queued',
    started_at = NULL
FROM reclaimed
WHERE submissions.id = reclaimed.submission_id
RETURNING submissions.id;

-- name: ListRecentEvaluationJobsByProblem :many
SELECT
    ej.id,
    ej.submission_id,
    s.user_id,
    s.lab_id,
    s.problem_id,
    ej.status,
    ej.attempts,
    ej.available_at,
    ej.worker_id,
    ej.last_error,
    ej.started_at,
    ej.finished_at,
    ej.created_at,
    ej.updated_at
FROM evaluation_jobs ej
JOIN submissions s ON s.id = ej.submission_id
WHERE s.lab_id = $1 AND s.problem_id = $2
ORDER BY ej.updated_at DESC, ej.created_at DESC
LIMIT $3;
