-- name: InsertRun :one
INSERT INTO runs (workspace_id, workflow_version_id, status, trigger_event)
VALUES ($1, $2, 'pending', $3)
RETURNING id;

-- name: GetRun :one
SELECT id, workspace_id, workflow_version_id, status, current_node, failure, trigger_event, created_at, started_at, finished_at
FROM runs
WHERE workspace_id = $1 AND id = $2;

-- name: UpdateRun :execrows
UPDATE runs
SET status = $3, current_node = $4, failure = $5, started_at = $6, finished_at = $7
WHERE workspace_id = $1 AND id = $2;

-- name: ReopenRun :execrows
UPDATE runs
SET status = sqlc.arg(status), current_node = sqlc.narg(current_node), failure = sqlc.narg(failure), finished_at = sqlc.narg(finished_at)
WHERE workspace_id = sqlc.arg(workspace_id) AND id = sqlc.arg(id) AND status = 'failed';

-- name: ListSteps :many
SELECT s.node_id, s.status, s.branch, s.output, s.error, s.started_at, s.finished_at
FROM step_executions s
WHERE s.workspace_id = $1 AND s.run_id = $2
  AND s.redrive = coalesce((SELECT max(j.redrive) FROM jobs j
                            WHERE j.workspace_id = s.workspace_id AND j.run_id = s.run_id AND j.node_id = s.node_id), 0);

-- name: InsertStep :exec
INSERT INTO step_executions (workspace_id, run_id, node_id, redrive, status, branch, output, error, started_at, finished_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);
