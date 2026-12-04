package nodes

import (
	"fmt"
	"maps"
)

type Registry struct {
	specs      map[string]Spec
	predicates map[string]Predicate
	executors  map[string]Executor
}

type RegisterReason string

const (
	RegisterReasonDuplicate    RegisterReason = "type registered twice"
	RegisterReasonKindMismatch RegisterReason = "spec kind does not match the registration"
	RegisterReasonNoPredicate  RegisterReason = "a compute node needs a Predicate"
	RegisterReasonNoExecutor   RegisterReason = "an effect node needs an Executor"
)

type RegisterError struct {
	Type   string
	Reason RegisterReason
	Detail string
}

func (e *RegisterError) Error() string {
	msg := fmt.Sprintf("nodes: register %q: %s", e.Type, e.Reason)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

func NewRegistry() *Registry {
	return &Registry{
		specs:      map[string]Spec{},
		predicates: map[string]Predicate{},
		executors:  map[string]Executor{},
	}
}

func (r *Registry) RegisterTrigger(s Spec) {
	r.addSpec(s, KindTrigger)
}

func (r *Registry) RegisterEnd(s Spec) {
	r.addSpec(s, KindEnd)
}

func (r *Registry) RegisterCompute(s Spec, p Predicate) {
	if p == nil {
		panic(&RegisterError{Type: s.Type, Reason: RegisterReasonNoPredicate})
	}
	r.addSpec(s, KindCompute)
	r.predicates[s.Type] = p
}

func (r *Registry) RegisterEffect(s Spec, e Executor) {
	if e == nil {
		panic(&RegisterError{Type: s.Type, Reason: RegisterReasonNoExecutor})
	}
	r.addSpec(s, KindEffect)
	r.executors[s.Type] = e
}

func (r *Registry) addSpec(s Spec, kind Kind) {
	if err := s.Validate(); err != nil {
		panic(err)
	}
	if s.Kind != kind {
		panic(&RegisterError{Type: s.Type, Reason: RegisterReasonKindMismatch, Detail: fmt.Sprintf("registered as %s, spec declares %s", kind, s.Kind)})
	}
	if _, dup := r.specs[s.Type]; dup {
		panic(&RegisterError{Type: s.Type, Reason: RegisterReasonDuplicate})
	}
	r.specs[s.Type] = s
}

func (r *Registry) Spec(typ string) (Spec, bool) {
	s, ok := r.specs[typ]
	return s, ok
}

func (r *Registry) Predicates() map[string]Predicate {
	return maps.Clone(r.predicates)
}

func (r *Registry) Executor(typ string) (Executor, bool) {
	e, ok := r.executors[typ]
	return e, ok
}
