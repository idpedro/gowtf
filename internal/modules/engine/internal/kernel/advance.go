package kernel

import "time"

func (k Kernel) Advance(g Graph, run RunState, in StepResult, now time.Time) (RunState, []Command) {
	switch {
	case run.Status == RunPending:
		return k.walk(g, run.start(now), g.Start, now)
	case !run.Awaits(in.NodeID):
		return run, nil
	}

	run = run.record(in)
	if reason := in.failure(); reason != "" {
		return run.fail(now, reason)
	}
	next, ok := g.next(in.NodeID, BranchNone)
	if !ok {
		return run.failf(now, "node %q has no outgoing edge", in.NodeID)
	}
	return k.walk(g, run, next, now)
}
