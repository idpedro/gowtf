-- +goose Up
CREATE TABLE step_attempts (
    workspace_id text        NOT NULL,
    run_id       uuid        NOT NULL REFERENCES runs (id),
    node_id      text        NOT NULL,
    attempt      integer     NOT NULL,
    lease_token  bigint      NOT NULL,
    started_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    outcome      text        CHECK (outcome IN ('completed', 'failed', 'retry', 'uncertain')),
    error        text,
    PRIMARY KEY (run_id, node_id, lease_token),
    CHECK ((outcome IS NULL) = (finished_at IS NULL))
);

-- +goose Down
DROP TABLE step_attempts;
