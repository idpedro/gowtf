package condition_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/nodes/condition"
)

var run = nodes.Run{
	Trigger: json.RawMessage(`{"data":{"amount":250,"email":"a@b.test","tags":["vip","new"],"note":null,"country":"BR"}}`),
	Steps: map[string]nodes.Step{
		"fetch": {Status: "completed", Output: json.RawMessage(`{"status":"paid","items":[{"sku":"x1"}]}`)},
		"empty": {Status: "completed"},
	},
}

func check(t *testing.T, cfg string, r nodes.Run) (bool, error) {
	t.Helper()
	expr, err := condition.Spec.ParseConfig(json.RawMessage(cfg))
	if err != nil {
		t.Fatalf("parse %s: %v", cfg, err)
	}
	return condition.Predicate{}.Check(expr, r)
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name    string
		cfg     string
		want    bool
		wantErr string
	}{
		{name: "eq string in trigger", cfg: `{"path":"trigger.data.email","op":"eq","value":"a@b.test"}`, want: true},
		{name: "eq number", cfg: `{"path":"trigger.data.amount","op":"eq","value":250}`, want: true},
		{name: "eq mismatched types", cfg: `{"path":"trigger.data.amount","op":"eq","value":"250"}`, want: false},
		{name: "eq null", cfg: `{"path":"trigger.data.note","op":"eq","value":null}`, want: true},
		{name: "eq on missing path", cfg: `{"path":"trigger.data.missing","op":"eq","value":null}`, want: false},
		{name: "neq", cfg: `{"path":"steps.fetch.output.status","op":"neq","value":"paid"}`, want: false},
		{name: "neq on missing path", cfg: `{"path":"steps.ghost.output.status","op":"neq","value":"paid"}`, want: true},
		{name: "gt", cfg: `{"path":"trigger.data.amount","op":"gt","value":100}`, want: true},
		{name: "gte at the boundary", cfg: `{"path":"trigger.data.amount","op":"gte","value":250}`, want: true},
		{name: "lt", cfg: `{"path":"trigger.data.amount","op":"lt","value":250}`, want: false},
		{name: "lte at the boundary", cfg: `{"path":"trigger.data.amount","op":"lte","value":250}`, want: true},
		{name: "ordering on missing path", cfg: `{"path":"trigger.data.missing","op":"gt","value":1}`, want: false},
		{name: "contains in a string", cfg: `{"path":"trigger.data.email","op":"contains","value":"@b."}`, want: true},
		{name: "contains in a list", cfg: `{"path":"trigger.data.tags","op":"contains","value":"vip"}`, want: true},
		{name: "contains missing from a list", cfg: `{"path":"trigger.data.tags","op":"contains","value":"old"}`, want: false},
		{name: "contains on missing path", cfg: `{"path":"trigger.data.missing","op":"contains","value":"x"}`, want: false},
		{name: "in", cfg: `{"path":"trigger.data.country","op":"in","value":["PT","BR"]}`, want: true},
		{name: "in without a match", cfg: `{"path":"trigger.data.country","op":"in","value":["PT"]}`, want: false},
		{name: "in on missing path", cfg: `{"path":"trigger.data.missing","op":"in","value":[null]}`, want: false},
		{name: "array index", cfg: `{"path":"trigger.data.tags.0","op":"eq","value":"vip"}`, want: true},
		{name: "nested array of objects", cfg: `{"path":"steps.fetch.output.items.0.sku","op":"eq","value":"x1"}`, want: true},
		{name: "array index out of range", cfg: `{"path":"trigger.data.tags.5","op":"exists"}`, want: false},
		{name: "step status", cfg: `{"path":"steps.fetch.status","op":"eq","value":"completed"}`, want: true},
		{name: "exists", cfg: `{"path":"trigger.data.email","op":"exists"}`, want: true},
		{name: "exists on null value", cfg: `{"path":"trigger.data.note","op":"exists"}`, want: true},
		{name: "exists through a scalar", cfg: `{"path":"trigger.data.amount.cents","op":"exists"}`, want: false},
		{name: "exists on a step without output", cfg: `{"path":"steps.empty.output.x","op":"exists"}`, want: false},
		{name: "exists on a step not run yet", cfg: `{"path":"steps.ghost.output","op":"exists"}`, want: false},
		{name: "whole trigger exists", cfg: `{"path":"trigger","op":"exists"}`, want: true},
		{name: "and holds when all hold", cfg: `{"and":[{"path":"trigger.data.amount","op":"gt","value":100},{"path":"steps.fetch.output.status","op":"eq","value":"paid"}]}`, want: true},
		{name: "and fails on one false", cfg: `{"and":[{"path":"trigger.data.amount","op":"gt","value":100},{"path":"steps.fetch.output.status","op":"eq","value":"cancelled"}]}`, want: false},
		{name: "or holds on one true", cfg: `{"or":[{"path":"trigger.data.amount","op":"lt","value":0},{"path":"trigger.data.tags","op":"contains","value":"new"}]}`, want: true},
		{name: "or fails when none hold", cfg: `{"or":[{"path":"trigger.data.amount","op":"lt","value":0},{"path":"trigger.data.country","op":"eq","value":"PT"}]}`, want: false},
		{name: "nested groups", cfg: `{"and":[{"or":[{"path":"trigger.data.country","op":"eq","value":"PT"},{"path":"trigger.data.country","op":"eq","value":"BR"}]},{"path":"trigger.data.amount","op":"gte","value":250}]}`, want: true},
		{name: "and stops at the first false", cfg: `{"and":[{"path":"trigger.data.amount","op":"lt","value":0},{"path":"trigger.data.email","op":"gt","value":1}]}`, want: false},
		{name: "or stops at the first true", cfg: `{"or":[{"path":"trigger.data.amount","op":"gt","value":0},{"path":"trigger.data.email","op":"gt","value":1}]}`, want: true},
		{name: "ordering on a string", cfg: `{"path":"trigger.data.email","op":"gt","value":1}`, wantErr: "gt compares numbers, but trigger.data.email is string"},
		{name: "contains on a number", cfg: `{"path":"trigger.data.amount","op":"contains","value":"2"}`, wantErr: "contains needs a string or a list"},
		{name: "contains a number in a string", cfg: `{"path":"trigger.data.email","op":"contains","value":1}`, wantErr: "contains needs a string value"},
		{name: "error inside a group", cfg: `{"and":[{"path":"trigger.data.email","op":"lt","value":1}]}`, wantErr: "lt compares numbers"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := check(t, tt.cfg, run)
			if tt.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), "condition: ") || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to start with the package and mention %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name    string
		cfg     string
		wantErr string
	}{
		{name: "not json", cfg: `{not json`, wantErr: "want an object"},
		{name: "not an object", cfg: `[1]`, wantErr: "want an object"},
		{name: "null", cfg: `null`, wantErr: "want an object"},
		{name: "empty and", cfg: `{"and":[]}`, wantErr: "and needs a non-empty list"},
		{name: "or that is not a list", cfg: `{"or":{}}`, wantErr: "or needs a non-empty list"},
		{name: "group mixed with a comparison", cfg: `{"and":[{"path":"trigger","op":"exists"}],"path":"trigger"}`, wantErr: "and must be the only field"},
		{name: "missing path", cfg: `{"op":"exists"}`, wantErr: "path must be a non-empty string"},
		{name: "unknown root", cfg: `{"path":"env.x","op":"exists"}`, wantErr: "must start with trigger or steps"},
		{name: "steps path too short", cfg: `{"path":"steps.fetch","op":"exists"}`, wantErr: "steps.<node_id>.status"},
		{name: "steps path with unknown field", cfg: `{"path":"steps.fetch.input","op":"exists"}`, wantErr: "steps.<node_id>.status"},
		{name: "field under a step status", cfg: `{"path":"steps.fetch.status.code","op":"exists"}`, wantErr: "a step status has no fields"},
		{name: "empty segment", cfg: `{"path":"trigger..x","op":"exists"}`, wantErr: "empty segment"},
		{name: "missing op", cfg: `{"path":"trigger"}`, wantErr: "op must be a non-empty string"},
		{name: "unknown operator", cfg: `{"path":"trigger.data.amount","op":"like","value":1}`, wantErr: `unknown operator "like"`},
		{name: "unknown field", cfg: `{"path":"trigger","op":"exists","feild":1}`, wantErr: `unknown field "feild"`},
		{name: "missing value", cfg: `{"path":"trigger.data.amount","op":"eq"}`, wantErr: "eq needs a value"},
		{name: "exists with a value", cfg: `{"path":"trigger","op":"exists","value":true}`, wantErr: "exists takes no value"},
		{name: "ordering against a string", cfg: `{"path":"trigger.data.amount","op":"gt","value":"100"}`, wantErr: "gt compares numbers"},
		{name: "in without a list", cfg: `{"path":"trigger.data.country","op":"in","value":"BR"}`, wantErr: "in needs a list"},
		{name: "error deep in the tree points at it", cfg: `{"and":[{"path":"trigger","op":"exists"},{"or":[{"path":"trigger","op":"nope","value":1}]}]}`, wantErr: `condition: and[1].or[0]: unknown operator "nope"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := condition.Spec.ParseConfig(json.RawMessage(tt.cfg))
			if err == nil || !strings.HasPrefix(err.Error(), "condition: ") || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to start with the package and mention %q", err, tt.wantErr)
			}
		})
	}
}

func TestCheckRejectsAnUnparsedConfig(t *testing.T) {
	_, err := condition.Predicate{}.Check(json.RawMessage(`{"path":"trigger","op":"exists"}`), run)
	if err == nil || !strings.HasPrefix(err.Error(), "condition: ") {
		t.Fatalf("err = %v, want a condition error for a config that did not go through ParseConfig", err)
	}
}

func TestCheckRejectsAnInvalidTrigger(t *testing.T) {
	_, err := check(t, `{"path":"trigger.x","op":"exists"}`, nodes.Run{Trigger: json.RawMessage(`{not json`)})
	if err == nil || !strings.HasPrefix(err.Error(), "condition: ") {
		t.Fatalf("err = %v, want a condition error for an undecodable trigger", err)
	}
}
