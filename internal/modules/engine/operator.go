package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
)

var (
	ErrRunNotFound   = errors.New("engine: run not found")
	ErrRunNotFailed  = errors.New("engine: only a failed run can be redriven")
	ErrNotRedrivable = errors.New("engine: the run did not fail on a step that gave up; only exhausted attempts, an uncertain effect and the crash limit can be redriven")
)

type OperatorDeps struct {
	DB     *pgxpool.Pool
	Logger *slog.Logger
}

type Operator struct {
	runs *run.Store
	log  *slog.Logger
}

func NewOperator(d OperatorDeps) *Operator {
	return &Operator{runs: run.NewStore(d.DB), log: d.Logger}
}

func (o *Operator) Redrive(ctx context.Context, workspaceID, runID string) (string, error) {
	node, err := o.runs.Redrive(ctx, workspaceID, runID)
	switch {
	case errors.Is(err, run.ErrNotFound):
		return "", ErrRunNotFound
	case errors.Is(err, kernel.ErrNotFailed):
		return "", ErrRunNotFailed
	case errors.Is(err, kernel.ErrNotFailedOnNode), errors.Is(err, run.ErrNotDead):
		return "", fmt.Errorf("%w: %w", ErrNotRedrivable, err)
	case err != nil:
		return "", err
	}
	o.log.InfoContext(ctx, "run redriven", slog.String("workspace", workspaceID), slog.String("run", runID), slog.String("node", node))
	return node, nil
}
