package engine

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/worker"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
	"github.com/idpedro/gowtf/internal/modules/nodes/trigger"
	"github.com/idpedro/gowtf/internal/modules/workflows"
)

func (h harness) publishSignup(t *testing.T, workspaceID string) string {
	t.Helper()
	v, err := h.workflows.Publish(t.Context(), workspaceID, workflows.Definition{
		Nodes: []workflows.Node{
			{ID: "signed_up", Type: "trigger", Config: json.RawMessage(`{"event":"com.acme.user.signed_up"}`)},
			{ID: "crm", Type: notifySpec.Type, Config: json.RawMessage(`{"to":"crm"}`)},
			{ID: "notify", Type: notifySpec.Type, Config: json.RawMessage(`{"to":"ops"}`)},
			{ID: "done", Type: "end"},
		},
		Edges: []workflows.Edge{{From: "signed_up", To: "crm"}, {From: "crm", To: "notify"}, {From: "notify", To: "done"}},
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	return v.ID
}

func (h harness) exhaust(t *testing.T, fx *effect, workspaceID, runID string) run.Run {
	t.Helper()
	for range h.engine.workerOpts.Retry.MaxAttempts {
		c := fx.next(t)
		if c.to != "ops" {
			t.Fatalf("effect called for %q, want ops", c.to)
		}
		c.release <- errUnavailable
	}
	r := h.finished(t, workspaceID, runID)
	if r.State.Status != kernel.RunFailed {
		t.Fatalf("run = %+v, want failed after the last attempt", r.State)
	}
	if j := h.notifyJob(t, runID); j.status != "dead" {
		t.Fatalf("notify job = %+v, want dead", j)
	}
	return r
}

func (h harness) redrive(t *testing.T, workspaceID, runID string) {
	t.Helper()
	node, err := h.operator.Redrive(t.Context(), workspaceID, runID)
	if err != nil || node != "notify" {
		t.Fatalf("redrive = %q, %v; want notify", node, err)
	}
}

func (h harness) redrivenSignup(t *testing.T, fx *effect) string {
	t.Helper()
	version := h.publishSignup(t, "ws-a")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)
	if c := fx.next(t); c.to != "crm" {
		t.Fatalf("effect called for %q, want crm first", c.to)
	} else {
		c.release <- nil
	}
	h.exhaust(t, fx, "ws-a", id)

	h.redrive(t, "ws-a", id)
	c := fx.next(t)
	if c.to != "ops" || c.attempt != 1 {
		t.Fatalf("call after the redrive = %+v, want ops on attempt 1 of a new series", c)
	}
	c.release <- errUnavailable
	if c := fx.next(t); c.to != "ops" || c.attempt != 2 {
		t.Fatalf("call after a failure in the redrive = %+v, want ops on attempt 2", c)
	} else {
		c.release <- nil
	}
	return id
}

func TestARedriveRunsTheFailedStepAgainWithANewSeriesOfAttemptsAndNotTheStepsBefore(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	id := h.redrivenSignup(t, fx)
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted || r.State.Failure != "" {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	for _, node := range []string{"crm", "notify", "done"} {
		if step := r.State.Steps[node]; step.Status != kernel.StepCompleted {
			t.Errorf("%s step = %+v, want completed", node, step)
		}
	}
	if n := h.count(t, "SELECT count(*) FROM step_executions WHERE run_id = $1 AND node_id = 'crm'", id); n != 1 {
		t.Errorf("crm steps = %d, want the one from before the redrive", n)
	}
	if j := h.notifyJob(t, id); j.status != "done" || j.attempt != 2 {
		t.Errorf("notify job = %+v, want done on attempt 2 of the redrive", j)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestTheAttemptsOfARedrivenStepKeepTheFailedOnesAndMarkTheRedriveAsManual(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	id := h.redrivenSignup(t, fx)
	h.finished(t, "ws-a", id)

	got := h.attempts(t, id)
	want := []attemptRow{
		{attempt: 1, outcome: "retry", err: errUnavailable.Error()},
		{attempt: 2, outcome: "retry", err: errUnavailable.Error()},
		{attempt: 3, outcome: "retry", err: errUnavailable.Error()},
		{attempt: 4, outcome: "retry", err: errUnavailable.Error()},
		{attempt: 5, outcome: "failed", err: errUnavailable.Error()},
		{attempt: 1, outcome: "retry", err: errUnavailable.Error(), redrive: 1},
		{attempt: 2, outcome: "completed", redrive: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("attempts = %+v, want %d", got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.attempt != w.attempt || g.outcome != w.outcome || g.err != w.err || g.redrive != w.redrive || g.open {
			t.Errorf("attempt %d = %+v, want %+v", i+1, g, w)
		}
	}
	steps := "SELECT count(*) FROM step_executions WHERE run_id = $1 AND node_id = 'notify' AND status = $2 AND redrive = $3"
	if n := h.count(t, steps, id, "failed", 0); n != 1 {
		t.Errorf("failed notify steps = %d, want the one before the redrive", n)
	}
	if n := h.count(t, steps, id, "completed", 1); n != 1 {
		t.Errorf("completed notify steps of the redrive = %d, want 1", n)
	}
}

func TestARedriveRunsAnUncertainEffectThatMustNotRunTwice(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishEffect(t, "ws-a", notifyOnceSpec.Type, "ops")
	h.dyingWorker(t, "first", 1)
	id := h.start(t, "ws-a", version, `{}`)
	h.crash(t, fx)
	h.worker(t, "second", time.Minute)
	r := h.finished(t, "ws-a", id)
	if step := r.State.Steps["notify"]; step.Error == nil || step.Error.Message != worker.UncertainEffect {
		t.Fatalf("notify step = %+v, want failed as an uncertain effect", step)
	}

	h.redrive(t, "ws-a", id)
	c := fx.next(t)
	c.release <- nil
	r = h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	got := h.attempts(t, id)
	if len(got) != 2 || got[0].outcome != "uncertain" || got[0].redrive != 0 || got[1].outcome != "completed" || got[1].redrive != 1 {
		t.Errorf("attempts = %+v, want the uncertain one and the completed one of the redrive", got)
	}
}

func TestARedriveRunsAJobTheCrashLimitBuried(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.dyingWorker(t, "crashing", 8)
	id := h.start(t, "ws-a", version, `{}`)
	for range h.engine.workerOpts.CrashLimit {
		h.crash(t, fx)
	}
	reason := worker.CrashReason(run.Job{NodeID: "notify"}, int64(h.engine.workerOpts.CrashLimit+1))
	if r := h.finished(t, "ws-a", id); r.State.Steps["notify"].Error == nil || r.State.Steps["notify"].Error.Message != reason {
		t.Fatalf("run = %+v, want failed by the crash limit", r.State)
	}

	h.redrive(t, "ws-a", id)
	c := fx.next(t)
	if c.attempt != 1 {
		t.Errorf("call after the redrive reported attempt %d, want 1", c.attempt)
	}
	c.release <- nil

	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	if got := h.attempts(t, id); got[len(got)-1].outcome != "completed" || got[len(got)-1].redrive != 1 {
		t.Errorf("attempts = %+v, want the last one completed by the redrive", got)
	}
}

func (h harness) snapshot(t *testing.T) string {
	t.Helper()
	var s string
	err := h.db.QueryRow(t.Context(), `
		SELECT concat_ws(' | ',
			(SELECT json_agg(json_build_array(id, status, current_node, failure, finished_at) ORDER BY id) FROM runs),
			(SELECT json_agg(json_build_array(id, status, run_at, attempt, lease_token, released, redrive, redrive_token, last_error) ORDER BY id) FROM jobs),
			(SELECT count(*) FROM step_executions),
			(SELECT count(*) FROM step_attempts))`).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestOnlyARunThatGaveUpOnAStepCanBeRedriven(t *testing.T) {
	failWith := func(result error) func(t *testing.T) (harness, string, string) {
		return func(t *testing.T) (harness, string, string) {
			fx := newEffect()
			h := setupWith(t, fx)
			version := h.publishNotify(t, "ws-a", "ops")
			h.runWorkers(t)
			id := h.start(t, "ws-a", version, `{}`)
			fx.next(t).release <- result
			h.finished(t, "ws-a", id)
			return h, "ws-a", id
		}
	}
	tests := []struct {
		name    string
		prepare func(t *testing.T) (h harness, workspaceID, runID string)
		want    error
		cause   error
	}{
		{name: "completed", prepare: failWith(nil), want: ErrRunNotFailed},
		{name: "in progress", want: ErrRunNotFailed, prepare: func(t *testing.T) (harness, string, string) {
			fx := newEffect()
			h := setupWith(t, fx)
			version := h.publishNotify(t, "ws-a", "ops")
			h.runWorkers(t)
			id := h.start(t, "ws-a", version, `{}`)
			c := fx.next(t)
			t.Cleanup(func() { c.release <- nil })
			return h, "ws-a", id
		}},
		{name: "another workspace", want: ErrRunNotFound, prepare: func(t *testing.T) (harness, string, string) {
			fx := newEffect()
			h := setupWith(t, fx)
			version := h.publishNotify(t, "ws-a", "ops")
			h.runWorkers(t)
			id := h.start(t, "ws-a", version, `{}`)
			h.exhaust(t, fx, "ws-a", id)
			return h, "ws-b", id
		}},
		{name: "nonexistent", want: ErrRunNotFound, prepare: func(t *testing.T) (harness, string, string) {
			return setup(t), "ws-a", "00000000-0000-0000-0000-000000000000"
		}},
		{name: "not a run id", want: ErrRunNotFound, prepare: func(t *testing.T) (harness, string, string) {
			return setup(t), "ws-a", "not-a-uuid"
		}},
		{name: "failed with a permanent error", prepare: failWith(nodes.Permanent(errors.New("invalid address"))), want: ErrNotRedrivable, cause: run.ErrNotDead},
		{name: "failed on a version that cannot run", want: ErrNotRedrivable, cause: run.ErrNotDead, prepare: func(t *testing.T) (harness, string, string) {
			h := setup(t)
			h.runWorkers(t)
			id := h.start(t, "ws-a", "00000000-0000-0000-0000-000000000000", `{}`)
			h.finished(t, "ws-a", id)
			return h, "ws-a", id
		}},
		{name: "failed on a result the database rejects", want: ErrNotRedrivable, cause: run.ErrNotDead, prepare: func(t *testing.T) (harness, string, string) {
			h := setupWith(t, effectFunc(func(context.Context, nodes.Call) (map[string]any, error) {
				return map[string]any{"text": "a\x00b"}, nil
			}))
			version := h.publishNotify(t, "ws-a", "ops")
			h.runWorkers(t)
			id := h.start(t, "ws-a", version, `{}`)
			h.finished(t, "ws-a", id)
			return h, "ws-a", id
		}},
		{name: "start buried by the crash limit before reaching a node", want: ErrNotRedrivable, cause: kernel.ErrNotFailedOnNode, prepare: func(t *testing.T) (harness, string, string) {
			h := setup(t)
			version := h.publish(t, "ws-a")
			id := h.start(t, "ws-a", version, `{"data":{"amount":150}}`)
			if _, err := h.db.Exec(t.Context(), "UPDATE jobs SET lease_token = $2 WHERE run_id = $1", id, h.engine.workerOpts.CrashLimit); err != nil {
				t.Fatal(err)
			}
			h.runWorkers(t)
			h.finished(t, "ws-a", id)
			if status, _ := h.jobOf(t, id, ""); status != "dead" {
				t.Fatalf("start job = %s, want dead", status)
			}
			return h, "ws-a", id
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, workspaceID, runID := tt.prepare(t)
			before := h.snapshot(t)

			node, err := h.operator.Redrive(t.Context(), workspaceID, runID)
			if !errors.Is(err, tt.want) || node != "" {
				t.Errorf("redrive = %q, %v; want %v", node, err, tt.want)
			}
			if tt.cause != nil && !errors.Is(err, tt.cause) {
				t.Errorf("redrive: err = %v, want the cause %v in the chain", err, tt.cause)
			}
			if after := h.snapshot(t); after != before {
				t.Errorf("a refused redrive changed the database:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

func (h harness) waitBlockedBy(t *testing.T, pid, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if h.count(t, `
			WITH direct AS (SELECT pid FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid)))
			SELECT count(*) FROM pg_stat_activity WHERE pg_blocking_pids(pid) && (ARRAY(SELECT pid FROM direct) || $1::int)`, pid) == n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%d sessions were not blocked by session %d", n, pid)
}

func TestTwoRedrivesAtTheSameTimeReopenTheRunOnce(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.runWorkers(t)
	id := h.start(t, "ws-a", version, `{}`)
	h.exhaust(t, fx, "ws-a", id)

	ctx := context.Background()
	lock, err := h.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx) }()
	var holder int
	if err := lock.QueryRow(ctx, "SELECT pg_backend_pid() FROM runs WHERE id = $1 FOR UPDATE", id).Scan(&holder); err != nil {
		t.Fatal(err)
	}

	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := h.operator.Redrive(ctx, "ws-a", id)
			results <- err
		}()
	}
	h.waitBlockedBy(t, holder, 2)
	if err := lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	won := 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			won++
		case !errors.Is(err, ErrRunNotFailed):
			t.Errorf("losing redrive: err = %v, want ErrRunNotFailed", err)
		}
	}
	if won != 1 {
		t.Fatalf("%d redrives won, want 1", won)
	}
	if n := h.count(t, "SELECT redrive FROM jobs WHERE run_id = $1 AND node_id = 'notify'", id); n != 1 {
		t.Errorf("notify job redriven %d times, want 1", n)
	}
	fx.next(t).release <- nil
	if r := h.finished(t, "ws-a", id); r.State.Status != kernel.RunCompleted {
		t.Fatalf("run = %+v, want completed", r.State)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestARedrivenEffectThatMustNotRunTwiceFailsAgainWhenItsWorkerDiesAgain(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishEffect(t, "ws-a", notifyOnceSpec.Type, "ops")
	h.dyingWorker(t, "crashing", 8)
	id := h.start(t, "ws-a", version, `{}`)
	h.crash(t, fx)
	if r := h.finished(t, "ws-a", id); r.State.Steps["notify"].Error == nil || r.State.Steps["notify"].Error.Message != worker.UncertainEffect {
		t.Fatalf("run = %+v, want failed as an uncertain effect", r.State)
	}

	h.redrive(t, "ws-a", id)
	h.crash(t, fx)
	r := h.finished(t, "ws-a", id)

	if step := r.State.Steps["notify"]; r.State.Status != kernel.RunFailed || step.Error == nil || step.Error.Message != worker.UncertainEffect {
		t.Fatalf("run = %+v, want failed again as an uncertain effect", r.State)
	}
	if j := h.notifyJob(t, id); j.status != "dead" || j.lastError == nil || *j.lastError != worker.UncertainEffect {
		t.Errorf("notify job = %+v, want dead again with the uncertain effect", j)
	}
	got := h.attempts(t, id)
	if len(got) != 2 || got[1].outcome != "uncertain" || got[1].redrive != 1 {
		t.Errorf("attempts = %+v, want the attempt of the redrive closed as uncertain", got)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestARedrivenJobThatKeepsCrashingTheWorkerIsBuriedAgainAfterTheCrashLimit(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	h.dyingWorker(t, "crashing", 16)
	id := h.start(t, "ws-a", version, `{}`)
	limit := h.engine.workerOpts.CrashLimit
	for range limit {
		h.crash(t, fx)
	}
	h.finished(t, "ws-a", id)

	h.redrive(t, "ws-a", id)
	for range limit {
		h.crash(t, fx)
	}
	r := h.finished(t, "ws-a", id)

	reason := worker.CrashReason(run.Job{NodeID: "notify"}, int64(limit+1))
	if step := r.State.Steps["notify"]; r.State.Status != kernel.RunFailed || step.Error == nil || step.Error.Message != reason {
		t.Fatalf("run = %+v, want failed again by the crash limit with %q", r.State, reason)
	}
	if j := h.notifyJob(t, id); j.status != "dead" || j.lastError == nil || *j.lastError != reason {
		t.Errorf("notify job = %+v, want dead again with %q", j, reason)
	}
	if n := h.count(t, "SELECT count(*) FROM step_attempts WHERE run_id = $1 AND redrive = 1 AND outcome = 'uncertain'", id); n != limit {
		t.Errorf("uncertain attempts of the redrive = %d, want %d", n, limit)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}

func TestAReopenedRunThatAbortsDoesNotShowTheFailedStepOfTheOldSeries(t *testing.T) {
	fx := newEffect()
	h := setupWith(t, fx)
	version := h.publishNotify(t, "ws-a", "ops")
	w := h.stoppableWorker(t, h.engine.runs, time.Second)
	id := h.start(t, "ws-a", version, `{}`)
	gaveUp := h.exhaust(t, fx, "ws-a", id)
	w.signal()
	w.stopped(t, 5*time.Second)

	h.redrive(t, "ws-a", id)
	withoutNotify := nodes.NewRegistry()
	withoutNotify.RegisterTrigger(trigger.Spec)
	withoutNotify.RegisterEnd(end.Spec)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- worker.New(h.engine.runs, h.engine.versions, withoutNotify, h.engine.log, h.engine.workerOpts).Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("worker: %v", err)
		}
	})
	r := h.finished(t, "ws-a", id)

	if r.State.Status != kernel.RunFailed || r.State.Failure == "" || r.State.Failure == gaveUp.State.Failure {
		t.Fatalf("run = %+v, want failed because the version cannot run anymore", r.State)
	}
	if step, ok := r.State.Steps["notify"]; ok {
		t.Errorf("notify step = %+v, want none: the failed step belongs to the series before the redrive", step)
	}
	time.Sleep(50 * time.Millisecond)
	fx.noMoreCalls(t)
}
