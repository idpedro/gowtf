package database_test

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/platform/database"
)

func databaseURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	return url
}

func TestOpenRejectsUnsafeSchemaNames(t *testing.T) {
	for _, name := range []string{"", "Events", "events;drop", "1events"} {
		if _, err := database.Open(context.Background(), database.Options{URL: "postgres://x", Schema: name}); err == nil {
			t.Errorf("schema %q: expected an error", name)
		}
	}
}

func TestMigrateKeepsTablesAndVersionsInsideTheModuleSchema(t *testing.T) {
	ctx := context.Background()
	schema := "migrate_probe"
	pool, err := database.Open(ctx, database.Options{URL: databaseURL(t), Schema: schema, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		pool.Close()
	})

	migrations := fstest.MapFS{
		"00001_probe.sql": {Data: []byte("-- +goose Up\nCREATE TABLE probe (id int PRIMARY KEY);\n-- +goose Down\nDROP TABLE probe;\n")},
	}
	log := slog.New(slog.DiscardHandler)

	for range 2 {
		if err := database.Migrate(ctx, pool, schema, migrations, log); err != nil {
			t.Fatal(err)
		}
	}

	var tables []string
	rows, err := pool.Query(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema = $1 ORDER BY 1", schema)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if len(tables) != 2 || tables[0] != "goose_db_version" || tables[1] != "probe" {
		t.Fatalf("tables in %s: got %v, want [goose_db_version probe]", schema, tables)
	}

	if _, err := pool.Exec(ctx, "INSERT INTO probe (id) VALUES (1)"); err != nil {
		t.Fatalf("unqualified insert: %v", err)
	}
}

func TestMigrateWithoutFilesOnlyCreatesTheSchema(t *testing.T) {
	ctx := context.Background()
	schema := "migrate_empty_probe"
	pool, err := database.Open(ctx, database.Options{URL: databaseURL(t), Schema: schema, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		pool.Close()
	})
	if err := database.Migrate(ctx, pool, schema, fstest.MapFS{}, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name = $1)", schema).Scan(&exists); err != nil || !exists {
		t.Fatalf("schema %s not created (err=%v)", schema, err)
	}
}

func TestMigrateSerializesConcurrentRuns(t *testing.T) {
	ctx := context.Background()
	schema := "migrate_race_probe"
	url := databaseURL(t)
	migrations := fstest.MapFS{
		"00001_probe.sql": {Data: []byte("-- +goose Up\nCREATE TABLE probe (id int PRIMARY KEY);\n-- +goose Down\nDROP TABLE probe;\n")},
	}
	log := slog.New(slog.DiscardHandler)

	pools := make([]*pgxpool.Pool, 4)
	for i := range pools {
		pool, err := database.Open(ctx, database.Options{URL: url, Schema: schema, MaxConns: 2})
		if err != nil {
			t.Fatal(err)
		}
		pools[i] = pool
	}
	t.Cleanup(func() {
		_, _ = pools[0].Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		for _, p := range pools {
			p.Close()
		}
	})

	errs := make([]error, len(pools))
	var wg sync.WaitGroup
	for i, pool := range pools {
		wg.Go(func() { errs[i] = database.Migrate(ctx, pool, schema, migrations, log) })
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("run %d: %v", i, err)
		}
	}
}

func TestMigrateRejectsASingleConnectionPool(t *testing.T) {
	ctx := context.Background()
	pool, err := database.Open(ctx, database.Options{URL: databaseURL(t), Schema: "migrate_small_probe", MaxConns: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := database.Migrate(ctx, pool, "migrate_small_probe", fstest.MapFS{}, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("expected an error for a single-connection pool")
	}
}
