package kernel

import (
	"fmt"
	"time"
)

func (k Kernel) walk(g Graph, run RunState, id string, now time.Time) (RunState, []Command) {
	for range len(g.Nodes) + 1 {
		n, ok := g.Node(id)
		if !ok {
			return run.failf(now, "node %q not found", id)
		}

		switch n.Kind {
		case KindEffect:
			return run.await(n.ID), []Command{RunAction{
				NodeID:         n.ID,
				Type:           n.Type,
				Config:         n.Config,
				IdempotencyKey: IdempotencyKey(run.ID, n.ID),
			}}
		case KindEnd:
			return run.record(StepResult{NodeID: n.ID, Status: StepCompleted, Started: now, Finished: now}).complete(now)
		case KindCompute:
			var err error
			if run, id, err = k.check(g, run, n, now); err != nil {
				return run.fail(now, err.Error())
			}
		default:
			return run.failf(now, "node %q has unknown kind %q", n.ID, n.Kind)
		}
	}
	return run.failf(now, "compute nodes form a cycle")
}

func (k Kernel) check(g Graph, run RunState, n Node, now time.Time) (RunState, string, error) {
	p, ok := k.predicates[n.Type]
	if !ok {
		return run, "", fmt.Errorf("node %q: no predicate registered for type %q", n.ID, n.Type)
	}
	holds, err := p.Check(n, run)
	if err != nil {
		return run, "", fmt.Errorf("node %q: %w", n.ID, err)
	}

	b := BranchFalse
	if holds {
		b = BranchTrue
	}
	run = run.record(StepResult{NodeID: n.ID, Status: StepCompleted, Branch: b, Started: now, Finished: now})

	next, ok := g.next(n.ID, b)
	if !ok {
		return run, "", fmt.Errorf("node %q has no %q branch", n.ID, b)
	}
	return run, next, nil
}
