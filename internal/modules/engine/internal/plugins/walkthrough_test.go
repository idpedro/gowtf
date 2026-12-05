package plugins_test

import (
	"context"
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/plugins"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
	"github.com/idpedro/gowtf/internal/modules/nodes/end"
)

//go:embed testdata/order_fulfillment.json
var orderFulfillment []byte

type recipient struct {
	To string `json:"to"`
}

type stubEffect struct{}

func (stubEffect) Execute(context.Context, nodes.Call) (map[string]any, error) {
	return nil, nil
}

func effectSpec(typ string) nodes.Spec {
	return nodes.Spec{
		Type:        typ,
		Kind:        nodes.KindEffect,
		OnUncertain: nodes.Resend,
		ParseConfig: func(raw json.RawMessage) (any, error) {
			var r recipient
			err := json.Unmarshal(raw, &r)
			return r, err
		},
	}
}

func registry() *nodes.Registry {
	r := nodes.NewRegistry()
	r.RegisterCompute(condition.Spec, condition.Predicate{})
	r.RegisterEnd(end.Spec)
	r.RegisterEffect(effectSpec("http"), stubEffect{})
	r.RegisterEffect(effectSpec("send_mail"), stubEffect{})
	return r
}

func TestAdvanceDrivesARunToTheEnd(t *testing.T) {
	var raw kernel.Graph
	if err := json.Unmarshal(orderFulfillment, &raw); err != nil {
		t.Fatalf("decode graph: %v", err)
	}
	r := registry()
	g, err := plugins.Prepare(r, raw)
	if err != nil {
		t.Fatalf("prepare graph: %v", err)
	}
	k := plugins.Kernel(r)

	tests := []struct {
		name        string
		trigger     string
		outputs     map[string]string
		failures    map[string]string
		wantActions []string
		wantSteps   []string
		wantStatus  kernel.RunStatus
		wantFailure string
	}{
		{
			name:    "paid high value order notifies the customer",
			trigger: `{"data":{"order_id":"o-1","amount":250}}`,
			outputs: map[string]string{
				"fetch_order": `{"status":"paid"}`,
				"notify_vip":  `{"message_id":"m-1"}`,
			},
			wantActions: []string{"fetch_order", "notify_vip"},
			wantSteps:   []string{"fetch_order", "fulfilled", "is_paid", "is_vip", "notify_vip"},
			wantStatus:  kernel.RunCompleted,
		},
		{
			name:        "tagged low value order from a listed country is vip too",
			trigger:     `{"data":{"order_id":"o-5","amount":40,"tags":["new","vip"],"country":"PT"}}`,
			outputs:     map[string]string{"fetch_order": `{"status":"paid"}`},
			wantActions: []string{"fetch_order", "notify_vip"},
			wantSteps:   []string{"fetch_order", "fulfilled", "is_paid", "is_vip", "notify_vip"},
			wantStatus:  kernel.RunCompleted,
		},
		{
			name:        "paid low value order ends without notifying",
			trigger:     `{"data":{"order_id":"o-2","amount":40}}`,
			outputs:     map[string]string{"fetch_order": `{"status":"paid"}`},
			wantActions: []string{"fetch_order"},
			wantSteps:   []string{"fetch_order", "fulfilled", "is_paid", "is_vip"},
			wantStatus:  kernel.RunCompleted,
		},
		{
			name:    "unpaid order is cancelled",
			trigger: `{"data":{"order_id":"o-3","amount":250}}`,
			outputs: map[string]string{
				"fetch_order":  `{"status":"pending"}`,
				"cancel_order": `{}`,
			},
			wantActions: []string{"fetch_order", "cancel_order"},
			wantSteps:   []string{"cancel_order", "cancelled", "fetch_order", "is_paid"},
			wantStatus:  kernel.RunCompleted,
		},
		{
			name:        "failed action fails the run",
			trigger:     `{"data":{"order_id":"o-4","amount":250}}`,
			failures:    map[string]string{"fetch_order": "503 from shop"},
			wantActions: []string{"fetch_order"},
			wantSteps:   []string{"fetch_order"},
			wantStatus:  kernel.RunFailed,
			wantFailure: `node "fetch_order" failed: 503 from shop`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
			run := kernel.RunState{ID: "run-1", Status: kernel.RunPending, Trigger: json.RawMessage(tt.trigger)}

			run, cmds := k.Advance(g, run, kernel.StepResult{}, now)

			var actions []string
			for range 10 {
				if len(cmds) != 1 {
					t.Fatalf("got %d commands, want exactly 1: %#v", len(cmds), cmds)
				}
				action, ok := cmds[0].(kernel.RunAction)
				if !ok {
					break
				}
				actions = append(actions, action.NodeID)
				if want := "run-1:" + action.NodeID; action.IdempotencyKey != want {
					t.Errorf("idempotency key = %q, want %q", action.IdempotencyKey, want)
				}

				result := kernel.StepResult{NodeID: action.NodeID, Status: kernel.StepCompleted, Started: now}
				if out, ok := tt.outputs[action.NodeID]; ok {
					result.Output = json.RawMessage(out)
				}
				if msg, ok := tt.failures[action.NodeID]; ok {
					result.Status = kernel.StepFailed
					result.Error = &kernel.StepError{Message: msg}
				}
				now = now.Add(time.Second)
				result.Finished = now
				run, cmds = k.Advance(g, run, result, now)
			}

			if !slices.Equal(actions, tt.wantActions) {
				t.Errorf("actions = %v, want %v", actions, tt.wantActions)
			}
			if run.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q", run.Status, tt.wantStatus)
			}
			if run.Failure != tt.wantFailure {
				t.Errorf("failure = %q, want %q", run.Failure, tt.wantFailure)
			}
			if steps := slices.Sorted(maps.Keys(run.Steps)); !slices.Equal(steps, tt.wantSteps) {
				t.Errorf("steps = %v, want %v", steps, tt.wantSteps)
			}
			if !run.FinishedAt.Equal(now) {
				t.Errorf("finished at = %v, want %v", run.FinishedAt, now)
			}
			switch cmds[0].(type) {
			case kernel.Complete:
				if tt.wantStatus != kernel.RunCompleted {
					t.Errorf("got Complete, want status %q", tt.wantStatus)
				}
			case kernel.Fail:
				if tt.wantStatus != kernel.RunFailed {
					t.Errorf("got Fail, want status %q", tt.wantStatus)
				}
			default:
				t.Errorf("last command = %#v, want Complete or Fail", cmds[0])
			}
		})
	}
}
