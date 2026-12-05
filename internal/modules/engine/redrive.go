package engine

import (
	"context"
	"errors"
	"log/slog"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
)

var (
	ErrRunNotFound   = errors.New("engine: run not found")
	ErrRunNotFailed  = errors.New("engine: only a failed run can be redriven")
	ErrNotRedrivable = errors.New("engine: the run did not fail on a step that gave up; only exhausted attempts, an uncertain effect and the crash limit can be redriven")
)

func (m *Module) Redrive(ctx context.Context, workspaceID, runID string) (string, error) {
	node, err := m.runs.Redrive(ctx, workspaceID, runID)
	switch {
	case errors.Is(err, run.ErrNotFound):
		return "", ErrRunNotFound
	case errors.Is(err, kernel.ErrNotFailed):
		return "", ErrRunNotFailed
	case errors.Is(err, kernel.ErrNotFailedOnNode):
		return "", ErrNotRedrivable
	case err != nil:
		return "", err
	}
	m.log.InfoContext(ctx, "run redriven", slog.String("workspace", workspaceID), slog.String("run", runID), slog.String("node", node))
	return node, nil
}
