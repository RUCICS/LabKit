BEGIN;

-- The old schema cannot tell late work from on-time work, so going back
-- would silently count late submissions as on time.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM submissions WHERE late) THEN
        RAISE EXCEPTION 'cannot roll back: late submissions exist';
    END IF;
END
$$;

ALTER TABLE leaderboard
    DROP CONSTRAINT leaderboard_pkey,
    DROP COLUMN late,
    ADD CONSTRAINT leaderboard_pkey PRIMARY KEY (user_id, lab_id, problem_id);
ALTER TABLE submissions
    DROP COLUMN late,
    DROP COLUMN submitted_at;

-- The old manifest decoder rejects unknown keys.
UPDATE labs SET manifest = manifest #- '{schedule,late_close}';
UPDATE problems SET manifest = manifest #- '{schedule,late_close}';

COMMIT;
