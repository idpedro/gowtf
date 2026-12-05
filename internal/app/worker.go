package app

import (
	"context"
	"log/slog"

	"github.com/idpedro/gowtf/internal/modules/engine"
	"github.com/idpedro/gowtf/internal/platform/config"
)

func runWorker(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	warnUnsafeNodeSettings(ctx, cfg, log)
	m, err := wire(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer m.close()
	return m.engine.RunWorkers(ctx, engine.WorkerOptions{
		Concurrency: cfg.WorkerConcurrency,
		BatchSize:   cfg.WorkerBatchSize,
		Grace:       cfg.ShutdownTimeout,
	})
}
