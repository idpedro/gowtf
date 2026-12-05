-- +goose Up
ALTER TABLE jobs
    ADD COLUMN redrive       integer NOT NULL DEFAULT 0,
    ADD COLUMN redrive_token bigint  NOT NULL DEFAULT 0;

ALTER TABLE step_attempts ADD COLUMN redrive integer NOT NULL DEFAULT 0;

ALTER TABLE step_executions
    ADD COLUMN redrive integer NOT NULL DEFAULT 0,
    DROP CONSTRAINT step_executions_pkey,
    ADD PRIMARY KEY (run_id, node_id, redrive);

-- +goose Down
DELETE FROM step_executions WHERE redrive > 0;

ALTER TABLE step_executions
    DROP CONSTRAINT step_executions_pkey,
    ADD PRIMARY KEY (run_id, node_id),
    DROP COLUMN redrive;

ALTER TABLE step_attempts DROP COLUMN redrive;

ALTER TABLE jobs
    DROP COLUMN redrive_token,
    DROP COLUMN redrive;
