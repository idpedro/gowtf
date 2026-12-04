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

func TestValidateAcceptsAConsistentSpec(t *testing.T) {
	for _, s := range []nodes.Spec{
		spec("start", nodes.KindTrigger),
		spec("check", nodes.KindCompute, "true", "false"),
		spec("call", nodes.KindEffect),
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
		{name: "effect with branches", spec: spec("x", nodes.KindEffect, "ok"), want: nodes.SpecReasonBranchesOnlyCompute},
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
