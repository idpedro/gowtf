package version

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/nodes"
	"github.com/idpedro/gowtf/internal/modules/workflows/internal/compiler"
)

var ErrNoWorkspace = errors.New("workflow version needs a workspace")

type specs interface {
	Spec(typ string) (nodes.Spec, bool)
}

type Service struct {
	db    *pgxpool.Pool
	specs specs
	repo  repository
}

func NewService(db *pgxpool.Pool, s specs) *Service {
	return &Service{db: db, specs: s}
}

func (s *Service) Publish(ctx context.Context, workspaceID string, def compiler.Definition) (Version, error) {
	if workspaceID == "" {
		return Version{}, ErrNoWorkspace
	}
	compiled, err := compiler.Compile(def, s.specs)
	if err != nil {
		return Version{}, err
	}
	return s.repo.insert(ctx, s.db, workspaceID, compiled)
}

func (s *Service) Get(ctx context.Context, workspaceID, id string) (Version, error) {
	if workspaceID == "" {
		return Version{}, ErrNoWorkspace
	}
	return s.repo.get(ctx, s.db, workspaceID, id)
}
