BEGIN;

-- What a running evaluation has reported over the control channel (see
-- packages/go/evaluator/control.go). NULL until the evaluator reports
-- anything, and again whenever the job goes back to the queue.
ALTER TABLE evaluation_jobs ADD COLUMN progress JSONB;

COMMIT;
