package nodes_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

type predicate struct{}

func (predicate) Check(any, nodes.Run) (bool, error) { return true, nil }

type executor struct{}

func (executor) Execute(context.Context, any, map[string]any) (map[string]any, error) {
	return nil, nil
}

func parse(json.RawMessage) (any, error) { return nil, nil }

func spec(typ string, kind nodes.Kind, branches ...string) nodes.Spec {
	return nodes.Spec{Type: typ, Kind: kind, Branches: branches, ParseConfig: parse}
}

func TestRegister(t *testing.T) {
	r := nodes.NewRegistry()
	r.Register(spec("check", nodes.KindCompute, "true", "false"), predicate{})
	r.Register(spec("call", nodes.KindEffect), executor{})
	r.Register(spec("start", nodes.KindTrigger), nil)
	r.Register(spec("stop", nodes.KindEnd), nil)

	for _, typ := range []string{"check", "call", "start", "stop"} {
		if s, ok := r.Spec(typ); !ok || s.Type != typ {
			t.Errorf("spec %q = %+v, %v", typ, s, ok)
		}
	}
	if _, ok := r.Spec("ghost"); ok {
		t.Error("found a spec that was never registered")
	}
	if _, ok := r.Predicates()["check"]; !ok || len(r.Predicates()) != 1 {
		t.Errorf("predicates = %v, want only check", r.Predicates())
	}
	if _, ok := r.Executor("call"); !ok {
		t.Error("executor for call not found")
	}
}

func TestPredicatesReturnsACopy(t *testing.T) {
	r := nodes.NewRegistry()
	r.Register(spec("check", nodes.KindCompute, "true", "false"), predicate{})

	delete(r.Predicates(), "check")

	if _, ok := r.Predicates()["check"]; !ok {
		t.Error("deleting from the returned map changed the registry")
	}
}

func TestRegisterPanicsOnAMistake(t *testing.T) {
	tests := []struct {
		name    string
		spec    nodes.Spec
		exec    any
		wantErr string
	}{
		{name: "no type", spec: spec("", nodes.KindEnd), wantErr: "spec has no type"},
		{name: "no parser", spec: nodes.Spec{Type: "x", Kind: nodes.KindEnd}, wantErr: "no ParseConfig"},
		{name: "duplicate", spec: spec("taken", nodes.KindEnd), wantErr: "registered twice"},
		{name: "compute node without a predicate", spec: spec("x", nodes.KindCompute, "true", "false"), exec: executor{}, wantErr: "needs a Predicate"},
		{name: "compute node without branches", spec: spec("x", nodes.KindCompute), exec: predicate{}, wantErr: "must declare its branches"},
		{name: "effect without an executor", spec: spec("x", nodes.KindEffect), wantErr: "needs an Executor"},
		{name: "end that runs something", spec: spec("x", nodes.KindEnd), exec: executor{}, wantErr: "runs nothing"},
		{name: "effect with branches", spec: spec("x", nodes.KindEffect, "ok"), exec: executor{}, wantErr: "only compute nodes choose a branch"},
		{name: "unknown kind", spec: spec("x", "wizard"), wantErr: `unknown kind "wizard"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := nodes.NewRegistry()
			r.Register(spec("taken", nodes.KindEnd), nil)

			defer func() {
				msg, _ := recover().(string)
				if !strings.Contains(msg, tt.wantErr) {
					t.Errorf("panic = %q, want it to mention %q", msg, tt.wantErr)
				}
				if _, ok := r.Spec("x"); ok {
					t.Error("a rejected spec was registered")
				}
			}()
			r.Register(tt.spec, tt.exec)
		})
	}
}
