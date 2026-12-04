package run

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

var ErrNoWorkspace = errors.New("run needs a workspace")

type Store struct {
	db   *pgxpool.Pool
	repo repository
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

func (s *Store) Start(ctx context.Context, workspaceID, versionID string, trigger json.RawMessage) (string, error) {
	if workspaceID == "" {
		return "", ErrNoWorkspace
	}
	var id string
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var err error
		if id, err = s.repo.insertRun(ctx, tx, workspaceID, versionID, trigger); err != nil {
			return err
		}
		return s.repo.enqueue(ctx, tx, workspaceID, id, "")
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func (s *Store) Claim(ctx context.Context, limit int, lease time.Duration) ([]Job, error) {
	if limit <= 0 {
		return nil, nil
	}
	return s.repo.claim(ctx, s.db, limit, lease)
}

func (s *Store) ExtendLease(ctx context.Context, job Job, lease time.Duration) (bool, error) {
	return s.repo.extendLease(ctx, s.db, job, lease)
}

func (s *Store) Release(ctx context.Context, job Job) (bool, error) {
	return s.repo.release(ctx, s.db, job)
}

func (s *Store) Load(ctx context.Context, workspaceID, runID string) (Run, error) {
	return s.repo.get(ctx, s.db, workspaceID, runID)
}

func (s *Store) Retry(ctx context.Context, job Job, delay time.Duration, lastError string) error {
	return s.repo.retry(ctx, s.db, job, delay, lastError)
}

func (s *Store) Commit(ctx context.Context, job Job, before, after kernel.RunState, cmds []kernel.Command) error {
	finish := func(tx pgx.Tx) error { return s.repo.finish(ctx, tx, job) }
	return s.commit(ctx, job, finish, before, after, cmds)
}

func (s *Store) Bury(ctx context.Context, job Job, lastError string, before, after kernel.RunState, cmds []kernel.Command) error {
	bury := func(tx pgx.Tx) error { return s.repo.bury(ctx, tx, job, lastError) }
	return s.commit(ctx, job, bury, before, after, cmds)
}

func (s *Store) commit(ctx context.Context, job Job, settle func(pgx.Tx) error, before, after kernel.RunState, cmds []kernel.Command) error {
	return pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := settle(tx); err != nil {
			return err
		}
		for _, id := range slices.Sorted(maps.Keys(after.Steps)) {
			if _, seen := before.Steps[id]; seen {
				continue
			}
			if err := s.repo.insertStep(ctx, tx, job.WorkspaceID, job.RunID, after.Steps[id]); err != nil {
				return err
			}
		}
		if err := s.repo.update(ctx, tx, job.WorkspaceID, after); err != nil {
			return err
		}
		for _, c := range cmds {
			if a, ok := c.(kernel.RunAction); ok {
				if err := s.repo.enqueue(ctx, tx, job.WorkspaceID, job.RunID, a.NodeID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
