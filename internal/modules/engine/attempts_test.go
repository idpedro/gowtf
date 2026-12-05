package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/worker"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/workflows"
)

type attemptRow struct {
	attempt int
	token   int64
	outcome string
	err     string
	open    bool
	redrive int
}

func (h harness) attempts(t *testing.T, runID string) []attemptRow {
	t.Helper()
	rows, err := h.db.Query(t.Context(), `
		SELECT attempt, lease_token, coalesce(outcome, ''), coalesce(error, ''), finished_at IS NULL, redrive
		FROM step_attempts WHERE run_id = $1 AND node_id = 'notify' ORDER BY lease_token`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []attemptRow
	for rows.Next() {
		var a attemptRow
		if err := rows.Scan(&a.attempt, &a.token, &a.outcome, &a.err, &a.open, &a.redrive); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

type frozen struct{ *run.Store }

func (frozen) ExtendLease(context.Context, run.Job, time.Duration) (bool, error) {
	return false, errors.New("worker is frozen")
}

func (h harness) dyingWorker(t *testing.T, name string, concurrency int) {
	t.Helper()
	opts := h.engine.workerOpts
	opts.Concurrency, opts.BatchSize, opts.Lease, opts.Grace = concurrency, concurrency, time.Minute, 100*time.Millisecond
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

// crash waits for the effect call of a dying worker and expires its lease, as if the worker had died mid-effect.
func (h harness) crash(t *testing.T, fx *effect) call {
	t.Helper()
	c := fx.next(t)
	h.expireLeases(t)
	return c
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
	h.crash(t, fx)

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
	h.crash(t, fx)

	h.worker(t, "second", time.Minute)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed {
		t.Errorf("run = %+v, want failed", r.State)
	}
	if step := r.State.Steps["notify"]; step.Status != kernel.StepFailed || step.Error == nil || step.Error.Message != worker.UncertainEffect {
		t.Errorf("notify step = %+v, want failed as an uncertain effect", step)
	}
	if got := h.attempts(t, id); len(got) != 1 || got[0].outcome != "uncertain" {
		t.Errorf("attempts = %+v, want only the dead worker's attempt, uncertain", got)
	}
	if j := h.notifyJob(t, id); j.status != "dead" || j.lastError == nil || *j.lastError != worker.UncertainEffect {
		t.Errorf("notify job = %+v, want dead with the uncertain effect, waiting for a person", j)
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
		h.crash(t, fx)
	}
	r := h.finished(t, "ws-a", id)

	reason := worker.CrashReason(run.Job{NodeID: "notify"}, int64(h.engine.workerOpts.CrashLimit+1))
	if r.State.Status != kernel.RunFailed {
		t.Errorf("run = %+v, want failed", r.State)
	}
	if step, ok := r.State.Steps["notify"]; !ok || step.Status != kernel.StepFailed || step.Error == nil || step.Error.Message != reason {
		t.Errorf("notify step = %+v, want failed with %q", step, reason)
	}
	j := h.notifyJob(t, id)
	if j.status != "dead" || j.lastError == nil || *j.lastError != reason {
		t.Errorf("notify job = %+v, want dead with %q", j, reason)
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

func TestGracefulShutdownsDoNotCountAsCrashes(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	id := h.start(t, "ws-a", version, `{}`)

	shutdowns := h.engine.workerOpts.CrashLimit + 1
	for range shutdowns {
		w := h.stoppableWorker(t, h.engine.runs, 50*time.Millisecond)
		fx.next(t)
		w.signal()
		w.stopped(t, 5*time.Second)
	}
	h.runWorkers(t)
	fx.next(t).release <- nil
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	if j := h.notifyJob(t, id); j.status != "done" {
		t.Errorf("notify job = %+v, want done", j)
	}
	if n := h.count(t, "SELECT released FROM jobs WHERE run_id = $1 AND node_id = 'notify'", id); n != shutdowns {
		t.Errorf("notify job released %d times, want %d", n, shutdowns)
	}
	got := h.attempts(t, id)
	if len(got) != shutdowns+1 || got[shutdowns].outcome != "completed" {
		t.Fatalf("attempts = %+v, want %d interrupted and one completed", got, shutdowns)
	}
	for _, a := range got[:shutdowns] {
		if a.outcome != "uncertain" {
			t.Errorf("interrupted attempt = %+v, want uncertain", a)
		}
	}
}

var errDatabaseDown = errors.New("database is down")

type failures struct {
	op   string
	left atomic.Int32
}

func (f *failures) fail(op string) error {
	if op == f.op && f.left.Add(-1) >= 0 {
		return errDatabaseDown
	}
	return nil
}

type flakyQueue struct {
	*run.Store
	failures *failures
}

func (q flakyQueue) Load(ctx context.Context, workspaceID, runID string) (run.Run, error) {
	if err := q.failures.fail("load"); err != nil {
		return run.Run{}, err
	}
	return q.Store.Load(ctx, workspaceID, runID)
}

func (q flakyQueue) StartAttempt(ctx context.Context, job run.Job, started time.Time) error {
	if err := q.failures.fail("start attempt"); err != nil {
		return err
	}
	return q.Store.StartAttempt(ctx, job, started)
}

func (q flakyQueue) Commit(ctx context.Context, job run.Job, before, after kernel.RunState, cmds []kernel.Command) error {
	if !job.Starts() {
		if err := q.failures.fail("commit"); err != nil {
			return err
		}
	}
	return q.Store.Commit(ctx, job, before, after, cmds)
}

type flakyVersions struct {
	versionLoader
	failures *failures
}

func (v flakyVersions) Version(ctx context.Context, workspaceID, id string) (workflows.CompiledVersion, error) {
	if err := v.failures.fail("graph"); err != nil {
		return workflows.CompiledVersion{}, err
	}
	return v.versionLoader.Version(ctx, workspaceID, id)
}

func TestAnInfrastructureFailureReturnsTheJobWithoutCountingACrash(t *testing.T) {
	tests := []struct {
		op       string
		executed int
	}{
		{op: "load", executed: 1},
		{op: "graph", executed: 1},
		{op: "start attempt", executed: 1},
		{op: "commit", executed: 7},
	}

	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			var calls atomic.Int32
			h := setupWith(t, effectFunc(func(context.Context, nodes.Call) (map[string]any, error) {
				calls.Add(1)
				return map[string]any{}, nil
			}))
			version := h.publishNotify(t, "ws-a", "ops")
			failed := h.engine.workerOpts.CrashLimit + 1
			f := &failures{op: tt.op}
			f.left.Store(int32(failed))

			opts := h.engine.workerOpts
			opts.Concurrency, opts.BatchSize, opts.Lease, opts.Grace = 2, 2, time.Minute, time.Second
			w := worker.New(flakyQueue{Store: h.engine.runs, failures: f}, flakyVersions{versionLoader: h.engine.versions, failures: f},
				h.engine.nodes, h.engine.log, opts)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- w.Run(ctx) }()
			t.Cleanup(func() {
				cancel()
				if err := <-done; err != nil {
					t.Errorf("worker: %v", err)
				}
			})

			id := h.start(t, "ws-a", version, `{}`)
			r := h.finished(t, "ws-a", id)

			if r.State.Status != kernel.RunCompleted {
				t.Fatalf("run = %+v, want completed", r.State)
			}
			if n := h.count(t, "SELECT coalesce(sum(released), 0) FROM jobs WHERE run_id = $1", id); n != failed {
				t.Errorf("jobs released %d times, want %d", n, failed)
			}
			if n := h.count(t, "SELECT count(*) FROM jobs WHERE run_id = $1 AND status <> 'done'", id); n != 0 {
				t.Errorf("unfinished jobs = %d, want 0", n)
			}
			if n := int(calls.Load()); n != tt.executed {
				t.Errorf("effect executed %d times, want %d", n, tt.executed)
			}
			got := h.attempts(t, id)
			if len(got) != tt.executed || got[len(got)-1].outcome != "completed" {
				t.Fatalf("attempts = %+v, want %d ending in a completed one", got, tt.executed)
			}
			for _, a := range got[:len(got)-1] {
				if a.outcome != "uncertain" {
					t.Errorf("attempt before a failed commit = %+v, want uncertain", a)
				}
			}
		})
	}
}

func TestAResultTheDatabaseRejectsFailsTheStepWithoutRunningItAgain(t *testing.T) {
	tests := []struct {
		name     string
		spec     nodes.Spec
		result   func(attempt int) (map[string]any, error)
		executed int
	}{
		{name: "output of a resendable effect", spec: notifySpec, executed: 1, result: func(int) (map[string]any, error) {
			return map[string]any{"text": "a\x00b"}, nil
		}},
		{name: "output of an effect that must not run twice", spec: notifyOnceSpec, executed: 1, result: func(int) (map[string]any, error) {
			return map[string]any{"text": "a\x00b"}, nil
		}},
		{name: "permanent error", spec: notifySpec, executed: 1, result: func(int) (map[string]any, error) {
			return nil, nodes.Permanent(errors.New("bad request: a\x00b"))
		}},
		{name: "transient error", spec: notifySpec, executed: 1, result: func(int) (map[string]any, error) {
			return nil, errors.New("bad gateway: a\x00b")
		}},
		{name: "transient error on the last attempt", spec: notifySpec, executed: 5, result: func(attempt int) (map[string]any, error) {
			if attempt < 5 {
				return nil, errUnavailable
			}
			return nil, errors.New("bad gateway: a\x00b")
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			h := setupWith(t, effectFunc(func(_ context.Context, call nodes.Call) (map[string]any, error) {
				calls.Add(1)
				return tt.result(call.Attempt)
			}))
			version := h.publishEffect(t, "ws-a", tt.spec.Type, "ops")
			h.runWorkers(t)
			id := h.start(t, "ws-a", version, `{}`)
			r := h.finished(t, "ws-a", id)

			step := r.State.Steps["notify"]
			if r.State.Status != kernel.RunFailed || step.Status != kernel.StepFailed || step.Error == nil {
				t.Fatalf("run = %+v, want failed on the notify step", r.State)
			}
			if msg := step.Error.Message; !strings.HasPrefix(msg, worker.ResultRejected) || !strings.Contains(msg, "SQLSTATE 22") {
				t.Errorf("notify step error = %q, want the rejection with the database error", msg)
			}
			got := h.attempts(t, id)
			if len(got) != tt.executed || got[len(got)-1].outcome != "failed" || got[len(got)-1].err != step.Error.Message {
				t.Errorf("attempts = %+v, want %d, the last failed with the step's error", got, tt.executed)
			}
			if j := h.notifyJob(t, id); j.status != "done" {
				t.Errorf("notify job = %+v, want done", j)
			}
			time.Sleep(50 * time.Millisecond)
			if n := int(calls.Load()); n != tt.executed {
				t.Errorf("effect executed %d times, want %d", n, tt.executed)
			}
		})
	}
}

func TestTheCrashLimitComesFromTheWorkerOptions(t *testing.T) {
	tests := []struct {
		name          string
		limit         int
		earlierClaims int
		want          kernel.RunStatus
	}{
		{name: "the default lets a fifth claim run", earlierClaims: 4, want: kernel.RunCompleted},
		{name: "the default stops the sixth", earlierClaims: 5, want: kernel.RunFailed},
		{name: "a configured limit replaces the default", limit: 10, earlierClaims: 5, want: kernel.RunCompleted},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := setup(t)
			version := h.publish(t, "ws-a")
			id := h.start(t, "ws-a", version, `{"data":{"amount":150}}`)
			if _, err := h.db.Exec(t.Context(), "UPDATE jobs SET lease_token = $2 WHERE run_id = $1", id, tt.earlierClaims); err != nil {
				t.Fatal(err)
			}

			h.runWorkersWith(t, WorkerOptions{Concurrency: 2, BatchSize: 2, Grace: time.Second, CrashLimit: tt.limit})
			if r := h.finished(t, "ws-a", id); r.State.Status != tt.want {
				t.Errorf("run = %+v, want %s", r.State, tt.want)
			}
		})
	}
}

func TestAnAttemptHasTheTimesOfItsStep(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)
	fx.next(t).release <- nil
	h.finished(t, "ws-a", id)

	var stepStarted, stepFinished, attemptStarted, attemptFinished time.Time
	err := h.db.QueryRow(t.Context(), `
		SELECT s.started_at, s.finished_at, a.started_at, a.finished_at
		FROM step_executions s JOIN step_attempts a ON a.run_id = s.run_id AND a.node_id = s.node_id
		WHERE s.run_id = $1 AND s.node_id = 'notify'`, id).Scan(&stepStarted, &stepFinished, &attemptStarted, &attemptFinished)
	if err != nil {
		t.Fatal(err)
	}
	if !attemptStarted.Equal(stepStarted) || !attemptFinished.Equal(stepFinished) {
		t.Errorf("attempt ran %s to %s, want the step's %s to %s", attemptStarted, attemptFinished, stepStarted, stepFinished)
	}
}

var errResetAfterSending = errors.New("connection reset after the message was sent")

func TestAnEffectThatMustNotRunTwiceAndReportsAnUncertainErrorGoesToTheDeadLetter(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishEffect(t, "ws-a", notifyOnceSpec.Type, "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	fx.next(t).release <- fmt.Errorf("send: %w", nodes.Uncertain(errResetAfterSending))
	r := h.finished(t, "ws-a", id)

	if want := `node "notify" failed: ` + worker.UncertainEffect; r.State.Status != kernel.RunFailed || r.State.Failure != want {
		t.Errorf("run = %+v, want failed with %q", r.State, want)
	}
	if step := r.State.Steps["notify"]; step.Status != kernel.StepFailed || step.Error == nil || step.Error.Message != worker.UncertainEffect {
		t.Errorf("notify step = %+v, want failed as an uncertain effect", step)
	}
	if j := h.notifyJob(t, id); j.status != "dead" || j.attempt != 1 || j.lastError == nil || *j.lastError != worker.UncertainEffect {
		t.Errorf("notify job = %+v, want dead on its only attempt with the uncertain effect", j)
	}
	want := "send: " + errResetAfterSending.Error()
	if got := h.attempts(t, id); len(got) != 1 || got[0].outcome != "uncertain" || got[0].err != want || got[0].open {
		t.Errorf("attempts = %+v, want one closed as uncertain with the executor's error", got)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)

	h.redrive(t, "ws-a", id)
	fx.next(t).release <- nil
	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Errorf("run = %+v, want completed after the redrive", r.State)
	}
}

func TestAResendableEffectThatReportsAnUncertainErrorIsRetried(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	fx.next(t).release <- nodes.Uncertain(errResetAfterSending)
	again := fx.next(t)
	again.release <- nil
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted || again.attempt != 2 {
		t.Errorf("run = %+v, second call on attempt %d; want completed on attempt 2", r.State, again.attempt)
	}
	if j := h.notifyJob(t, id); j.status != "done" || j.attempt != 2 {
		t.Errorf("notify job = %+v, want done on attempt 2", j)
	}
	if got := h.attempts(t, id); len(got) != 2 || got[0].outcome != "retry" || got[1].outcome != "completed" {
		t.Errorf("attempts = %+v, want a retry and a completed one", got)
	}
}
