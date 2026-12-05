package nodes_test

import (
	"context"
	"errors"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

type predicate struct{}

func (predicate) Check(any, nodes.Run) (bool, error) { return true, nil }

type executor struct{}

func (executor) Execute(context.Context, nodes.Call) (map[string]any, error) {
	return nil, nil
}

func TestRegisterOneOfEachKind(t *testing.T) {
	r := nodes.NewRegistry()
	r.RegisterTrigger(spec("start", nodes.KindTrigger))
	r.RegisterCompute(spec("check", nodes.KindCompute, "true", "false"), predicate{})
	r.RegisterEffect(effect("call", nodes.Resend), executor{})
	r.RegisterEnd(spec("stop", nodes.KindEnd))

	for _, typ := range []string{"start", "check", "call", "stop"} {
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
	r.RegisterCompute(spec("check", nodes.KindCompute, "true", "false"), predicate{})

	delete(r.Predicates(), "check")

	if _, ok := r.Predicates()["check"]; !ok {
		t.Error("deleting from the returned map changed the registry")
	}
}

func TestRegisterPanicsAndLeavesTheRegistryUntouched(t *testing.T) {
	tests := []struct {
		name     string
		register func(r *nodes.Registry)
		check    func(err error) bool
	}{
		{
			name:     "invalid spec",
			register: func(r *nodes.Registry) { r.RegisterEnd(spec("", nodes.KindEnd)) },
			check:    specReason(nodes.SpecReasonNoType),
		},
		{
			name:     "duplicate",
			register: func(r *nodes.Registry) { r.RegisterEnd(spec("taken", nodes.KindEnd)) },
			check:    registerReason(nodes.RegisterReasonDuplicate),
		},
		{
			name:     "kind does not match the method",
			register: func(r *nodes.Registry) { r.RegisterEnd(spec("x", nodes.KindTrigger)) },
			check:    registerReason(nodes.RegisterReasonKindMismatch),
		},
		{
			name:     "compute without a predicate",
			register: func(r *nodes.Registry) { r.RegisterCompute(spec("x", nodes.KindCompute, "true", "false"), nil) },
			check:    registerReason(nodes.RegisterReasonNoPredicate),
		},
		{
			name:     "effect without an executor",
			register: func(r *nodes.Registry) { r.RegisterEffect(effect("x", nodes.Resend), nil) },
			check:    registerReason(nodes.RegisterReasonNoExecutor),
		},
		{
			name: "effect whose spec is not valid",
			register: func(r *nodes.Registry) {
				r.RegisterEffect(withRule(spec("x", nodes.KindEffect, "ok"), nodes.Resend), executor{})
			},
			check: specReason(nodes.SpecReasonBranchesOnlyCompute),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := nodes.NewRegistry()
			r.RegisterEnd(spec("taken", nodes.KindEnd))

			defer func() {
				err, _ := recover().(error)
				if !tt.check(err) {
					t.Errorf("panic = %v, not the expected reason", err)
				}
				if _, ok := r.Spec("x"); ok {
					t.Error("a rejected spec was registered")
				}
				if _, ok := r.Executor("x"); ok {
					t.Error("a rejected executor was registered")
				}
			}()
			tt.register(r)
		})
	}
}

func TestAnEffectWithoutAnUncertainRuleStopsTheStartupNamingItsType(t *testing.T) {
	r := nodes.NewRegistry()

	defer func() {
		var se *nodes.SpecError
		if err, _ := recover().(error); !errors.As(err, &se) || se.Reason != nodes.SpecReasonNoUncertainRule || se.Type != "send_mail" {
			t.Errorf("panic = %v, want a SpecError for send_mail without an uncertain rule", err)
		}
		if _, ok := r.Spec("send_mail"); ok {
			t.Error("the effect without a rule was registered")
		}
	}()
	r.RegisterEffect(spec("send_mail", nodes.KindEffect), executor{})
}

func specReason(want nodes.SpecReason) func(error) bool {
	return func(err error) bool {
		var se *nodes.SpecError
		return errors.As(err, &se) && se.Reason == want
	}
}

func registerReason(want nodes.RegisterReason) func(error) bool {
	return func(err error) bool {
		var re *nodes.RegisterError
		return errors.As(err, &re) && re.Reason == want
	}
}
