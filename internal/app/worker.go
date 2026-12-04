package app

import (
	"context"
	"log/slog"

	"github.com/idpedro/gowtf/internal/platform/config"
)

func runWorker(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	m, err := wire(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer m.close()
	return m.engine.RunWorkers(ctx, cfg.WorkerConcurrency, cfg.WorkerBatchSize)
}
