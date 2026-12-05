package nodes_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

func parse(json.RawMessage) (any, error) { return nil, nil }

func spec(typ string, kind nodes.Kind, branches ...string) nodes.Spec {
	return nodes.Spec{Type: typ, Kind: kind, Branches: branches, ParseConfig: parse}
}

func effect(typ string, rule nodes.UncertainRule) nodes.Spec {
	return nodes.Spec{Type: typ, Kind: nodes.KindEffect, OnUncertain: rule, ParseConfig: parse}
}

func withRule(s nodes.Spec, rule nodes.UncertainRule) nodes.Spec {
	s.OnUncertain = rule
	return s
}

func TestValidateAcceptsAConsistentSpec(t *testing.T) {
	for _, s := range []nodes.Spec{
		spec("start", nodes.KindTrigger),
		spec("check", nodes.KindCompute, "true", "false"),
		effect("call", nodes.Resend),
		effect("send", nodes.Fail),
		spec("stop", nodes.KindEnd),
	} {
		if err := s.Validate(); err != nil {
			t.Errorf("Validate(%q) = %v, want nil", s.Type, err)
		}
	}
}

func TestValidateRejectsAnInconsistentSpec(t *testing.T) {
	tests := []struct {
		name string
		spec nodes.Spec
		want nodes.SpecReason
	}{
		{name: "no type", spec: spec("", nodes.KindEnd), want: nodes.SpecReasonNoType},
		{name: "no parser", spec: nodes.Spec{Type: "x", Kind: nodes.KindEnd}, want: nodes.SpecReasonNoParser},
		{name: "unknown kind", spec: spec("x", "wizard", "ok"), want: nodes.SpecReasonUnknownKind},
		{name: "compute without branches", spec: spec("x", nodes.KindCompute), want: nodes.SpecReasonNoBranches},
		{name: "effect with branches", spec: withRule(spec("x", nodes.KindEffect, "ok"), nodes.Resend), want: nodes.SpecReasonBranchesOnlyCompute},
		{name: "effect without an uncertain rule", spec: spec("x", nodes.KindEffect), want: nodes.SpecReasonNoUncertainRule},
		{name: "effect with an unknown uncertain rule", spec: effect("x", "retry"), want: nodes.SpecReasonUnknownUncertain},
		{name: "compute with an uncertain rule", spec: withRule(spec("x", nodes.KindCompute, "ok"), nodes.Fail), want: nodes.SpecReasonUncertainOnlyEffect},
		{name: "end with an uncertain rule", spec: withRule(spec("x", nodes.KindEnd), nodes.Resend), want: nodes.SpecReasonUncertainOnlyEffect},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var se *nodes.SpecError
			if err := tt.spec.Validate(); !errors.As(err, &se) || se.Reason != tt.want {
				t.Errorf("Validate() = %v, want reason %q", err, tt.want)
			}
		})
	}
}
