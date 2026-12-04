package nodes

import (
	"encoding/json"
	"fmt"
)

type Kind string

const (
	KindTrigger Kind = "trigger"
	KindCompute Kind = "compute"
	KindEffect  Kind = "effect"
	KindEnd     Kind = "end"
)

type UncertainRule string

const (
	Resend UncertainRule = "resend"
	Fail   UncertainRule = "fail"
)

type Spec struct {
	Type        string
	Kind        Kind
	Branches    []string
	OnUncertain UncertainRule
	ParseConfig func(raw json.RawMessage) (any, error)
}

type SpecReason string

const (
	SpecReasonNoType              SpecReason = "spec has no type"
	SpecReasonNoParser            SpecReason = "spec has no ParseConfig"
	SpecReasonUnknownKind         SpecReason = "unknown kind"
	SpecReasonNoBranches          SpecReason = "a compute node must declare its branches"
	SpecReasonBranchesOnlyCompute SpecReason = "only compute nodes choose a branch"
	SpecReasonNoUncertainRule     SpecReason = "an effect node must declare OnUncertain"
	SpecReasonUnknownUncertain    SpecReason = "unknown OnUncertain rule"
	SpecReasonUncertainOnlyEffect SpecReason = "only effect nodes declare OnUncertain"
)

type SpecError struct {
	Type   string
	Reason SpecReason
	Detail string
}

func (e *SpecError) Error() string {
	msg := fmt.Sprintf("nodes: spec %q: %s", e.Type, e.Reason)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

func (s Spec) Validate() error {
	switch {
	case s.Type == "":
		return &SpecError{Type: s.Type, Reason: SpecReasonNoType}
	case s.ParseConfig == nil:
		return &SpecError{Type: s.Type, Reason: SpecReasonNoParser}
	}

	switch s.Kind {
	case KindTrigger, KindCompute, KindEffect, KindEnd:
	default:
		return &SpecError{Type: s.Type, Reason: SpecReasonUnknownKind, Detail: fmt.Sprintf("%q", s.Kind)}
	}

	switch {
	case s.Kind == KindCompute && len(s.Branches) == 0:
		return &SpecError{Type: s.Type, Reason: SpecReasonNoBranches}
	case s.Kind != KindCompute && len(s.Branches) > 0:
		return &SpecError{Type: s.Type, Reason: SpecReasonBranchesOnlyCompute}
	}

	switch {
	case s.Kind != KindEffect && s.OnUncertain != "":
		return &SpecError{Type: s.Type, Reason: SpecReasonUncertainOnlyEffect}
	case s.Kind != KindEffect, s.OnUncertain == Resend, s.OnUncertain == Fail:
		return nil
	case s.OnUncertain == "":
		return &SpecError{Type: s.Type, Reason: SpecReasonNoUncertainRule}
	default:
		return &SpecError{Type: s.Type, Reason: SpecReasonUnknownUncertain, Detail: fmt.Sprintf("%q", s.OnUncertain)}
	}
}
