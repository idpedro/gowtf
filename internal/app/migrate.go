package app

import (
	"context"
	"io/fs"
	"log/slog"

	"github.com/idpedro/gowtf/internal/modules/engine"
	"github.com/idpedro/gowtf/internal/modules/events"
	"github.com/idpedro/gowtf/internal/modules/history"
	"github.com/idpedro/gowtf/internal/modules/identity"
	"github.com/idpedro/gowtf/internal/modules/workflows"
	"github.com/idpedro/gowtf/internal/platform/config"
	"github.com/idpedro/gowtf/internal/platform/database"
	"github.com/idpedro/gowtf/internal/platform/logx"
)

func runMigrate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	for _, mod := range []struct {
		schema     string
		migrations fs.FS
	}{
		{identity.Schema, identity.Migrations()},
		{events.Schema, events.Migrations()},
		{workflows.Schema, workflows.Migrations()},
		{engine.Schema, engine.Migrations()},
		{history.Schema, history.Migrations()},
	} {
		pool, err := database.Open(ctx, database.Options{URL: cfg.DatabaseURL, Schema: mod.schema, MaxConns: 2})
		if err != nil {
			return err
		}
		err = database.Migrate(ctx, pool, mod.schema, mod.migrations, logx.ForModule(log, mod.schema))
		pool.Close()
		if err != nil {
			return err
		}
		log.Info("migrated", slog.String("module", mod.schema))
	}
	return nil
}
