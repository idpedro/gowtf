package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/worker"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/workflows"
)

type notifyConfig struct {
	To string `json:"to"`
}

func parseNotify(raw json.RawMessage) (any, error) {
	var c notifyConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	if c.To == "" {
		return nil, errors.New("to is required")
	}
	return c, nil
}

var (
	notifySpec     = nodes.Spec{Type: "notify", Kind: nodes.KindEffect, OnUncertain: nodes.Resend, ParseConfig: parseNotify}
	notifyOnceSpec = nodes.Spec{Type: "notify_once", Kind: nodes.KindEffect, OnUncertain: nodes.Fail, ParseConfig: parseNotify}
)

type call struct {
	to      string
	key     string
	attempt int
	release chan error
}

// effect blocks every call until the test releases it, so a test decides when a step ends.
type effect struct {
	calls     chan call
	cancelled chan string
}

func newEffect() *effect {
	return &effect{calls: make(chan call, 16), cancelled: make(chan string, 16)}
}

func (e *effect) Execute(ctx context.Context, in nodes.Call) (map[string]any, error) {
	c, ok := in.Config.(notifyConfig)
	if !ok {
		return nil, fmt.Errorf("config is %T, want the decoded notifyConfig", in.Config)
	}
	release := make(chan error, 1)
	e.calls <- call{to: c.To, key: in.IdempotencyKey, attempt: in.Attempt, release: release}
	select {
	case err := <-release:
		if err != nil {
			return nil, err
		}
		return map[string]any{"sent_to": c.To}, nil
	case <-ctx.Done():
		e.cancelled <- c.To
		return nil, ctx.Err()
	}
}

func (e *effect) next(t *testing.T) call {
	t.Helper()
	select {
	case c := <-e.calls:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("the effect was not called")
		return call{}
	}
}

func (e *effect) noMoreCalls(t *testing.T) {
	t.Helper()
	select {
	case c := <-e.calls:
		t.Fatalf("unexpected effect call for %q", c.to)
	default:
	}
}

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) waitFor(t *testing.T, parts ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		lines := strings.Split(b.buf.String(), "\n")
		b.mu.Unlock()
		for _, l := range lines {
			if containsAll(l, parts) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no log line with %q", parts)
}

func containsAll(s string, parts []string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

func (h harness) publishNotify(t *testing.T, workspaceID, to string) string {
	t.Helper()
	return h.publishEffect(t, workspaceID, notifySpec.Type, to)
}

func (h harness) publishEffect(t *testing.T, workspaceID, nodeType, to string) string {
	t.Helper()
	v, err := h.workflows.Publish(t.Context(), workspaceID, workflows.Definition{
		Nodes: []workflows.Node{
			{ID: "paid", Type: "trigger", Config: json.RawMessage(`{"event":"com.acme.order.paid"}`)},
			{ID: "notify", Type: nodeType, Config: json.RawMessage(`{"to":"` + to + `"}`)},
			{ID: "done", Type: "end"},
		},
		Edges: []workflows.Edge{{From: "paid", To: "notify"}, {From: "notify", To: "done"}},
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return v.ID
}

func (h harness) worker(t *testing.T, name string, lease time.Duration) {
	t.Helper()
	opts := h.engine.workerOpts
	opts.Concurrency, opts.BatchSize, opts.Lease, opts.Grace = 1, 1, lease, time.Second
	log := h.engine.log.With(slog.String("worker", name))
	w := worker.New(h.engine.runs, h.engine.versions, h.engine.nodes, log, opts)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("worker %s: %v", name, err)
		}
	})
}

func (h harness) expireLeases(t *testing.T) {
	t.Helper()
	if _, err := h.db.Exec(t.Context(), "UPDATE jobs SET locked_until = now() - interval '1 second' WHERE status = 'running'"); err != nil {
		t.Fatal(err)
	}
}

func (h harness) leaseExtended(t *testing.T, runID string) {
	t.Helper()
	const q = "SELECT locked_until FROM jobs WHERE run_id = $1 AND node_id = 'notify'"
	var claimed, now time.Time
	if err := h.db.QueryRow(t.Context(), q, runID).Scan(&claimed); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := h.db.QueryRow(t.Context(), q, runID).Scan(&now); err != nil {
			t.Fatal(err)
		}
		if now.After(claimed) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the heartbeat did not extend the lease")
}

func (h harness) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := h.db.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnEffectRunsThroughItsExecutorWithTheDecodedConfig(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	c := fx.next(t)
	if c.to != "ops" {
		t.Errorf("effect called for %q, want ops", c.to)
	}
	c.release <- nil
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v", r.State)
	}
	step := r.State.Steps["notify"]
	if step.Status != kernel.StepCompleted || !sameJSON(t, step.Output, `{"sent_to":"ops"}`) {
		t.Errorf("notify step = %+v (output %s)", step, step.Output)
	}
	if _, ok := r.State.Steps["done"]; !ok {
		t.Errorf("steps = %+v, want done", r.State.Steps)
	}
}

func TestAPausedWorkerCannotCommitAfterAnotherTookItsJob(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")

	h.worker(t, "first", time.Minute)
	id := h.start(t, "ws-a", version, `{}`)
	paused := fx.next(t)

	h.expireLeases(t)
	h.worker(t, "second", time.Minute)
	taken := fx.next(t)

	taken.release <- nil
	r := h.finished(t, "ws-a", id)
	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v", r.State)
	}

	paused.release <- nil
	h.logs.waitFor(t, "lease lost", "worker=first")

	if n := h.count(t, "SELECT count(*) FROM step_executions WHERE run_id = $1 AND node_id = 'notify'", id); n != 1 {
		t.Errorf("notify steps = %d, want 1", n)
	}
	if n := h.count(t, "SELECT count(*) FROM jobs WHERE run_id = $1", id); n != 2 {
		t.Errorf("jobs = %d, want the start job and one notify job", n)
	}
	if n := h.count(t, "SELECT count(*) FROM jobs WHERE run_id = $1 AND status <> 'done'", id); n != 0 {
		t.Errorf("unfinished jobs = %d, want 0", n)
	}
	fx.noMoreCalls(t)
}

func TestTheHeartbeatKeepsALongEffectWithItsWorker(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")

	const lease = 300 * time.Millisecond
	h.worker(t, "first", lease)
	id := h.start(t, "ws-a", version, `{}`)
	c := fx.next(t)
	h.leaseExtended(t, id)
	h.worker(t, "second", lease)

	time.Sleep(4 * lease)
	fx.noMoreCalls(t)
	c.release <- nil

	r := h.finished(t, "ws-a", id)
	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v", r.State)
	}
	var token int64
	if err := h.db.QueryRow(t.Context(), "SELECT lease_token FROM jobs WHERE run_id = $1 AND node_id = 'notify'", id).Scan(&token); err != nil {
		t.Fatal(err)
	}
	if token != 1 {
		t.Errorf("notify job claimed %d times, want 1", token)
	}
}

func TestLosingTheLeaseCancelsTheEffect(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")

	h.worker(t, "first", 300*time.Millisecond)
	id := h.start(t, "ws-a", version, `{}`)
	fx.next(t)

	if _, err := h.db.Exec(t.Context(), "UPDATE jobs SET lease_token = lease_token + 1 WHERE run_id = $1 AND node_id = 'notify'", id); err != nil {
		t.Fatal(err)
	}

	select {
	case to := <-fx.cancelled:
		if to != "ops" {
			t.Errorf("cancelled %q, want ops", to)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the effect was not cancelled after the lease was lost")
	}
	h.logs.waitFor(t, "lease lost", "worker=first")
	if n := h.count(t, "SELECT count(*) FROM step_executions WHERE run_id = $1 AND node_id = 'notify'", id); n != 0 {
		t.Errorf("notify steps = %d, want 0", n)
	}
}

func sameJSON(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		return false
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(g) == fmt.Sprint(w)
}
