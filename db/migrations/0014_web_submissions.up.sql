BEGIN;

-- key_id now records the CLI key that signed a submission; submissions made
-- from a browser session have no signing key.
ALTER TABLE submissions
    ALTER COLUMN key_id DROP NOT NULL,
    ADD COLUMN source TEXT NOT NULL DEFAULT 'cli'
        CHECK (source IN ('cli', 'web')),
    ADD CONSTRAINT submissions_source_key_check
        CHECK ((source = 'cli') = (key_id IS NOT NULL));

COMMIT;
