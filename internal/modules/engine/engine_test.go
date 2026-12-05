package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
	"github.com/idpedro/gowtf/internal/modules/workflows"
	"github.com/idpedro/gowtf/internal/platform/database/databasetest"
)

type harness struct {
	engine    *Module
	operator  *Operator
	workflows *workflows.Facade
	db        *pgxpool.Pool
	logs      *logBuffer
}

func registry(notify nodes.Executor) *nodes.Registry {
	r := nodes.NewRegistry()
	r.RegisterTrigger(trigger.Spec)
	r.RegisterCompute(condition.Spec, condition.Predicate{})
	r.RegisterEnd(end.Spec)
	r.RegisterEffect(notifySpec, notify)
	r.RegisterEffect(notifyOnceSpec, notify)
	return r
}

func setup(t *testing.T) harness {
	t.Helper()
	return setupWith(t, newEffect())
}

func setupWith(t *testing.T, notify nodes.Executor) harness {
	t.Helper()
	return setupNodes(t, registry(notify))
}

func setupNodes(t *testing.T, reg *nodes.Registry) harness {
	t.Helper()
	logs := &logBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	db := databasetest.Schema(t, Migrations())
	wf := workflows.New(workflows.Deps{DB: databasetest.Schema(t, workflows.Migrations()), Logger: log, Nodes: reg})
	m := New(Deps{DB: db, Logger: log, Nodes: reg, Versions: wf.Facade()})
	m.workerOpts.PollInterval = 10 * time.Millisecond
	m.workerOpts.Retry.Base, m.workerOpts.Retry.Cap = time.Millisecond, 5*time.Millisecond
	op := NewOperator(OperatorDeps{DB: db, Logger: log})
	return harness{engine: m, operator: op, workflows: wf.Facade(), db: db, logs: logs}
}

func (h harness) runWorkers(t *testing.T) {
	t.Helper()
	h.runWorkersWith(t, WorkerOptions{Concurrency: 4, BatchSize: 10, Grace: time.Second})
}

func (h harness) runWorkersWith(t *testing.T, o WorkerOptions) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- h.engine.RunWorkers(ctx, o)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("workers: %v", err)
		}
	})
}

func (h harness) publish(t *testing.T, workspaceID string) string {
	t.Helper()
	v, err := h.workflows.Publish(t.Context(), workspaceID, workflows.Definition{
		Nodes: []workflows.Node{
			{ID: "paid", Type: "trigger", Config: json.RawMessage(`{"event":"com.acme.order.paid"}`)},
			{ID: "big", Type: "condition", Config: json.RawMessage(`{"path":"trigger.data.amount","op":"gt","value":100}`)},
			{ID: "vip", Type: "end"},
			{ID: "regular", Type: "end"},
		},
		Edges: []workflows.Edge{
			{From: "paid", To: "big"},
			{From: "big", To: "vip", Branch: "true"},
			{From: "big", To: "regular", Branch: "false"},
		},
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return v.ID
}

func (h harness) start(t *testing.T, workspaceID, versionID, trigger string) string {
	t.Helper()
	id, err := h.engine.start(t.Context(), workspaceID, versionID, json.RawMessage(trigger))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return id
}

func (h harness) finished(t *testing.T, workspaceID, runID string) run.Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := h.engine.runs.Load(t.Context(), workspaceID, runID)
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		if r.State.Terminal() {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("run %s did not finish", runID)
	return run.Run{}
}

func TestAComputeOnlyRunFollowsTheChosenBranchToTheEnd(t *testing.T) {
	h := setup(t)
	version := h.publish(t, "ws-a")
	h.runWorkers(t)

	tests := []struct {
		trigger string
		branch  kernel.Branch
		end     string
	}{
		{`{"data":{"amount":150}}`, kernel.BranchTrue, "vip"},
		{`{"data":{"amount":50}}`, kernel.BranchFalse, "regular"},
	}
	for _, tt := range tests {
		t.Run(tt.end, func(t *testing.T) {
			r := h.finished(t, "ws-a", h.start(t, "ws-a", version, tt.trigger))

			if r.State.Status != kernel.RunCompleted || r.State.Failure != "" {
				t.Fatalf("run = %+v", r.State)
			}
			if len(r.State.Steps) != 2 {
				t.Errorf("steps = %+v, want big and %s", r.State.Steps, tt.end)
			}
			if got := r.State.Steps["big"]; got.Status != kernel.StepCompleted || got.Branch != tt.branch {
				t.Errorf("big = %+v, want completed on branch %q", got, tt.branch)
			}
			if got := r.State.Steps[tt.end]; got.Status != kernel.StepCompleted {
				t.Errorf("%s = %+v, want completed", tt.end, got)
			}
			if r.State.StartedAt.IsZero() || r.State.FinishedAt.IsZero() {
				t.Errorf("times not recorded: %+v", r.State)
			}
		})
	}
}

func TestARunFailsWithTheReason(t *testing.T) {
	h := setup(t)
	version := h.publish(t, "ws-a")
	h.runWorkers(t)

	tests := []struct {
		name, version, trigger, reason string
	}{
		{"predicate cannot answer", version, `{"data":{"amount":"lots"}}`, `node "big"`},
		{"version does not exist", "00000000-0000-0000-0000-000000000000", `{}`, "not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := h.finished(t, "ws-a", h.start(t, "ws-a", tt.version, tt.trigger))
			if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, tt.reason) {
				t.Errorf("run = %+v, want failed mentioning %q", r.State, tt.reason)
			}
		})
	}
}

func TestARunOnlySeesTheVersionsOfItsWorkspace(t *testing.T) {
	h := setup(t)
	version := h.publish(t, "ws-a")
	h.runWorkers(t)

	r := h.finished(t, "ws-b", h.start(t, "ws-b", version, `{"data":{"amount":150}}`))
	if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, "not found") {
		t.Errorf("run = %+v, want failed because ws-b cannot see ws-a's version", r.State)
	}
}
