package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
)

type Kind string

const (
	KindTrigger Kind = "trigger"
	KindCompute Kind = "compute"
	KindEffect  Kind = "effect"
	KindEnd     Kind = "end"
)

type Spec struct {
	Type        string
	Kind        Kind
	Branches    []string
	ParseConfig func(raw json.RawMessage) (any, error)
}

type Predicate interface {
	Check(config any, run Run) (bool, error)
}

type Executor interface {
	Execute(ctx context.Context, config any, input map[string]any) (map[string]any, error)
}

type Registry struct {
	specs      map[string]Spec
	predicates map[string]Predicate
	executors  map[string]Executor
}

func NewRegistry() *Registry {
	return &Registry{
		specs:      map[string]Spec{},
		predicates: map[string]Predicate{},
		executors:  map[string]Executor{},
	}
}

func (r *Registry) Register(s Spec, exec any) {
	if err := r.register(s, exec); err != nil {
		panic(fmt.Sprintf("nodes: register %q: %v", s.Type, err))
	}
}

func (r *Registry) register(s Spec, exec any) error {
	switch {
	case s.Type == "":
		return fmt.Errorf("spec has no type")
	case s.ParseConfig == nil:
		return fmt.Errorf("spec has no ParseConfig")
	}
	if _, dup := r.specs[s.Type]; dup {
		return fmt.Errorf("type registered twice")
	}

	switch s.Kind {
	case KindCompute:
		if len(s.Branches) == 0 {
			return fmt.Errorf("a compute node chooses a branch, so it must declare its branches")
		}
		p, ok := exec.(Predicate)
		if !ok {
			return fmt.Errorf("a compute node needs a Predicate, got %T", exec)
		}
		r.predicates[s.Type] = p
	case KindEffect:
		e, ok := exec.(Executor)
		if !ok {
			return fmt.Errorf("an effect node needs an Executor, got %T", exec)
		}
		r.executors[s.Type] = e
	case KindTrigger, KindEnd:
		if exec != nil {
			return fmt.Errorf("a %s node runs nothing, got %T", s.Kind, exec)
		}
	default:
		return fmt.Errorf("unknown kind %q", s.Kind)
	}
	if len(s.Branches) > 0 && s.Kind != KindCompute {
		return fmt.Errorf("only compute nodes choose a branch")
	}

	r.specs[s.Type] = s
	return nil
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
