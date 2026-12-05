-- name: StartAttempt :execrows
INSERT INTO step_attempts (workspace_id, run_id, node_id, attempt, lease_token, redrive, started_at)
SELECT j.workspace_id, j.run_id, j.node_id, j.attempt, j.lease_token, j.redrive, sqlc.arg(started_at)::timestamptz
FROM jobs j
WHERE j.id = sqlc.arg(id) AND j.workspace_id = sqlc.arg(workspace_id) AND j.lease_token = sqlc.arg(lease_token)
  AND j.status = 'running' AND j.node_id IS NOT NULL
FOR SHARE;

-- name: FinishAttempt :exec
UPDATE step_attempts
SET finished_at = sqlc.arg(finished_at)::timestamptz, outcome = sqlc.arg(outcome)::text, error = sqlc.narg(error)::text
WHERE workspace_id = sqlc.arg(workspace_id) AND run_id = sqlc.arg(run_id) AND node_id = sqlc.arg(node_id)
  AND lease_token = sqlc.arg(lease_token) AND finished_at IS NULL;

-- name: CloseUncertainAttempts :exec
UPDATE step_attempts a
SET finished_at = sqlc.arg(now)::timestamptz, outcome = 'uncertain'
FROM jobs j
WHERE (j.id, j.workspace_id) IN (SELECT unnest(sqlc.arg(job_ids)::uuid[]), unnest(sqlc.arg(workspace_ids)::text[]))
  AND a.workspace_id = j.workspace_id AND a.run_id = j.run_id AND a.node_id = j.node_id
  AND a.lease_token < j.lease_token AND a.finished_at IS NULL;

-- name: SummarizeAttempts :many
SELECT j.id,
       count(*) FILTER (WHERE a.outcome <> 'uncertain')::integer AS finished,
       count(*) FILTER (WHERE a.outcome = 'uncertain')::integer AS uncertain
FROM jobs j
JOIN step_attempts a ON a.workspace_id = j.workspace_id AND a.run_id = j.run_id AND a.node_id = j.node_id
                     AND a.redrive = j.redrive
WHERE (j.id, j.workspace_id) IN (SELECT unnest(sqlc.arg(job_ids)::uuid[]), unnest(sqlc.arg(workspace_ids)::text[]))
GROUP BY j.id;
