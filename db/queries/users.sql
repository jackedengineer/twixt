-- name: UpsertUser :one
-- Returns the user with this email, creating them if needed. The no-op
-- update makes RETURNING yield the existing row.
INSERT INTO users (id, email, name) VALUES ($1, $2, $3)
ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
RETURNING *;

-- name: AddOrganizationMember :exec
INSERT INTO organization_members (organization_id, user_id) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: CreateSession :exec
INSERT INTO sessions (id, token_hash, user_id, expires_at) VALUES ($1, $2, $3, $4);

-- name: GetSessionByHash :one
SELECT s.id, s.expires_at, u.id AS user_id, u.email, u.name
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = $1 AND s.expires_at > now();

-- name: DeleteSessionByHash :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteExpiredSessions :execrows
-- A batch at a time, as DeleteExpiredIdempotencyKeys.
DELETE FROM sessions
WHERE id IN (
    SELECT s.id FROM sessions s
    WHERE s.expires_at <= now()
    ORDER BY s.expires_at
    LIMIT @batch
    FOR UPDATE SKIP LOCKED);

-- name: ListProjectsForUser :many
SELECT p.* FROM projects p
JOIN organization_members m ON m.organization_id = p.organization_id
WHERE m.user_id = $1
ORDER BY p.created_at, p.id;

-- name: GetProjectForUser :one
-- The membership join is the access check: a project the user cannot reach
-- is indistinguishable from one that does not exist.
SELECT p.* FROM projects p
JOIN organization_members m ON m.organization_id = p.organization_id
WHERE p.id = $1 AND m.user_id = $2;

-- name: RenameProjectForUser :one
-- Scoped by membership in the same statement, as above.
UPDATE projects p SET name = @name
FROM organization_members m
WHERE p.id = @id AND m.organization_id = p.organization_id AND m.user_id = @user_id
RETURNING p.*;

-- name: GetUserByIdentity :one
SELECT u.* FROM users u
JOIN user_identities i ON i.user_id = u.id
WHERE i.provider = $1 AND i.subject = $2;

-- name: AddUserIdentity :exec
INSERT INTO user_identities (provider, subject, user_id) VALUES ($1, $2, $3);

-- name: SetUserNameIfEmpty :exec
UPDATE users SET name = $2 WHERE id = $1 AND name = '';
