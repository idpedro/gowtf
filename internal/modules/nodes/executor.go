package nodes

import "context"

type Predicate interface {
	Check(config any, run Run) (bool, error)
}

type Executor interface {
	Execute(ctx context.Context, call Call) (map[string]any, error)
}

type Call struct {
	Config         any
	IdempotencyKey string
	Attempt        int
}

type PermanentError struct {
	Err error
}

func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &PermanentError{Err: err}
}

func (e *PermanentError) Error() string { return e.Err.Error() }

func (e *PermanentError) Unwrap() error { return e.Err }

type UncertainError struct {
	Err error
}

func Uncertain(err error) error {
	if err == nil {
		return nil
	}
	return &UncertainError{Err: err}
}

func (e *UncertainError) Error() string { return e.Err.Error() }

func (e *UncertainError) Unwrap() error { return e.Err }
