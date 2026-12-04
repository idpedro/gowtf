package kernel

import "maps"

type Predicate interface {
	Check(n Node, run RunState) (bool, error)
}

type PredicateFunc func(n Node, run RunState) (bool, error)

func (f PredicateFunc) Check(n Node, run RunState) (bool, error) {
	return f(n, run)
}

type Kernel struct {
	predicates map[string]Predicate
}

func New(predicates map[string]Predicate) Kernel {
	return Kernel{predicates: maps.Clone(predicates)}
}
