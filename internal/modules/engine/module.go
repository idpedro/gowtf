package engine

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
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

type Deps struct {
	DB     *pgxpool.Pool
	Logger *slog.Logger
}

type Module struct {
	db  *pgxpool.Pool
	log *slog.Logger
}

func New(d Deps) *Module {
	return &Module{db: d.DB, log: d.Logger}
}

func (m *Module) Health(ctx context.Context) error {
	return m.db.Ping(ctx)
}

func (m *Module) Routes(_ *http.ServeMux) {}

func (m *Module) RunWorkers(ctx context.Context, concurrency int) error {
	m.log.Info("workers started", slog.Int("concurrency", concurrency))
	<-ctx.Done()
	m.log.Info("workers drained")
	return nil
}
