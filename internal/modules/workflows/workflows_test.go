package workflows_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
	"github.com/idpedro/gowtf/internal/modules/workflows"
	"github.com/idpedro/gowtf/internal/platform/database/databasetest"
)

func setup(t *testing.T) (*workflows.Facade, *pgxpool.Pool) {
	t.Helper()
	db := databasetest.Schema(t, workflows.Migrations())
	r := nodes.NewRegistry()
	r.RegisterTrigger(trigger.Spec)
	r.RegisterCompute(condition.Spec, condition.Predicate{})
	r.RegisterEnd(end.Spec)
	m := workflows.New(workflows.Deps{DB: db, Logger: slog.New(slog.DiscardHandler), Nodes: r})
	return m.Facade(), db
}

const amountOver100 = `{"path":"trigger.data.amount","op":"gt","value":100}`

func orderPaid() workflows.Definition {
	return workflows.Definition{
		Nodes: []workflows.Node{
			{ID: "paid", Type: "trigger", Config: json.RawMessage(`{"event":"com.acme.order.paid"}`)},
			{ID: "big", Type: "condition", Config: json.RawMessage(amountOver100)},
			{ID: "vip", Type: "end"},
			{ID: "regular", Type: "end"},
		},
		Edges: []workflows.Edge{
			{From: "paid", To: "big"},
			{From: "big", To: "vip", Branch: "true"},
			{From: "big", To: "regular", Branch: "false"},
		},
	}
}

func versionCount(t *testing.T, db *pgxpool.Pool, workspaceID string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), "SELECT count(*) FROM versions WHERE workspace_id = $1", workspaceID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func sameJSON(t *testing.T, got, want json.RawMessage) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("decode %s: %v", got, err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("decode %s: %v", want, err)
	}
	return reflect.DeepEqual(g, w)
}

func TestPublishedVersionLoadsBackCompiled(t *testing.T) {
	f, _ := setup(t)
	ctx := t.Context()

	published, err := f.Publish(ctx, "ws-a", orderPaid())
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.ID == "" || published.WorkspaceID != "ws-a" || published.CreatedAt.IsZero() {
		t.Fatalf("published = %+v", published)
	}

	loaded, err := f.Version(ctx, "ws-a", published.ID)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if !reflect.DeepEqual(loaded, published) {
		t.Fatalf("loaded differs from published:\n got %+v\nwant %+v", loaded, published)
	}

	if loaded.Trigger.ID != "paid" || loaded.Trigger.Kind != nodes.KindTrigger {
		t.Errorf("trigger = %+v", loaded.Trigger)
	}
	if loaded.Start != "big" {
		t.Errorf("start = %q, want big", loaded.Start)
	}
	kinds := map[string]nodes.Kind{}
	for _, n := range loaded.Nodes {
		kinds[n.ID] = n.Kind
	}
	if want := map[string]nodes.Kind{"big": nodes.KindCompute, "vip": nodes.KindEnd, "regular": nodes.KindEnd}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("kinds = %v, want %v", kinds, want)
	}
	if !sameJSON(t, loaded.Nodes[0].Config, json.RawMessage(amountOver100)) {
		t.Errorf("condition config = %s, want %s", loaded.Nodes[0].Config, amountOver100)
	}
	wantEdges := []workflows.Edge{{From: "big", To: "vip", Branch: "true"}, {From: "big", To: "regular", Branch: "false"}}
	if !reflect.DeepEqual(loaded.Edges, wantEdges) {
		t.Errorf("edges = %+v, want %+v", loaded.Edges, wantEdges)
	}
}

func TestPublishRejectsAGraphThatDoesNotCompile(t *testing.T) {
	f, db := setup(t)
	def := orderPaid()
	def.Edges = def.Edges[:2]

	_, err := f.Publish(t.Context(), "ws-a", def)

	var compileErr *workflows.CompileError
	if !errors.As(err, &compileErr) || len(compileErr.Problems) == 0 {
		t.Fatalf("err = %v, want a CompileError with problems", err)
	}
	if n := versionCount(t, db, "ws-a"); n != 0 {
		t.Errorf("versions stored = %d, want 0", n)
	}
}

func TestVersionIsScopedToItsWorkspace(t *testing.T) {
	f, _ := setup(t)
	ctx := t.Context()

	a, err := f.Publish(ctx, "ws-a", orderPaid())
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.Publish(ctx, "ws-b", orderPaid())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.Version(ctx, "ws-b", a.ID); !errors.Is(err, workflows.ErrVersionNotFound) {
		t.Errorf("ws-b reading ws-a's version: err = %v, want ErrVersionNotFound", err)
	}
	if _, err := f.Version(ctx, "ws-a", b.ID); !errors.Is(err, workflows.ErrVersionNotFound) {
		t.Errorf("ws-a reading ws-b's version: err = %v, want ErrVersionNotFound", err)
	}
	if got, err := f.Version(ctx, "ws-b", b.ID); err != nil || got.ID != b.ID {
		t.Errorf("ws-b reading its own version: got %+v, err %v", got, err)
	}
}

func TestVersionNotFound(t *testing.T) {
	f, _ := setup(t)
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "not-a-uuid"} {
		if _, err := f.Version(t.Context(), "ws-a", id); !errors.Is(err, workflows.ErrVersionNotFound) {
			t.Errorf("id %q: err = %v, want ErrVersionNotFound", id, err)
		}
	}
}

func TestVersionNeedsAWorkspace(t *testing.T) {
	f, db := setup(t)
	if _, err := f.Publish(t.Context(), "", orderPaid()); !errors.Is(err, workflows.ErrNoWorkspace) {
		t.Errorf("publish: err = %v, want ErrNoWorkspace", err)
	}
	if _, err := f.Version(t.Context(), "", "00000000-0000-0000-0000-000000000000"); !errors.Is(err, workflows.ErrNoWorkspace) {
		t.Errorf("version: err = %v, want ErrNoWorkspace", err)
	}
	if n := versionCount(t, db, ""); n != 0 {
		t.Errorf("versions stored = %d, want 0", n)
	}
}
