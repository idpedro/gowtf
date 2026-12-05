package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/worker"
)

type workerQueue interface {
	Claim(ctx context.Context, limit int, lease time.Duration, now time.Time) ([]run.Job, error)
	ExtendLease(ctx context.Context, job run.Job, lease time.Duration) (bool, error)
	Release(ctx context.Context, job run.Job, delay time.Duration) (bool, error)
	Load(ctx context.Context, workspaceID, runID string) (run.Run, error)
	StartAttempt(ctx context.Context, job run.Job, started time.Time) error
	Commit(ctx context.Context, job run.Job, before, after kernel.RunState, cmds []kernel.Command) error
	Retry(ctx context.Context, job run.Job, delay time.Duration, lastError string, failedAt time.Time) error
	Bury(ctx context.Context, job run.Job, lastError string, before, after kernel.RunState, cmds []kernel.Command) error
	BuryUncertain(ctx context.Context, job run.Job, lastError, cause string, before, after kernel.RunState, cmds []kernel.Command) error
}

type stoppable struct {
	signal context.CancelFunc
	done   chan struct{}
	err    error
}

func (s *stoppable) stopped(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-s.done:
		if s.err != nil {
			t.Fatalf("worker: %v", s.err)
		}
	case <-time.After(within):
		t.Fatalf("worker did not stop within %s", within)
	}
}

func (s *stoppable) running(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
		t.Fatalf("worker stopped early: %v", s.err)
	default:
	}
}

func (h harness) stoppableWorker(t *testing.T, q workerQueue, grace time.Duration) *stoppable {
	t.Helper()
	signal, cancel := context.WithCancel(context.Background())
	if wrapped, ok := q.(*signalOnClaim); ok {
		wrapped.signal = cancel
	}
	opts := h.engine.workerOpts
	opts.Concurrency, opts.BatchSize, opts.Grace = 2, 2, grace
	w := worker.New(q, h.engine.versions, h.engine.nodes, h.engine.log, opts)

	s := &stoppable{signal: cancel, done: make(chan struct{})}
	go func() {
		s.err = w.Run(signal)
		close(s.done)
	}()
	t.Cleanup(func() {
		cancel()
		<-s.done
	})
	return s
}

func (h harness) jobOf(t *testing.T, runID, nodeID string) (status string, token int64) {
	t.Helper()
	q := "SELECT status, lease_token FROM jobs WHERE run_id = $1 AND node_id IS NULL"
	args := []any{runID}
	if nodeID != "" {
		q = "SELECT status, lease_token FROM jobs WHERE run_id = $1 AND node_id = $2"
		args = append(args, nodeID)
	}
	if err := h.db.QueryRow(t.Context(), q, args...).Scan(&status, &token); err != nil {
		t.Fatal(err)
	}
	return status, token
}

func (h harness) noJobRunning(t *testing.T) {
	t.Helper()
	if n := h.count(t, "SELECT count(*) FROM jobs WHERE status = 'running'"); n != 0 {
		t.Errorf("running jobs after the worker stopped = %d, want 0", n)
	}
}

func TestASignalLetsTheRunningStepFinishAndClaimsNothingNew(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	w := h.stoppableWorker(t, h.engine.runs, 5*time.Second)

	draining := h.start(t, "ws-a", version, `{}`)
	c := fx.next(t)

	w.signal()
	time.Sleep(50 * time.Millisecond)
	w.running(t)
	late := h.start(t, "ws-a", version, `{}`)
	time.Sleep(50 * time.Millisecond)

	c.release <- nil
	w.stopped(t, 5*time.Second)

	r, err := h.engine.runs.Load(t.Context(), "ws-a", draining)
	if err != nil {
		t.Fatal(err)
	}
	if r.State.Status != kernel.RunCompleted || r.State.Steps["notify"].Status != kernel.StepCompleted {
		t.Errorf("draining run = %+v, want completed with the notify step", r.State)
	}
	if status, token := h.jobOf(t, late, ""); status != "pending" || token != 0 {
		t.Errorf("job started after the signal: status %s, token %d; want pending and never claimed", status, token)
	}
	h.noJobRunning(t)
	fx.noMoreCalls(t)
}

func TestTheGracePeriodEndingReturnsTheJobForAnotherWorker(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	w := h.stoppableWorker(t, h.engine.runs, 100*time.Millisecond)

	id := h.start(t, "ws-a", version, `{}`)
	fx.next(t)

	w.signal()
	w.stopped(t, 5*time.Second)

	select {
	case <-fx.cancelled:
	default:
		t.Error("the effect was not interrupted when the grace period ended")
	}
	status, token := h.jobOf(t, id, "notify")
	if status != "pending" || token != 1 {
		t.Errorf("interrupted job: status %s, token %d; want pending with its single claim", status, token)
	}
	if n := h.count(t, "SELECT count(*) FROM step_executions WHERE run_id = $1 AND node_id = 'notify'", id); n != 0 {
		t.Errorf("notify steps = %d, want 0", n)
	}
	h.noJobRunning(t)

	h.runWorkers(t)
	fx.next(t).release <- nil
	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Errorf("run = %+v, want completed by the next worker", r.State)
	}
}

type signalOnClaim struct {
	*run.Store
	signal context.CancelFunc
	once   sync.Once
}

func (s *signalOnClaim) Claim(ctx context.Context, limit int, lease time.Duration, now time.Time) ([]run.Job, error) {
	jobs, err := s.Store.Claim(ctx, limit, lease, now)
	if len(jobs) > 0 {
		s.once.Do(s.signal)
	}
	return jobs, err
}

func TestAJobClaimedAsTheSignalArrivesGoesBackWithoutRunning(t *testing.T) {
	h := setup(t)
	version := h.publish(t, "ws-a")
	id := h.start(t, "ws-a", version, `{"data":{"amount":150}}`)

	w := h.stoppableWorker(t, &signalOnClaim{Store: h.engine.runs}, 5*time.Second)
	w.stopped(t, 5*time.Second)

	if status, token := h.jobOf(t, id, ""); status != "pending" || token != 1 {
		t.Errorf("start job: status %s, token %d; want pending after its one claim", status, token)
	}
	r, err := h.engine.runs.Load(t.Context(), "ws-a", id)
	if err != nil {
		t.Fatal(err)
	}
	if r.State.Status != kernel.RunPending || len(r.State.Steps) != 0 {
		t.Errorf("run = %+v, want untouched", r.State)
	}
}
