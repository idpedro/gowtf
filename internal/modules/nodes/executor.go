package nodes

import "context"

type Predicate interface {
	Check(config any, run Run) (bool, error)
}

type Executor interface {
	Execute(ctx context.Context, config any, input map[string]any) (map[string]any, error)
}
