package condition_test

import (
	"encoding/json"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel/condition"
)

var run = kernel.RunState{
	Trigger: json.RawMessage(`{"data":{"amount":250,"email":"a@b.test","tags":["vip","new"],"note":null}}`),
	Steps: map[string]kernel.StepResult{
		"fetch": {NodeID: "fetch", Status: kernel.StepCompleted, Output: json.RawMessage(`{"status":"paid","items":[{"sku":"x1"}]}`)},
		"empty": {NodeID: "empty", Status: kernel.StepCompleted},
	},
}

func check(t *testing.T, cfg condition.Config, r kernel.RunState) (bool, error) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("encode config: %v", err)
	}
	return condition.Node{}.Check(kernel.Node{ID: "c", Type: condition.Type, Kind: kernel.KindPure, Config: raw}, r)
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name    string
		cfg     condition.Config
		want    bool
		wantErr bool
	}{
		{name: "eq string in trigger", cfg: condition.Config{Path: "trigger.data.email", Op: condition.OpEq, Value: json.RawMessage(`"a@b.test"`)}, want: true},
		{name: "eq number", cfg: condition.Config{Path: "trigger.data.amount", Op: condition.OpEq, Value: json.RawMessage(`250`)}, want: true},
		{name: "eq mismatched types", cfg: condition.Config{Path: "trigger.data.amount", Op: condition.OpEq, Value: json.RawMessage(`"250"`)}, want: false},
		{name: "eq null", cfg: condition.Config{Path: "trigger.data.note", Op: condition.OpEq, Value: json.RawMessage(`null`)}, want: true},
		{name: "eq on missing path", cfg: condition.Config{Path: "trigger.data.missing", Op: condition.OpEq, Value: json.RawMessage(`null`)}, want: false},
		{name: "neq", cfg: condition.Config{Path: "steps.fetch.output.status", Op: condition.OpNeq, Value: json.RawMessage(`"paid"`)}, want: false},
		{name: "neq on missing path", cfg: condition.Config{Path: "steps.ghost.output.status", Op: condition.OpNeq, Value: json.RawMessage(`"paid"`)}, want: true},
		{name: "gt", cfg: condition.Config{Path: "trigger.data.amount", Op: condition.OpGt, Value: json.RawMessage(`100`)}, want: true},
		{name: "gte at the boundary", cfg: condition.Config{Path: "trigger.data.amount", Op: condition.OpGte, Value: json.RawMessage(`250`)}, want: true},
		{name: "lt", cfg: condition.Config{Path: "trigger.data.amount", Op: condition.OpLt, Value: json.RawMessage(`250`)}, want: false},
		{name: "lte at the boundary", cfg: condition.Config{Path: "trigger.data.amount", Op: condition.OpLte, Value: json.RawMessage(`250`)}, want: true},
		{name: "ordering on missing path", cfg: condition.Config{Path: "trigger.data.missing", Op: condition.OpGt, Value: json.RawMessage(`1`)}, want: false},
		{name: "array index", cfg: condition.Config{Path: "trigger.data.tags.0", Op: condition.OpEq, Value: json.RawMessage(`"vip"`)}, want: true},
		{name: "nested array of objects", cfg: condition.Config{Path: "steps.fetch.output.items.0.sku", Op: condition.OpEq, Value: json.RawMessage(`"x1"`)}, want: true},
		{name: "array index out of range", cfg: condition.Config{Path: "trigger.data.tags.5", Op: condition.OpExists}, want: false},
		{name: "step status", cfg: condition.Config{Path: "steps.fetch.status", Op: condition.OpEq, Value: json.RawMessage(`"completed"`)}, want: true},
		{name: "exists", cfg: condition.Config{Path: "trigger.data.email", Op: condition.OpExists}, want: true},
		{name: "exists on null value", cfg: condition.Config{Path: "trigger.data.note", Op: condition.OpExists}, want: true},
		{name: "exists through a scalar", cfg: condition.Config{Path: "trigger.data.amount.cents", Op: condition.OpExists}, want: false},
		{name: "exists on a step without output", cfg: condition.Config{Path: "steps.empty.output.x", Op: condition.OpExists}, want: false},
		{name: "exists on a step not run yet", cfg: condition.Config{Path: "steps.ghost.output", Op: condition.OpExists}, want: false},
		{name: "whole trigger exists", cfg: condition.Config{Path: "trigger", Op: condition.OpExists}, want: true},
		{name: "ordering on strings", cfg: condition.Config{Path: "trigger.data.email", Op: condition.OpGt, Value: json.RawMessage(`"a"`)}, wantErr: true},
		{name: "unknown root", cfg: condition.Config{Path: "env.x", Op: condition.OpExists}, wantErr: true},
		{name: "steps path too short", cfg: condition.Config{Path: "steps.fetch", Op: condition.OpExists}, wantErr: true},
		{name: "steps path with unknown field", cfg: condition.Config{Path: "steps.fetch.input", Op: condition.OpExists}, wantErr: true},
		{name: "unknown operator", cfg: condition.Config{Path: "trigger.data.amount", Op: "like", Value: json.RawMessage(`1`)}, wantErr: true},
		{name: "missing value", cfg: condition.Config{Path: "trigger.data.amount", Op: condition.OpEq}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := check(t, tt.cfg, run)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckRejectsInvalidConfig(t *testing.T) {
	_, err := condition.Node{}.Check(kernel.Node{ID: "c", Config: json.RawMessage(`{not json`)}, run)
	if err == nil {
		t.Fatal("want an error for an undecodable config")
	}
}

func TestCheckRejectsInvalidTrigger(t *testing.T) {
	_, err := check(t, condition.Config{Path: "trigger.x", Op: condition.OpExists}, kernel.RunState{Trigger: json.RawMessage(`{not json`)})
	if err == nil {
		t.Fatal("want an error for an undecodable trigger")
	}
}
