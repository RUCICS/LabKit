BEGIN;

CREATE TABLE browser_sessions (
    token_hash TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id),
    key_id BIGINT REFERENCES user_keys(id) ON DELETE CASCADE,
    student_id TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL CHECK (source IN ('device', 'web')),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((source = 'web') = (key_id IS NULL))
);

CREATE INDEX idx_browser_sessions_expires_at
    ON browser_sessions (expires_at);

COMMIT;
