-- name: CreateOrganization :one
INSERT INTO organizations (id, name)
VALUES ($1, $2)
RETURNING *;

-- name: CreateProject :one
INSERT INTO projects (id, organization_id, name)
VALUES ($1, $2, $3)
RETURNING *;
