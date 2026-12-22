BEGIN;

-- Whether a submission arrived after the deadline, decided at intake. It is
-- stored rather than derived from the schedule, which can be edited later.
ALTER TABLE submissions ADD COLUMN late BOOLEAN NOT NULL DEFAULT FALSE;

-- When the student handed the work in. created_at is when the row was made,
-- which for a re-evaluation is much later.
ALTER TABLE submissions ADD COLUMN submitted_at TIMESTAMPTZ;
UPDATE submissions SET submitted_at = created_at;
ALTER TABLE submissions
    ALTER COLUMN submitted_at SET NOT NULL,
    ALTER COLUMN submitted_at SET DEFAULT NOW();

-- Each user keeps an on-time entry and a late one side by side, so a late
-- result never replaces an on-time result.
ALTER TABLE leaderboard ADD COLUMN late BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE leaderboard
    DROP CONSTRAINT leaderboard_pkey,
    ADD CONSTRAINT leaderboard_pkey PRIMARY KEY (user_id, lab_id, problem_id, late);

COMMIT;
