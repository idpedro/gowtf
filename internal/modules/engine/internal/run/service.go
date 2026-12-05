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

var ErrNoWorkspace = errors.New("run: a run needs a workspace")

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

func (s *Store) Claim(ctx context.Context, limit int, lease time.Duration, now time.Time) ([]Job, error) {
	if limit <= 0 {
		return nil, nil
	}
	jobs, err := s.repo.claim(ctx, s.db, limit, lease)
	if err != nil || len(jobs) == 0 {
		return nil, err
	}
	summaries, err := s.closeEarlierAttempts(ctx, jobs, now)
	if err != nil {
		return nil, errors.Join(err, s.releaseAll(ctx, jobs))
	}
	claimed := make([]Job, len(jobs))
	for i, j := range jobs {
		sum := summaries[j.ID]
		j.FinishedAttempts, j.Uncertain = sum.finished, sum.uncertain
		claimed[i] = j
	}
	return claimed, nil
}

func (s *Store) closeEarlierAttempts(ctx context.Context, jobs []Job, now time.Time) (map[string]attemptSummary, error) {
	if err := s.repo.closeUncertainAttempts(ctx, s.db, jobs, now); err != nil {
		return nil, err
	}
	return s.repo.summarizeAttempts(ctx, s.db, jobs)
}

func (s *Store) releaseAll(ctx context.Context, jobs []Job) error {
	var errs []error
	for _, j := range jobs {
		if _, err := s.repo.release(ctx, s.db, j, 0); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Store) StartAttempt(ctx context.Context, job Job, started time.Time) error {
	return s.repo.startAttempt(ctx, s.db, job, started)
}

func (s *Store) ExtendLease(ctx context.Context, job Job, lease time.Duration) (bool, error) {
	return s.repo.extendLease(ctx, s.db, job, lease)
}

func (s *Store) Release(ctx context.Context, job Job, delay time.Duration) (bool, error) {
	return s.repo.release(ctx, s.db, job, delay)
}

func (s *Store) Load(ctx context.Context, workspaceID, runID string) (Run, error) {
	return s.repo.get(ctx, s.db, workspaceID, runID)
}

func (s *Store) Redrive(ctx context.Context, workspaceID, runID string) (string, error) {
	var nodeID string
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		r, err := s.repo.get(ctx, tx, workspaceID, runID)
		if err != nil {
			return err
		}
		dead, found, err := s.repo.deadJob(ctx, tx, workspaceID, runID)
		switch {
		case err != nil:
			return err
		case !found && r.State.Status != kernel.RunFailed:
			return kernel.ErrNotFailed
		case !found:
			return ErrNotDead
		}
		reopened, err := r.State.Reopen(dead.NodeID)
		if err != nil {
			return err
		}
		if err := s.repo.reopen(ctx, tx, workspaceID, reopened); err != nil {
			return err
		}
		nodeID = dead.NodeID
		return s.repo.redrive(ctx, tx, dead)
	})
	if err != nil {
		return "", err
	}
	return nodeID, nil
}

func (s *Store) Retry(ctx context.Context, job Job, delay time.Duration, lastError string, failedAt time.Time) error {
	return pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := s.repo.retry(ctx, tx, job, delay, lastError); err != nil {
			return err
		}
		return s.repo.finishAttempt(ctx, tx, job, outcomeRetry, lastError, failedAt)
	})
}

func (s *Store) Commit(ctx context.Context, job Job, before, after kernel.RunState, cmds []kernel.Command) error {
	finish := func(tx pgx.Tx) error {
		if err := s.repo.finish(ctx, tx, job); err != nil {
			return err
		}
		step, ok := jobStep(job, before, after)
		if !ok {
			return nil
		}
		o, reason := stepOutcome(step)
		return s.repo.finishAttempt(ctx, tx, job, o, reason, step.Finished)
	}
	return s.commit(ctx, job, finish, before, after, cmds)
}

func (s *Store) Bury(ctx context.Context, job Job, lastError string, before, after kernel.RunState, cmds []kernel.Command) error {
	return s.bury(ctx, job, lastError, outcomeFailed, lastError, before, after, cmds)
}

func (s *Store) BuryUncertain(ctx context.Context, job Job, lastError, cause string, before, after kernel.RunState, cmds []kernel.Command) error {
	return s.bury(ctx, job, lastError, outcomeUncertain, cause, before, after, cmds)
}

func (s *Store) bury(ctx context.Context, job Job, lastError string, o outcome, attemptError string, before, after kernel.RunState, cmds []kernel.Command) error {
	bury := func(tx pgx.Tx) error {
		if err := s.repo.bury(ctx, tx, job, lastError); err != nil {
			return err
		}
		step, ok := jobStep(job, before, after)
		if !ok {
			return nil
		}
		return s.repo.finishAttempt(ctx, tx, job, o, attemptError, step.Finished)
	}
	return s.commit(ctx, job, bury, before, after, cmds)
}

func jobStep(job Job, before, after kernel.RunState) (kernel.StepResult, bool) {
	step, added := after.Steps[job.NodeID]
	if _, seen := before.Steps[job.NodeID]; !added || seen {
		return kernel.StepResult{}, false
	}
	return step, true
}

func stepOutcome(step kernel.StepResult) (outcome, string) {
	switch {
	case step.Status == kernel.StepCompleted:
		return outcomeCompleted, ""
	case step.Error != nil:
		return outcomeFailed, step.Error.Message
	default:
		return outcomeFailed, ""
	}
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
			redrive := 0
			if id == job.NodeID {
				redrive = job.Redrive
			}
			if err := s.repo.insertStep(ctx, tx, job.WorkspaceID, job.RunID, redrive, after.Steps[id]); err != nil {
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
