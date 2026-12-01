-- name: CreateBrowserSession :exec
INSERT INTO browser_sessions (token_hash, user_id, key_id, student_id, source, expires_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: GetActiveBrowserSession :one
-- A device session dies with its key: revoking a device must also sign out
-- the browser that was paired through it.
SELECT s.user_id, s.key_id, s.student_id, s.source
FROM browser_sessions s
LEFT JOIN user_keys k ON k.id = s.key_id
WHERE s.token_hash = $1
  AND s.expires_at > NOW()
  AND (s.key_id IS NULL OR k.revoked_at IS NULL);

-- name: DeleteExpiredBrowserSessions :exec
DELETE FROM browser_sessions
WHERE expires_at <= NOW();
