package engine

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/nodes"
)

var errUnavailable = errors.New("service unavailable")

type jobRow struct {
	status    string
	attempt   int
	lastError *string
	waits     time.Duration
}

func (h harness) notifyJob(t *testing.T, runID string) jobRow {
	t.Helper()
	var (
		j  jobRow
		ms int64
	)
	err := h.db.QueryRow(t.Context(), `
		SELECT status, attempt, last_error, (extract(epoch FROM run_at - now()) * 1000)::bigint
		FROM jobs WHERE run_id = $1 AND node_id = 'notify'`, runID).Scan(&j.status, &j.attempt, &j.lastError, &ms)
	if err != nil {
		t.Fatal(err)
	}
	j.waits = time.Duration(ms) * time.Millisecond
	return j
}

func (h harness) rescheduled(t *testing.T, runID string, attempt int) jobRow {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j := h.notifyJob(t, runID); j.status == "pending" && j.attempt == attempt {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the notify job of run %s was not rescheduled for attempt %d", runID, attempt)
	return jobRow{}
}

func TestATransientFailureIsRetriedUntilTheStepSucceeds(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	fx.next(t).release <- errUnavailable
	fx.next(t).release <- errUnavailable
	fx.next(t).release <- nil
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	if n := h.count(t, "SELECT count(*) FROM step_executions WHERE run_id = $1 AND node_id = 'notify'", id); n != 1 {
		t.Errorf("notify steps = %d, want 1", n)
	}
	if step := r.State.Steps["notify"]; step.Status != kernel.StepCompleted || step.Error != nil {
		t.Errorf("notify step = %+v, want completed without an error", step)
	}
	if j := h.notifyJob(t, id); j.status != "done" || j.attempt != 3 {
		t.Errorf("notify job = %+v, want done on attempt 3", j)
	}
	fx.noMoreCalls(t)
}

func TestAPermanentFailureFailsTheRunWithoutARetry(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	fx.next(t).release <- nodes.Permanent(errors.New("invalid address"))
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed || !strings.Contains(r.State.Failure, "invalid address") {
		t.Errorf("run = %+v, want failed with the effect's error", r.State)
	}
	step := r.State.Steps["notify"]
	if step.Status != kernel.StepFailed || step.Error == nil || step.Error.Message != "invalid address" {
		t.Errorf("notify step = %+v", step)
	}
	if j := h.notifyJob(t, id); j.status != "done" || j.attempt != 1 {
		t.Errorf("notify job = %+v, want done on its only attempt", j)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestExhaustedAttemptsMoveTheJobToTheDeadLetterAndFailTheRun(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	for attempt := 1; attempt <= 5; attempt++ {
		c := fx.next(t)
		if c.attempt != attempt {
			t.Fatalf("call %d reported attempt %d", attempt, c.attempt)
		}
		c.release <- errUnavailable
	}
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed ||
		!strings.Contains(r.State.Failure, "5 attempts") || !strings.Contains(r.State.Failure, errUnavailable.Error()) {
		t.Errorf("run = %+v, want failed after 5 attempts with the last error", r.State)
	}
	if step := r.State.Steps["notify"]; step.Status != kernel.StepFailed {
		t.Errorf("notify step = %+v, want failed", step)
	}
	j := h.notifyJob(t, id)
	if j.status != "dead" || j.attempt != 5 || j.lastError == nil || *j.lastError != errUnavailable.Error() {
		t.Errorf("notify job = %+v, want dead on attempt 5 with the last error", j)
	}
	h.logs.waitFor(t, "dead letter", "attempt=5")
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestTheRetryWaitsTheBackoffOfItsAttemptAndNeverMoreThanTheCap(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	h.engine.workerOpts.Retry.Base, h.engine.workerOpts.Retry.Cap = time.Hour, 3*time.Hour
	h.engine.workerOpts.Retry.Draw = func(ceiling time.Duration) time.Duration { return ceiling }
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	for _, tt := range []struct {
		attempt int
		wait    time.Duration
	}{{1, time.Hour}, {2, 2 * time.Hour}, {3, 3 * time.Hour}, {4, 3 * time.Hour}} {
		c := fx.next(t)
		if c.attempt != tt.attempt {
			t.Fatalf("call reported attempt %d, want %d", c.attempt, tt.attempt)
		}
		c.release <- errUnavailable

		j := h.rescheduled(t, id, tt.attempt+1)
		if j.waits > tt.wait || j.waits < tt.wait-5*time.Second {
			t.Errorf("after attempt %d the job runs again in %s, want %s", tt.attempt, j.waits, tt.wait)
		}
		time.Sleep(50 * time.Millisecond)
		fx.noMoreCalls(t)

		if _, err := h.db.Exec(t.Context(), "UPDATE jobs SET run_at = now() WHERE run_id = $1 AND node_id = 'notify'", id); err != nil {
			t.Fatal(err)
		}
	}
	fx.next(t).release <- nil
	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Errorf("run = %+v, want completed on the fifth attempt", r.State)
	}
}

func TestEveryAttemptSendsTheSameIdempotencyKeyAndItsNumber(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)

	var calls []call
	for _, err := range []error{errUnavailable, errUnavailable, nil} {
		c := fx.next(t)
		calls = append(calls, c)
		c.release <- err
	}
	h.finished(t, "ws-a", id)

	for i, c := range calls {
		if c.key != id+":notify" {
			t.Errorf("call %d sent key %q, want %q", i+1, c.key, id+":notify")
		}
		if c.attempt != i+1 {
			t.Errorf("call %d reported attempt %d, want %d", i+1, c.attempt, i+1)
		}
	}
}

func TestShutdownDoesNotSpendAnAttempt(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	w := h.stoppableWorker(t, h.engine.runs, 100*time.Millisecond)
	id := h.start(t, "ws-a", version, `{}`)

	fx.next(t).release <- errUnavailable
	if c := fx.next(t); c.attempt != 2 {
		t.Fatalf("second call reported attempt %d, want 2", c.attempt)
	}
	w.signal()
	w.stopped(t, 5*time.Second)

	if j := h.notifyJob(t, id); j.status != "pending" || j.attempt != 2 {
		t.Errorf("interrupted job = %+v, want pending, still on attempt 2", j)
	}

	h.runWorkers(t)
	c := fx.next(t)
	if c.attempt != 2 {
		t.Errorf("the next worker reported attempt %d, want 2", c.attempt)
	}
	c.release <- nil
	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Errorf("run = %+v, want completed", r.State)
	}
}

func TestAWorkerThatLostItsJobCannotRescheduleIt(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")

	h.worker(t, "first", time.Minute)
	id := h.start(t, "ws-a", version, `{}`)
	paused := fx.next(t)

	h.expireLeases(t)
	h.worker(t, "second", time.Minute)
	fx.next(t).release <- nil
	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v", r.State)
	}

	paused.release <- errUnavailable
	h.logs.waitFor(t, "lease lost", "worker=first")

	if j := h.notifyJob(t, id); j.status != "done" || j.attempt != 1 || j.lastError != nil {
		t.Errorf("notify job = %+v, want it done as the second worker left it", j)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}
