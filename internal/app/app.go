package app

import (
	"context"
	"errors"
	"fmt"
	"io"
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

var (
	ErrUnknownRole = errors.New("app: unknown role")
	ErrUsage       = errors.New("app: invalid arguments")
)

type Command struct {
	Role    string
	redrive redriveArgs
}

func Parse(args []string) (Command, error) {
	if len(args) == 0 {
		return Command{}, fmt.Errorf("%w: no role", ErrUsage)
	}
	c := Command{Role: args[0]}
	switch c.Role {
	case "api", "worker", "migrate":
		if len(args) > 1 {
			return Command{}, fmt.Errorf("%w: %s takes no arguments", ErrUsage, c.Role)
		}
	case "redrive":
		a, err := parseRedrive(args[1:])
		if err != nil {
			return Command{}, err
		}
		c.redrive = a
	default:
		return Command{}, fmt.Errorf("%w: %q", ErrUnknownRole, c.Role)
	}
	return c, nil
}

func (c Command) RunsUntilStopped() bool {
	return c.Role == "api" || c.Role == "worker"
}

func Run(ctx context.Context, c Command, cfg config.Config, log *slog.Logger, out io.Writer) error {
	switch c.Role {
	case "api":
		return runAPI(ctx, cfg, log)
	case "worker":
		return runWorker(ctx, cfg, log)
	case "migrate":
		return runMigrate(ctx, cfg, log)
	case "redrive":
		return runRedrive(ctx, cfg, log, c.redrive, out)
	default:
		return fmt.Errorf("%w: %q", ErrUnknownRole, c.Role)
	}
}
