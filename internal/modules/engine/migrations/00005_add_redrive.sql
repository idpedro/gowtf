-- +goose Up
ALTER TABLE jobs
    ADD COLUMN redrive       integer NOT NULL DEFAULT 0,
    ADD COLUMN redrive_token bigint  NOT NULL DEFAULT 0;

CREATE UNIQUE INDEX jobs_one_dead_per_run ON jobs (run_id) WHERE status = 'dead';
CREATE UNIQUE INDEX jobs_one_per_node ON jobs (run_id, node_id) NULLS NOT DISTINCT;

ALTER TABLE step_attempts ADD COLUMN redrive integer NOT NULL DEFAULT 0;

ALTER TABLE step_executions
    ADD COLUMN redrive integer NOT NULL DEFAULT 0,
    DROP CONSTRAINT step_executions_pkey,
    ADD PRIMARY KEY (run_id, node_id, redrive);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM step_executions WHERE redrive > 0)
       OR EXISTS (SELECT 1 FROM jobs WHERE redrive > 0)
       OR EXISTS (SELECT 1 FROM step_attempts WHERE redrive > 0) THEN
        RAISE EXCEPTION 'engine: cannot revert the redrive migration: some runs were redriven, and dropping the redrive columns would lose their steps and mix their series of attempts';
    END IF;
END
$$;
-- +goose StatementEnd

ALTER TABLE step_executions
    DROP CONSTRAINT step_executions_pkey,
    ADD PRIMARY KEY (run_id, node_id),
    DROP COLUMN redrive;

ALTER TABLE step_attempts DROP COLUMN redrive;

DROP INDEX jobs_one_per_node;
DROP INDEX jobs_one_dead_per_run;

ALTER TABLE jobs
    DROP COLUMN redrive_token,
    DROP COLUMN redrive;
