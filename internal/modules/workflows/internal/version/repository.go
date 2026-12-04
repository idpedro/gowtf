package version

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idpedro/gowtf/internal/modules/workflows/internal/compiler"
	"github.com/idpedro/gowtf/internal/modules/workflows/internal/store"
)

const invalidTextRepresentation = "22P02"

type repository struct{}

func (repository) insert(ctx context.Context, db store.DBTX, workspaceID string, g compiler.Compiled) (Version, error) {
	graph, err := json.Marshal(g)
	if err != nil {
		return Version{}, fmt.Errorf("encode graph: %w", err)
	}
	row, err := store.New(db).InsertVersion(ctx, store.InsertVersionParams{WorkspaceID: workspaceID, Graph: graph})
	if err != nil {
		return Version{}, fmt.Errorf("insert version: %w", err)
	}
	return decode(row)
}

func (repository) get(ctx context.Context, db store.DBTX, workspaceID, id string) (Version, error) {
	row, err := store.New(db).GetVersion(ctx, store.GetVersionParams{WorkspaceID: workspaceID, ID: id})
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows),
		errors.As(err, &pgErr) && pgErr.Code == invalidTextRepresentation:
		return Version{}, ErrNotFound
	case err != nil:
		return Version{}, fmt.Errorf("get version %s: %w", id, err)
	}
	return decode(row)
}

func decode(row store.Version) (Version, error) {
	v := Version{ID: row.ID, WorkspaceID: row.WorkspaceID, CreatedAt: row.CreatedAt}
	if err := json.Unmarshal(row.Graph, &v.Graph); err != nil {
		return Version{}, fmt.Errorf("decode graph of version %s: %w", row.ID, err)
	}
	return v, nil
}
