package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/plugins"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/nodes"
)

type attemptsOnly struct{ queue }

func (attemptsOnly) StartAttempt(context.Context, run.Job, time.Time) error { return nil }

func (attemptsOnly) ExtendLease(context.Context, run.Job, time.Duration) (bool, error) {
	return true, nil
}

type executorFunc func(context.Context, nodes.Call) (map[string]any, error)

func (f executorFunc) Execute(ctx context.Context, call nodes.Call) (map[string]any, error) {
	return f(ctx, call)
}

type fixture struct {
	worker *Worker
	graph  kernel.Graph
	state  kernel.RunState
	job    run.Job
}

func newFixture(t *testing.T, rule nodes.UncertainRule, exec nodes.Executor, clock func() time.Time) fixture {
	t.Helper()
	reg := nodes.NewRegistry()
	reg.RegisterEffect(nodes.Spec{
		Type:        "notify",
		Kind:        nodes.KindEffect,
		OnUncertain: rule,
		ParseConfig: func(json.RawMessage) (any, error) { return struct{}{}, nil },
	}, exec)
	g, err := plugins.Prepare(reg, kernel.Graph{
		Start: "notify",
		Nodes: []kernel.Node{{ID: "notify", Type: "notify", Kind: kernel.KindEffect, Config: json.RawMessage(`{}`)}},
	})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	opts := DefaultOptions()
	opts.Lease = time.Hour
	w := New(attemptsOnly{}, nil, reg, slog.New(slog.DiscardHandler), opts)
	w.now = clock
	state, _ := w.kernel.Advance(g, kernel.RunState{ID: "run-1", Status: kernel.RunPending}, kernel.StepResult{}, clock())
	if !state.Awaits("notify") {
		t.Fatalf("state = %+v, want it waiting for notify", state)
	}
	return fixture{worker: w, graph: g, state: state, job: run.Job{ID: "job-1", RunID: "run-1", NodeID: "notify", LeaseToken: 1, Attempt: 1}}
}

func (f fixture) advance(t *testing.T) outcome {
	t.Helper()
	out, err := f.worker.advance(t.Context(), f.job, f.graph, f.state)
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	return out
}

func failing(err error) nodes.Executor {
	return executorFunc(func(context.Context, nodes.Call) (map[string]any, error) { return nil, err })
}

func TestTheExecutorErrorAndTheNodeRuleDecideTheOutcome(t *testing.T) {
	cause := errors.New("connection reset after the message")
	errs := []struct {
		name string
		err  error
		kind attemptKind
	}{
		{name: "plain", err: cause, kind: transient},
		{name: "permanent", err: nodes.Permanent(cause), kind: permanent},
		{name: "uncertain", err: nodes.Uncertain(cause), kind: uncertain},
		{name: "permanent around uncertain", err: nodes.Permanent(nodes.Uncertain(cause)), kind: uncertain},
		{name: "uncertain around permanent", err: nodes.Uncertain(nodes.Permanent(cause)), kind: uncertain},
		{name: "wrapped permanent around uncertain", err: fmt.Errorf("send: %w", nodes.Permanent(fmt.Errorf("data: %w", nodes.Uncertain(cause)))), kind: uncertain},
	}
	want := map[nodes.UncertainRule]map[attemptKind]string{
		nodes.Fail:   {transient: "retry", permanent: "failed", uncertain: "buried uncertain"},
		nodes.Resend: {transient: "retry", permanent: "failed", uncertain: "retry"},
	}
	for _, rule := range []nodes.UncertainRule{nodes.Fail, nodes.Resend} {
		for _, e := range errs {
			t.Run(fmt.Sprintf("%s on %v", e.name, rule), func(t *testing.T) {
				if got := classify(e.err); got != e.kind {
					t.Fatalf("classify = %v, want %v", got, e.kind)
				}
				f := newFixture(t, rule, failing(e.err), time.Now)

				out := f.advance(t)

				if got := outcomeName(t, out); got != want[rule][e.kind] {
					t.Errorf("outcome = %s, want %s", got, want[rule][e.kind])
				}
			})
		}
	}
}

func outcomeName(t *testing.T, out outcome) string {
	t.Helper()
	switch o := out.(type) {
	case retry:
		return "retry"
	case buriedUncertain:
		if step := o.after.Steps["notify"]; step.Error == nil || step.Error.Message != UncertainEffect || o.after.Status != kernel.RunFailed {
			t.Errorf("buried uncertain with step %+v and run %s, want the uncertain effect failing the run", step, o.after.Status)
		}
		return "buried uncertain"
	case advanced:
		if step := o.after.Steps["notify"]; step.Status == kernel.StepFailed && o.after.Status == kernel.RunFailed {
			return "failed"
		}
		return fmt.Sprintf("advanced to %s", o.after.Status)
	}
	return fmt.Sprintf("%T", out)
}
