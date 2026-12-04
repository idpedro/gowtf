package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine"
	"github.com/idpedro/gowtf/internal/modules/events"
	"github.com/idpedro/gowtf/internal/modules/history"
	"github.com/idpedro/gowtf/internal/modules/identity"
	"github.com/idpedro/gowtf/internal/modules/workflows"
	"github.com/idpedro/gowtf/internal/platform/config"
	"github.com/idpedro/gowtf/internal/platform/database"
	"github.com/idpedro/gowtf/internal/platform/logx"
)

type modules struct {
	identity  *identity.Module
	events    *events.Module
	workflows *workflows.Module
	engine    *engine.Module
	history   *history.Module

	checks []check
	pools  []*pgxpool.Pool
}

type check struct {
	name  string
	probe func(context.Context) error
}

func wire(ctx context.Context, cfg config.Config, log *slog.Logger) (_ *modules, err error) {
	m := &modules{}
	defer func() {
		if err != nil {
			m.close()
		}
	}()

	pool := func(schema string) (*pgxpool.Pool, error) {
		p, err := database.Open(ctx, database.Options{URL: cfg.DatabaseURL, Schema: schema, MaxConns: cfg.DBMaxConnsPerModule})
		if err != nil {
			return nil, err
		}
		m.pools = append(m.pools, p)
		return p, nil
	}

	registry := nodeRegistry(cfg)
	if cfg.HTTPAllowPrivateNetworks {
		log.WarnContext(ctx, "HTTP_ALLOW_PRIVATE_NETWORKS is on: http nodes can reach loopback, private and link-local addresses; use it only in development")
	}

	identityDB, err := pool(identity.Schema)
	if err != nil {
		return nil, err
	}
	m.identity = identity.New(identity.Deps{DB: identityDB, Logger: logx.ForModule(log, identity.Schema)})

	eventsDB, err := pool(events.Schema)
	if err != nil {
		return nil, err
	}
	m.events = events.New(events.Deps{DB: eventsDB, Logger: logx.ForModule(log, events.Schema)})

	workflowsDB, err := pool(workflows.Schema)
	if err != nil {
		return nil, err
	}
	m.workflows = workflows.New(workflows.Deps{DB: workflowsDB, Logger: logx.ForModule(log, workflows.Schema), Nodes: registry})

	engineDB, err := pool(engine.Schema)
	if err != nil {
		return nil, err
	}
	m.engine = engine.New(engine.Deps{
		DB:       engineDB,
		Logger:   logx.ForModule(log, engine.Schema),
		Nodes:    registry,
		Versions: m.workflows.Facade(),
	})

	historyDB, err := pool(history.Schema)
	if err != nil {
		return nil, err
	}
	m.history = history.New(history.Deps{DB: historyDB, Logger: logx.ForModule(log, history.Schema)})

	m.checks = []check{
		{identity.Schema, m.identity.Health},
		{events.Schema, m.events.Health},
		{workflows.Schema, m.workflows.Health},
		{engine.Schema, m.engine.Health},
		{history.Schema, m.history.Health},
	}
	return m, nil
}

func (m *modules) close() {
	for _, p := range m.pools {
		p.Close()
	}
}

func Run(ctx context.Context, role string, cfg config.Config, log *slog.Logger) error {
	switch role {
	case "api":
		return runAPI(ctx, cfg, log)
	case "worker":
		return runWorker(ctx, cfg, log)
	case "migrate":
		return runMigrate(ctx, cfg, log)
	default:
		return fmt.Errorf("%w: %q", ErrUnknownRole, role)
	}
}

var ErrUnknownRole = errors.New("unknown role")
