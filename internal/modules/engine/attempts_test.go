package engine

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/worker"
	"github.com/idpedro/gowtf/internal/modules/nodes"
)

type attemptRow struct {
	attempt int
	token   int64
	outcome string
	err     string
	open    bool
}

func (h harness) attempts(t *testing.T, runID string) []attemptRow {
	t.Helper()
	rows, err := h.db.Query(t.Context(), `
		SELECT attempt, lease_token, coalesce(outcome, ''), coalesce(error, ''), finished_at IS NULL
		FROM step_attempts WHERE run_id = $1 AND node_id = 'notify' ORDER BY lease_token`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []attemptRow
	for rows.Next() {
		var a attemptRow
		if err := rows.Scan(&a.attempt, &a.token, &a.outcome, &a.err, &a.open); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// frozen stands for a worker that died mid-step: its heartbeats never reach the database, so its lease expires.
type frozen struct{ *run.Store }

func (frozen) ExtendLease(context.Context, run.Job, time.Duration) (bool, error) {
	return false, errors.New("worker is frozen")
}

func (h harness) dyingWorker(t *testing.T, name string, concurrency int) {
	t.Helper()
	opts := h.engine.workerOpts
	opts.Concurrency, opts.BatchSize, opts.Lease, opts.Grace = concurrency, concurrency, 400*time.Millisecond, 100*time.Millisecond
	w := worker.New(frozen{h.engine.runs}, h.engine.versions, h.engine.nodes, h.engine.log.With(slog.String("worker", name)), opts)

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

type effectFunc func(ctx context.Context, call nodes.Call) (map[string]any, error)

func (f effectFunc) Execute(ctx context.Context, call nodes.Call) (map[string]any, error) {
	return f(ctx, call)
}

func TestTheAttemptIsRecordedBeforeTheEffectRuns(t *testing.T) {
	var db *pgxpool.Pool
	open := make(chan int, 1)
	h := setupWith(t, effectFunc(func(ctx context.Context, _ nodes.Call) (map[string]any, error) {
		var n int
		if err := db.QueryRow(ctx, "SELECT count(*) FROM step_attempts WHERE node_id = 'notify' AND finished_at IS NULL").Scan(&n); err != nil {
			return nil, err
		}
		open <- n
		return map[string]any{}, nil
	}))
	db = h.db
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	select {
	case n := <-open:
		if n != 1 {
			t.Errorf("open attempts when the effect was called = %d, want 1", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the effect was not called")
	}
	h.finished(t, "ws-a", id)
	if got := h.attempts(t, id); len(got) != 1 || got[0].outcome != "completed" || got[0].attempt != 1 {
		t.Errorf("attempts = %+v, want one completed attempt", got)
	}
}

func TestAWorkerThatDiesMidStepIsReplacedAndAResendableEffectRunsAgain(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")

	h.dyingWorker(t, "first", 1)
	id := h.start(t, "ws-a", version, `{}`)
	fx.next(t)

	h.worker(t, "second", time.Minute)
	again := fx.next(t)
	again.release <- nil
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	got := h.attempts(t, id)
	if len(got) != 2 || got[0].outcome != "uncertain" || got[1].outcome != "completed" {
		t.Errorf("attempts = %+v, want the dead worker's attempt uncertain and the second completed", got)
	}
}

func TestAWorkerThatDiesMidStepFailsAnEffectThatMustNotRunTwice(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishEffect(t, "ws-a", notifyOnceSpec.Type, "ops")

	h.dyingWorker(t, "first", 1)
	id := h.start(t, "ws-a", version, `{}`)
	fx.next(t)

	h.worker(t, "second", time.Minute)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, "uncertain effect") {
		t.Errorf("run = %+v, want failed with an uncertain effect", r.State)
	}
	if step := r.State.Steps["notify"]; step.Status != kernel.StepFailed {
		t.Errorf("notify step = %+v, want failed", step)
	}
	if got := h.attempts(t, id); len(got) != 1 || got[0].outcome != "uncertain" {
		t.Errorf("attempts = %+v, want only the dead worker's attempt, uncertain", got)
	}
	if j := h.notifyJob(t, id); j.status != "done" {
		t.Errorf("notify job = %+v, want done", j)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestAJobThatKeepsCrashingTheWorkerGoesToTheDeadLetter(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")

	h.dyingWorker(t, "crashing", 8)
	id := h.start(t, "ws-a", version, `{}`)
	for range h.engine.workerOpts.CrashLimit {
		fx.next(t)
	}
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, "without a result") {
		t.Errorf("run = %+v, want failed for being claimed too often without a result", r.State)
	}
	j := h.notifyJob(t, id)
	if j.status != "dead" || j.lastError == nil || !strings.Contains(*j.lastError, "without a result") {
		t.Errorf("notify job = %+v, want dead with the reason", j)
	}
	got := h.attempts(t, id)
	if len(got) != 5 {
		t.Fatalf("attempts = %+v, want the 5 that ran", got)
	}
	for _, a := range got {
		if a.outcome != "uncertain" {
			t.Errorf("attempt = %+v, want uncertain", a)
		}
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestTheHistoryShowsEveryAttemptOfAStep(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	fx.next(t).release <- errUnavailable
	fx.next(t).release <- errUnavailable
	fx.next(t).release <- nil
	h.finished(t, "ws-a", id)

	got := h.attempts(t, id)
	want := []attemptRow{
		{attempt: 1, outcome: "retry", err: errUnavailable.Error()},
		{attempt: 2, outcome: "retry", err: errUnavailable.Error()},
		{attempt: 3, outcome: "completed"},
	}
	if len(got) != len(want) {
		t.Fatalf("attempts = %+v, want %d", got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.attempt != w.attempt || g.outcome != w.outcome || g.err != w.err || g.open {
			t.Errorf("attempt %d = %+v, want %+v", i+1, g, w)
		}
	}
}
