BEGIN;

-- Fails while web submissions exist: they have no key to restore.
ALTER TABLE submissions
    DROP CONSTRAINT IF EXISTS submissions_source_key_check,
    DROP COLUMN IF EXISTS source,
    ALTER COLUMN key_id SET NOT NULL;

COMMIT;
