package engine

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/idpedro/gowtf/internal/platform/database/databasetest"
)

const (
	beforeRedrive  = 4
	addRedrive     = 5
	raiseException = "P0001"
)

func migrated(t *testing.T) (*pgxpool.Pool, *goose.Provider) {
	t.Helper()
	db := databasetest.Schema(t, Migrations())
	var schema string
	if err := db.QueryRow(t.Context(), "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	sqlDB := stdlib.OpenDBFromPool(db)
	t.Cleanup(func() { _ = sqlDB.Close() })
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, Migrations(),
		goose.WithTableName(schema+".goose_db_version"), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	return db, p
}

func seedFirstSeries(t *testing.T, db *pgxpool.Pool) {
	t.Helper()
	_, err := db.Exec(t.Context(), `
		WITH r AS (
			INSERT INTO runs (workspace_id, workflow_version_id, status, trigger_event)
			VALUES ('ws-a', 'v1', 'failed', '{}') RETURNING id
		), s AS (
			INSERT INTO step_executions (workspace_id, run_id, node_id, status, started_at, finished_at)
			SELECT 'ws-a', id, 'notify', 'failed', now(), now() FROM r
		), a AS (
			INSERT INTO step_attempts (workspace_id, run_id, node_id, attempt, lease_token, started_at)
			SELECT 'ws-a', id, 'notify', 1, 1, now() FROM r
		)
		INSERT INTO jobs (workspace_id, run_id, node_id, status, lease_token) SELECT 'ws-a', id, 'notify', 'dead', 1 FROM r`)
	if err != nil {
		t.Fatal(err)
	}
}

func redriveColumns(t *testing.T, db *pgxpool.Pool) int {
	t.Helper()
	var n int
	err := db.QueryRow(t.Context(), `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND column_name IN ('redrive', 'redrive_token')`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheRedriveMigrationRevertsAndReappliesWithoutRedriveData(t *testing.T) {
	db, p := migrated(t)
	seedFirstSeries(t, db)

	if _, err := p.DownTo(t.Context(), beforeRedrive); err != nil {
		t.Fatalf("down: %v", err)
	}
	if n := redriveColumns(t, db); n != 0 {
		t.Errorf("redrive columns after the down = %d, want 0", n)
	}
	var rows int
	if err := db.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM step_executions) + (SELECT count(*) FROM jobs) + (SELECT count(*) FROM step_attempts)").Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 3 {
		t.Errorf("rows after the down = %d, want the step, the job and the attempt kept", rows)
	}

	if _, err := p.Up(t.Context()); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if n := redriveColumns(t, db); n != 4 {
		t.Errorf("redrive columns after the up = %d, want 4", n)
	}
}

func TestTheRedriveMigrationRefusesToRevertWhenARunWasRedriven(t *testing.T) {
	tests := []struct {
		name   string
		update string
	}{
		{"a step of a redrive", "UPDATE step_executions SET redrive = 1"},
		{"a redriven job", "UPDATE jobs SET redrive = 1"},
		{"an attempt of a redrive", "UPDATE step_attempts SET redrive = 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, p := migrated(t)
			seedFirstSeries(t, db)
			if _, err := db.Exec(t.Context(), tt.update); err != nil {
				t.Fatal(err)
			}

			_, err := p.DownTo(t.Context(), beforeRedrive)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != raiseException {
				t.Fatalf("down: err = %v, want the migration to refuse", err)
			}
			if v, err := p.GetDBVersion(t.Context()); err != nil || v != addRedrive {
				t.Errorf("version = %d, %v; want %d", v, err, addRedrive)
			}
			if n := redriveColumns(t, db); n != 4 {
				t.Errorf("redrive columns = %d, want the 4 kept", n)
			}
		})
	}
}
