BEGIN;

-- Only a database where every lab has exactly one problem can go back: the
-- old schema has no place for a second problem. Lab descriptions and
-- per-problem schedule overrides are dropped; per-lab nicknames come back as
-- the old default.
DO $$
DECLARE
    multi TEXT;
BEGIN
    SELECT string_agg(lab_id, ', ' ORDER BY lab_id)
    INTO multi
    FROM (SELECT lab_id FROM problems GROUP BY lab_id HAVING COUNT(*) > 1) AS m;
    IF multi IS NOT NULL THEN
        RAISE EXCEPTION 'cannot roll back: labs with more than one problem: %', multi;
    END IF;
END
$$;

ALTER TABLE final_grades DROP CONSTRAINT final_grades_lab_id_fkey;

ALTER TABLE user_problem_bonus_quota
    DROP CONSTRAINT user_problem_bonus_quota_problem_fkey,
    DROP CONSTRAINT user_problem_bonus_quota_pkey,
    DROP COLUMN problem_id,
    ADD CONSTRAINT user_lab_bonus_quota_pkey PRIMARY KEY (user_id, lab_id);
ALTER TABLE user_problem_bonus_quota RENAME CONSTRAINT user_problem_bonus_quota_user_id_fkey TO user_lab_bonus_quota_user_id_fkey;
ALTER TABLE user_problem_bonus_quota RENAME CONSTRAINT user_problem_bonus_quota_remaining_check TO user_lab_bonus_quota_remaining_check;
ALTER TABLE user_problem_bonus_quota RENAME TO user_lab_bonus_quota;

ALTER TABLE problem_profiles
    DROP CONSTRAINT problem_profiles_problem_fkey,
    DROP CONSTRAINT problem_profiles_pkey,
    DROP COLUMN problem_id,
    ADD COLUMN nickname TEXT NOT NULL DEFAULT '匿名',
    ADD CONSTRAINT lab_profiles_pkey PRIMARY KEY (user_id, lab_id);
ALTER TABLE problem_profiles RENAME CONSTRAINT problem_profiles_user_id_fkey TO lab_profiles_user_id_fkey;
ALTER TABLE problem_profiles RENAME TO lab_profiles;

DROP INDEX idx_leaderboard_problem_updated_at;
ALTER TABLE leaderboard
    DROP CONSTRAINT leaderboard_problem_fkey,
    DROP CONSTRAINT leaderboard_pkey,
    DROP COLUMN problem_id,
    ADD CONSTRAINT leaderboard_pkey PRIMARY KEY (user_id, lab_id);
CREATE INDEX idx_leaderboard_lab_updated_at
    ON leaderboard (lab_id, updated_at DESC);

DROP INDEX idx_submissions_problem_user_created_at;
DROP INDEX idx_submissions_problem_status_created_at;
ALTER TABLE submissions
    DROP CONSTRAINT submissions_problem_fkey,
    DROP COLUMN problem_id;
CREATE INDEX idx_submissions_lab_user_created_at
    ON submissions (lab_id, user_id, created_at DESC);
CREATE INDEX idx_submissions_lab_status_created_at
    ON submissions (lab_id, status, created_at DESC);

-- Rebuild one old-style lab per problem, keyed by the lab id.
CREATE TABLE old_labs (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    manifest JSONB NOT NULL,
    manifest_updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO old_labs (id, name, manifest, manifest_updated_at, created_at)
SELECT
    l.id,
    l.name,
    jsonb_build_object(
        'Lab', jsonb_build_object('ID', l.id, 'Name', l.name, 'Tags', '{}'::jsonb),
        'Submit', jsonb_build_object(
            'Files', p.manifest->'submit'->'files',
            'MaxSize', p.manifest->'submit'->'max_size'
        ),
        'Eval', jsonb_build_object(
            'Image', p.manifest->'eval'->'image',
            'Timeout', p.manifest->'eval'->'timeout'
        ),
        'Quota', jsonb_build_object(
            'Daily', p.manifest->'quota'->'daily',
            'Free', p.manifest->'quota'->'free'
        ),
        'Metrics', COALESCE(
            (
                SELECT jsonb_agg(
                    jsonb_build_object(
                        'ID', m.value->'id',
                        'Name', m.value->'name',
                        'Sort', m.value->'sort',
                        'Unit', m.value->'unit'
                    )
                    ORDER BY m.ordinality
                )
                FROM jsonb_array_elements(p.manifest->'metrics') WITH ORDINALITY AS m(value, ordinality)
            ),
            '[]'::jsonb
        ),
        'Board', jsonb_build_object(
            'RankBy', p.manifest->'board'->'rank_by',
            'Pick', p.manifest->'board'->'pick',
            'RankAll', p.manifest->'board'->'rank_all'
        ),
        'Schedule', jsonb_build_object(
            'Visible', l.manifest->'schedule'->'visible',
            'Open', COALESCE(p.manifest->'schedule'->'open', l.manifest->'schedule'->'open'),
            'Close', COALESCE(p.manifest->'schedule'->'close', l.manifest->'schedule'->'close')
        )
    ),
    GREATEST(l.manifest_updated_at, p.manifest_updated_at),
    l.created_at
FROM labs l
JOIN problems p ON p.lab_id = l.id;

-- Business rows keep their lab_id, which is the lab and so the old lab id.
DROP TABLE problems;
DROP TABLE labs;
ALTER TABLE old_labs RENAME TO labs;
ALTER TABLE labs RENAME CONSTRAINT old_labs_pkey TO labs_pkey;

ALTER TABLE lab_profiles
    ADD CONSTRAINT lab_profiles_lab_id_fkey FOREIGN KEY (lab_id) REFERENCES labs(id);
ALTER TABLE submissions
    ADD CONSTRAINT submissions_lab_id_fkey FOREIGN KEY (lab_id) REFERENCES labs(id);
ALTER TABLE leaderboard
    ADD CONSTRAINT leaderboard_lab_id_fkey FOREIGN KEY (lab_id) REFERENCES labs(id);
ALTER TABLE user_lab_bonus_quota
    ADD CONSTRAINT user_lab_bonus_quota_lab_id_fkey FOREIGN KEY (lab_id) REFERENCES labs(id);

COMMIT;
