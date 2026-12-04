-- name: InsertVersion :one
INSERT INTO versions (workspace_id, graph)
VALUES ($1, $2)
RETURNING id, workspace_id, graph, created_at;

-- name: GetVersion :one
SELECT id, workspace_id, graph, created_at
FROM versions
WHERE workspace_id = $1 AND id = $2;
