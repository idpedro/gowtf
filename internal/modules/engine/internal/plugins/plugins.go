package plugins

import (
	"errors"
	"fmt"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/nodes"
)

type registry interface {
	Spec(typ string) (nodes.Spec, bool)
	Predicates() map[string]nodes.Predicate
}

func Kernel(r registry) kernel.Kernel {
	predicates := map[string]kernel.Predicate{}
	for typ, p := range r.Predicates() {
		predicates[typ] = kernel.PredicateFunc(func(n kernel.Node, run kernel.RunState) (bool, error) {
			return p.Check(n.Parsed, view(run))
		})
	}
	return kernel.New(predicates)
}

func Prepare(r registry, g kernel.Graph) (kernel.Graph, error) {
	prepared := g
	prepared.Nodes = make([]kernel.Node, len(g.Nodes))
	var errs []error
	for i, n := range g.Nodes {
		prepared.Nodes[i] = n
		if n.Kind != kernel.KindCompute && n.Kind != kernel.KindEffect {
			continue
		}
		spec, ok := r.Spec(n.Type)
		if !ok {
			errs = append(errs, fmt.Errorf("node %q: unknown type %q", n.ID, n.Type))
			continue
		}
		parsed, err := spec.ParseConfig(n.Config)
		if err != nil {
			errs = append(errs, fmt.Errorf("node %q: invalid config: %w", n.ID, err))
			continue
		}
		prepared.Nodes[i].Parsed = parsed
	}
	if len(errs) > 0 {
		return kernel.Graph{}, errors.Join(errs...)
	}
	return prepared, nil
}

func view(run kernel.RunState) nodes.Run {
	steps := make(map[string]nodes.Step, len(run.Steps))
	for id, s := range run.Steps {
		steps[id] = nodes.Step{Status: string(s.Status), Output: s.Output}
	}
	return nodes.Run{Trigger: run.Trigger, Steps: steps}
}
