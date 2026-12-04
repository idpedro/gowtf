-- +goose Up
CREATE TABLE runs (
    id                  uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id        text        NOT NULL,
    workflow_version_id text        NOT NULL,
    status              text        NOT NULL,
    current_node        text,
    failure             text,
    trigger_event       jsonb       NOT NULL,
    created_at          timestamptz NOT NULL DEFAULT now(),
    started_at          timestamptz,
    finished_at         timestamptz
);

CREATE TABLE step_executions (
    workspace_id text        NOT NULL,
    run_id       uuid        NOT NULL REFERENCES runs (id),
    node_id      text        NOT NULL,
    status       text        NOT NULL,
    branch       text,
    output       jsonb,
    error        jsonb,
    started_at   timestamptz NOT NULL,
    finished_at  timestamptz NOT NULL,
    PRIMARY KEY (run_id, node_id)
);

CREATE TABLE jobs (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id text        NOT NULL,
    run_id       uuid        NOT NULL REFERENCES runs (id),
    node_id      text,
    status       text        NOT NULL DEFAULT 'pending',
    run_at       timestamptz NOT NULL DEFAULT now(),
    lease_token  bigint      NOT NULL DEFAULT 0,
    locked_until timestamptz
);

CREATE INDEX jobs_pending ON jobs (run_at) WHERE status = 'pending';
CREATE INDEX jobs_running ON jobs (locked_until) WHERE status = 'running';

-- +goose Down
DROP TABLE jobs;
DROP TABLE step_executions;
DROP TABLE runs;
