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
RETURNING j.id, j.workspace_id, j.run_id, j.node_id, j.lease_token, j.attempt, j.released, j.redrive, j.redrive_token;

-- name: FinishJob :execrows
UPDATE jobs
SET status = 'done', locked_until = NULL
WHERE id = sqlc.arg(id) AND workspace_id = sqlc.arg(workspace_id) AND lease_token = sqlc.arg(lease_token) AND status = 'running';

-- name: ExtendLease :execrows
UPDATE jobs
SET locked_until = now() + sqlc.arg(lease_ms)::bigint * interval '1 millisecond'
WHERE id = sqlc.arg(id) AND workspace_id = sqlc.arg(workspace_id) AND lease_token = sqlc.arg(lease_token) AND status = 'running';

-- name: ReleaseJob :execrows
UPDATE jobs
SET status       = 'pending',
    locked_until = NULL,
    run_at       = greatest(run_at, now() + sqlc.arg(delay_ms)::bigint * interval '1 millisecond'),
    released     = released + 1
WHERE id = sqlc.arg(id) AND workspace_id = sqlc.arg(workspace_id) AND lease_token = sqlc.arg(lease_token) AND status = 'running';

-- name: RetryJob :execrows
UPDATE jobs
SET status       = 'pending',
    locked_until = NULL,
    run_at       = now() + sqlc.arg(delay_ms)::bigint * interval '1 millisecond',
    attempt      = attempt + 1,
    last_error   = sqlc.arg(last_error)::text
WHERE id = sqlc.arg(id) AND workspace_id = sqlc.arg(workspace_id) AND lease_token = sqlc.arg(lease_token) AND status = 'running';

-- name: BuryJob :execrows
UPDATE jobs
SET status = 'dead', locked_until = NULL, last_error = sqlc.arg(last_error)::text
WHERE id = sqlc.arg(id) AND workspace_id = sqlc.arg(workspace_id) AND lease_token = sqlc.arg(lease_token) AND status = 'running';

-- name: GetDeadJob :one
SELECT id, node_id
FROM jobs
WHERE workspace_id = sqlc.arg(workspace_id) AND run_id = sqlc.arg(run_id) AND status = 'dead';

-- name: RedriveJob :execrows
UPDATE jobs
SET status        = 'pending',
    run_at        = now(),
    locked_until  = NULL,
    attempt       = 1,
    released      = 0,
    last_error    = NULL,
    redrive       = redrive + 1,
    redrive_token = lease_token
WHERE id = sqlc.arg(id) AND workspace_id = sqlc.arg(workspace_id) AND status = 'dead';
