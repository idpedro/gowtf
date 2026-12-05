package engine

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/run"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/worker"
	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/workflows"
)

const Schema = "engine"

//go:embed migrations
var migrations embed.FS

func Migrations() fs.FS {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return sub
}

type versionLoader interface {
	Version(ctx context.Context, workspaceID, id string) (workflows.CompiledVersion, error)
}

type Deps struct {
	DB       *pgxpool.Pool
	Logger   *slog.Logger
	Nodes    *nodes.Registry
	Versions versionLoader
}

type Module struct {
	db         *pgxpool.Pool
	log        *slog.Logger
	nodes      *nodes.Registry
	versions   versionLoader
	runs       *run.Store
	workerOpts worker.Options
}

func New(d Deps) *Module {
	return &Module{
		db:         d.DB,
		log:        d.Logger,
		nodes:      d.Nodes,
		versions:   d.Versions,
		runs:       run.NewStore(d.DB),
		workerOpts: worker.DefaultOptions(),
	}
}

func (m *Module) Health(ctx context.Context) error {
	return m.db.Ping(ctx)
}

func (m *Module) Routes(_ *http.ServeMux) {}

type WorkerOptions struct {
	Concurrency int
	BatchSize   int
	Grace       time.Duration
	CrashLimit  int
}

func (m *Module) RunWorkers(ctx context.Context, o WorkerOptions) error {
	opts := m.workerOpts
	opts.Concurrency, opts.BatchSize, opts.Grace = o.Concurrency, o.BatchSize, o.Grace
	if o.CrashLimit > 0 {
		opts.CrashLimit = o.CrashLimit
	}
	m.log.InfoContext(ctx, "workers started",
		slog.Int("concurrency", o.Concurrency), slog.Int("batch_size", o.BatchSize), slog.Duration("grace", o.Grace),
		slog.Int("crash_limit", opts.CrashLimit))
	return worker.New(m.runs, m.versions, m.nodes, m.log, opts).Run(ctx)
}

// start is how a run begins until the M6 dispatcher exists; only tests call it.
func (m *Module) start(ctx context.Context, workspaceID, versionID string, trigger json.RawMessage) (string, error) {
	return m.runs.Start(ctx, workspaceID, versionID, trigger)
}
