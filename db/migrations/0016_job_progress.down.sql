BEGIN;

ALTER TABLE evaluation_jobs DROP COLUMN progress;

COMMIT;
