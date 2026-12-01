BEGIN;

-- A lab becomes a container of problems. Every existing lab X turns into
-- lab X with a single problem (X, X); rows that pointed at lab X now point at
-- problem (X, X). Manifests move from Go's default PascalCase JSON to the
-- snake_case keys of the manifest package's json tags.

-- Final grades now belong to labs, which must exist.
DO $$
DECLARE
    orphans TEXT;
BEGIN
    SELECT string_agg(DISTINCT fg.lab_id, ', ' ORDER BY fg.lab_id)
    INTO orphans
    FROM final_grades fg
    WHERE NOT EXISTS (SELECT 1 FROM labs l WHERE l.id = fg.lab_id);
    IF orphans IS NOT NULL THEN
        RAISE EXCEPTION 'final_grades reference unknown labs: %', orphans;
    END IF;
END
$$;

-- Old labs become problems. Foreign keys into the old table are dropped
-- here and recreated against the composite key below.
ALTER TABLE lab_profiles DROP CONSTRAINT lab_profiles_lab_id_fkey;
ALTER TABLE submissions DROP CONSTRAINT submissions_lab_id_fkey;
ALTER TABLE leaderboard DROP CONSTRAINT leaderboard_lab_id_fkey;
ALTER TABLE user_lab_bonus_quota DROP CONSTRAINT user_lab_bonus_quota_lab_id_fkey;

ALTER TABLE labs RENAME TO problems;
ALTER TABLE problems RENAME CONSTRAINT labs_pkey TO problems_pkey;

CREATE TABLE labs (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    manifest JSONB NOT NULL,
    manifest_updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO labs (id, name, manifest, manifest_updated_at, created_at)
SELECT
    p.id,
    p.name,
    jsonb_build_object(
        'lab', jsonb_build_object(
            'id', p.id,
            'name', p.name,
            'description', ''
        ),
        'schedule', jsonb_build_object(
            'visible', p.manifest->'Schedule'->'Visible',
            'open', p.manifest->'Schedule'->'Open',
            'close', p.manifest->'Schedule'->'Close'
        )
    ),
    p.manifest_updated_at,
    p.created_at
FROM problems p;

-- position keeps the authored [[problem]] order, which the web shows as
-- P1, P2, ...
ALTER TABLE problems
    ADD COLUMN lab_id TEXT,
    ADD COLUMN position INTEGER NOT NULL DEFAULT 0;

UPDATE problems p
SET lab_id = p.id,
    manifest = jsonb_build_object(
        'id', p.id,
        'name', p.name,
        'description', '',
        'submit', jsonb_build_object(
            'files', COALESCE(p.manifest->'Submit'->'Files', '[]'::jsonb),
            'max_size', p.manifest->'Submit'->'MaxSize'
        ),
        'eval', jsonb_build_object(
            'image', p.manifest->'Eval'->'Image',
            'timeout', p.manifest->'Eval'->'Timeout'
        ),
        'quota', jsonb_build_object(
            'daily', p.manifest->'Quota'->'Daily',
            'free', COALESCE(NULLIF(p.manifest->'Quota'->'Free', 'null'::jsonb), '[]'::jsonb)
        ),
        'metrics', COALESCE(
            (
                SELECT jsonb_agg(
                    jsonb_build_object(
                        'id', m.value->'ID',
                        'name', m.value->'Name',
                        'sort', m.value->'Sort',
                        'unit', m.value->'Unit'
                    )
                    ORDER BY m.ordinality
                )
                FROM jsonb_array_elements(
                    COALESCE(NULLIF(p.manifest->'Metrics', 'null'::jsonb), '[]'::jsonb)
                ) WITH ORDINALITY AS m(value, ordinality)
            ),
            '[]'::jsonb
        ),
        'board', jsonb_build_object(
            'rank_by', p.manifest->'Board'->'RankBy',
            'pick', p.manifest->'Board'->'Pick',
            'rank_all', p.manifest->'Board'->'RankAll'
        ),
        'schedule', '{}'::jsonb
    );

ALTER TABLE problems
    ALTER COLUMN lab_id SET NOT NULL,
    ALTER COLUMN position DROP DEFAULT,
    DROP CONSTRAINT problems_pkey,
    ADD CONSTRAINT problems_pkey PRIMARY KEY (lab_id, id),
    ADD CONSTRAINT problems_lab_id_fkey FOREIGN KEY (lab_id) REFERENCES labs(id),
    ADD CONSTRAINT problems_lab_id_position_key UNIQUE (lab_id, position) DEFERRABLE INITIALLY DEFERRED;

-- submissions
ALTER TABLE submissions ADD COLUMN problem_id TEXT;
UPDATE submissions SET problem_id = lab_id;
ALTER TABLE submissions
    ALTER COLUMN problem_id SET NOT NULL,
    ADD CONSTRAINT submissions_problem_fkey
        FOREIGN KEY (lab_id, problem_id) REFERENCES problems(lab_id, id);

DROP INDEX idx_submissions_lab_user_created_at;
DROP INDEX idx_submissions_lab_status_created_at;
CREATE INDEX idx_submissions_problem_user_created_at
    ON submissions (lab_id, problem_id, user_id, created_at DESC);
CREATE INDEX idx_submissions_problem_status_created_at
    ON submissions (lab_id, problem_id, status, created_at DESC);

-- leaderboard
ALTER TABLE leaderboard ADD COLUMN problem_id TEXT;
UPDATE leaderboard SET problem_id = lab_id;
ALTER TABLE leaderboard
    ALTER COLUMN problem_id SET NOT NULL,
    DROP CONSTRAINT leaderboard_pkey,
    ADD CONSTRAINT leaderboard_pkey PRIMARY KEY (user_id, lab_id, problem_id),
    ADD CONSTRAINT leaderboard_problem_fkey
        FOREIGN KEY (lab_id, problem_id) REFERENCES problems(lab_id, id);

DROP INDEX idx_leaderboard_lab_updated_at;
CREATE INDEX idx_leaderboard_problem_updated_at
    ON leaderboard (lab_id, problem_id, updated_at DESC);

-- Per-lab nicknames were replaced by users.nickname in 0008; only the
-- chosen track remains, and it is per problem.
ALTER TABLE lab_profiles RENAME TO problem_profiles;
ALTER TABLE problem_profiles RENAME CONSTRAINT lab_profiles_pkey TO problem_profiles_pkey;
ALTER TABLE problem_profiles RENAME CONSTRAINT lab_profiles_user_id_fkey TO problem_profiles_user_id_fkey;
ALTER TABLE problem_profiles ADD COLUMN problem_id TEXT;
UPDATE problem_profiles SET problem_id = lab_id;
ALTER TABLE problem_profiles
    DROP COLUMN nickname,
    ALTER COLUMN problem_id SET NOT NULL,
    DROP CONSTRAINT problem_profiles_pkey,
    ADD CONSTRAINT problem_profiles_pkey PRIMARY KEY (user_id, lab_id, problem_id),
    ADD CONSTRAINT problem_profiles_problem_fkey
        FOREIGN KEY (lab_id, problem_id) REFERENCES problems(lab_id, id);

-- Bonus quota is spent per problem, like the daily quota.
ALTER TABLE user_lab_bonus_quota RENAME TO user_problem_bonus_quota;
ALTER TABLE user_problem_bonus_quota RENAME CONSTRAINT user_lab_bonus_quota_pkey TO user_problem_bonus_quota_pkey;
ALTER TABLE user_problem_bonus_quota RENAME CONSTRAINT user_lab_bonus_quota_user_id_fkey TO user_problem_bonus_quota_user_id_fkey;
ALTER TABLE user_problem_bonus_quota RENAME CONSTRAINT user_lab_bonus_quota_remaining_check TO user_problem_bonus_quota_remaining_check;
ALTER TABLE user_problem_bonus_quota ADD COLUMN problem_id TEXT;
UPDATE user_problem_bonus_quota SET problem_id = lab_id;
ALTER TABLE user_problem_bonus_quota
    ALTER COLUMN problem_id SET NOT NULL,
    DROP CONSTRAINT user_problem_bonus_quota_pkey,
    ADD CONSTRAINT user_problem_bonus_quota_pkey PRIMARY KEY (user_id, lab_id, problem_id),
    ADD CONSTRAINT user_problem_bonus_quota_problem_fkey
        FOREIGN KEY (lab_id, problem_id) REFERENCES problems(lab_id, id);

ALTER TABLE final_grades
    ADD CONSTRAINT final_grades_lab_id_fkey FOREIGN KEY (lab_id) REFERENCES labs(id);

COMMIT;
