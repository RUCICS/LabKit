-- name: ListPendingEvaluationJobs :many
-- Every job not yet finished, in the order the worker takes them.
SELECT
    j.submission_id,
    s.lab_id,
    s.problem_id,
    j.status,
    j.attempts,
    j.started_at,
    j.progress,
    j.created_at
FROM evaluation_jobs j
JOIN submissions s ON s.id = j.submission_id
WHERE j.status IN ('queued', 'running')
ORDER BY j.created_at;

-- name: ListTypicalEvaluationSeconds :many
-- The median duration of each problem's last 20 scored evaluations, not
-- counting the wait for the exclusive section (that depends on the queue),
-- and the median time they held the section. Other verdicts end early (a
-- build failure takes a second) and would understate how long an
-- evaluation takes.
SELECT
    lab_id,
    problem_id,
    percentile_cont(0.5) WITHIN GROUP (ORDER BY seconds)::float8 AS median_seconds,
    percentile_cont(0.5) WITHIN GROUP (ORDER BY exclusive_seconds)::float8 AS median_exclusive_seconds,
    count(*) AS samples
FROM (
    SELECT
        s.lab_id,
        s.problem_id,
        EXTRACT(EPOCH FROM j.finished_at - j.started_at)::float8
            - COALESCE((j.progress ->> 'exclusive_wait_seconds')::float8, 0) AS seconds,
        COALESCE((j.progress ->> 'exclusive_seconds')::float8, 0) AS exclusive_seconds,
        row_number() OVER (PARTITION BY s.lab_id, s.problem_id ORDER BY j.finished_at DESC) AS recency
    FROM evaluation_jobs j
    JOIN submissions s ON s.id = j.submission_id
    WHERE j.status = 'done'
      AND s.verdict = 'scored'
      AND j.started_at IS NOT NULL
      AND j.finished_at IS NOT NULL
) recent
WHERE recency <= 20
GROUP BY lab_id, problem_id;
