-- +goose Up
ALTER TABLE jobs
    ADD COLUMN attempt    integer NOT NULL DEFAULT 1,
    ADD COLUMN last_error text;

-- +goose Down
ALTER TABLE jobs
    DROP COLUMN last_error,
    DROP COLUMN attempt;
