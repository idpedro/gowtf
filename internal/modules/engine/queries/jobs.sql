-- name: EnqueueJob :exec
INSERT INTO jobs (workspace_id, run_id, node_id)
VALUES ($1, $2, $3);

-- name: ClaimJobs :many
WITH next AS (
    SELECT id
    FROM jobs
    WHERE (status = 'pending' AND run_at <= now())
       OR (status = 'running' AND locked_until < now())
    ORDER BY run_at
    LIMIT sqlc.arg(max_jobs)
    FOR UPDATE SKIP LOCKED
)
UPDATE jobs j
SET status       = 'running',
    locked_until = now() + sqlc.arg(lease_ms)::bigint * interval '1 millisecond',
    lease_token  = j.lease_token + 1
FROM next
WHERE j.id = next.id
RETURNING j.id, j.workspace_id, j.run_id, j.node_id, j.lease_token;

-- name: FinishJob :execrows
UPDATE jobs
SET status = 'done', locked_until = NULL
WHERE id = $1 AND lease_token = $2 AND status = 'running';

-- name: ExtendLease :execrows
UPDATE jobs
SET locked_until = now() + sqlc.arg(lease_ms)::bigint * interval '1 millisecond'
WHERE id = sqlc.arg(id) AND lease_token = sqlc.arg(lease_token) AND status = 'running';

-- name: ReleaseJob :execrows
UPDATE jobs
SET status = 'pending', locked_until = NULL
WHERE id = $1 AND lease_token = $2 AND status = 'running';
