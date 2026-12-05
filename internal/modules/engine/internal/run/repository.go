package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
	"github.com/idpedro/gowtf/internal/modules/engine/internal/store"
)

const (
	invalidTextRepresentation = "22P02"
	dataExceptionClass        = "22"
)

type repository struct{}

func (repository) insertRun(ctx context.Context, db store.DBTX, workspaceID, versionID string, trigger json.RawMessage) (string, error) {
	id, err := store.New(db).InsertRun(ctx, store.InsertRunParams{
		WorkspaceID:       workspaceID,
		WorkflowVersionID: versionID,
		TriggerEvent:      trigger,
	})
	if err != nil {
		return "", fmt.Errorf("insert run: %w", err)
	}
	return id, nil
}

func (repository) get(ctx context.Context, db store.DBTX, workspaceID, id string) (Run, error) {
	q := store.New(db)
	row, err := q.GetRun(ctx, store.GetRunParams{WorkspaceID: workspaceID, ID: id})
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows),
		errors.As(err, &pgErr) && pgErr.Code == invalidTextRepresentation:
		return Run{}, ErrNotFound
	case err != nil:
		return Run{}, fmt.Errorf("get run %s: %w", id, err)
	}
	steps, err := q.ListSteps(ctx, store.ListStepsParams{WorkspaceID: workspaceID, RunID: id})
	if err != nil {
		return Run{}, fmt.Errorf("list steps of run %s: %w", id, err)
	}

	state := kernel.RunState{
		ID:         row.ID,
		Status:     kernel.RunStatus(row.Status),
		Trigger:    row.TriggerEvent,
		Steps:      make(map[string]kernel.StepResult, len(steps)),
		Current:    deref(row.CurrentNode),
		Failure:    deref(row.Failure),
		StartedAt:  derefTime(row.StartedAt),
		FinishedAt: derefTime(row.FinishedAt),
	}
	for _, s := range steps {
		if supersededByRedrive := state.Awaits(s.NodeID); supersededByRedrive {
			continue
		}
		step := kernel.StepResult{
			NodeID:   s.NodeID,
			Status:   kernel.StepStatus(s.Status),
			Output:   s.Output,
			Branch:   kernel.Branch(deref(s.Branch)),
			Started:  s.StartedAt,
			Finished: s.FinishedAt,
		}
		if s.Error != nil {
			step.Error = &kernel.StepError{}
			if err := json.Unmarshal(s.Error, step.Error); err != nil {
				return Run{}, fmt.Errorf("decode error of step %s: %w", s.NodeID, err)
			}
		}
		state.Steps[s.NodeID] = step
	}
	return Run{WorkspaceID: row.WorkspaceID, VersionID: row.WorkflowVersionID, State: state}, nil
}

func (repository) update(ctx context.Context, db store.DBTX, workspaceID string, s kernel.RunState) error {
	n, err := store.New(db).UpdateRun(ctx, store.UpdateRunParams{
		WorkspaceID: workspaceID,
		ID:          s.ID,
		Status:      string(s.Status),
		CurrentNode: ref(s.Current),
		Failure:     ref(s.Failure),
		StartedAt:   refTime(s.StartedAt),
		FinishedAt:  refTime(s.FinishedAt),
	})
	if err != nil {
		return fmt.Errorf("update run %s: %w", s.ID, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (repository) reopen(ctx context.Context, db store.DBTX, workspaceID string, s kernel.RunState) error {
	n, err := store.New(db).ReopenRun(ctx, store.ReopenRunParams{
		WorkspaceID: workspaceID,
		ID:          s.ID,
		Status:      string(s.Status),
		CurrentNode: ref(s.Current),
		Failure:     ref(s.Failure),
		FinishedAt:  refTime(s.FinishedAt),
	})
	if err != nil {
		return fmt.Errorf("reopen run %s: %w", s.ID, err)
	}
	if n == 0 {
		return kernel.ErrNotFailed
	}
	return nil
}

func (repository) insertStep(ctx context.Context, db store.DBTX, workspaceID, runID string, redrive int, s kernel.StepResult) error {
	var stepErr []byte
	if s.Error != nil {
		var err error
		if stepErr, err = json.Marshal(s.Error); err != nil {
			return fmt.Errorf("encode error of step %s: %w", s.NodeID, err)
		}
	}
	err := store.New(db).InsertStep(ctx, store.InsertStepParams{
		WorkspaceID: workspaceID,
		RunID:       runID,
		NodeID:      s.NodeID,
		Redrive:     int32(redrive), //nolint:gosec // a job is redriven by hand, far below the int32 limit
		Status:      string(s.Status),
		Branch:      ref(string(s.Branch)),
		Output:      s.Output,
		Error:       stepErr,
		StartedAt:   s.Started,
		FinishedAt:  s.Finished,
	})
	if err != nil {
		return fmt.Errorf("insert step %s: %w", s.NodeID, rejected(err))
	}
	return nil
}

func (repository) enqueue(ctx context.Context, db store.DBTX, workspaceID, runID, nodeID string) error {
	err := store.New(db).EnqueueJob(ctx, store.EnqueueJobParams{WorkspaceID: workspaceID, RunID: runID, NodeID: ref(nodeID)})
	if err != nil {
		return fmt.Errorf("enqueue job for run %s: %w", runID, err)
	}
	return nil
}

func (repository) claim(ctx context.Context, db store.DBTX, limit int, lease time.Duration) ([]Job, error) {
	rows, err := store.New(db).ClaimJobs(ctx, store.ClaimJobsParams{MaxJobs: int32(limit), LeaseMs: lease.Milliseconds()}) //nolint:gosec // limit is bounded by the worker's free slots
	if err != nil {
		return nil, fmt.Errorf("claim jobs: %w", err)
	}
	jobs := make([]Job, len(rows))
	for i, r := range rows {
		jobs[i] = Job{
			ID:           r.ID,
			WorkspaceID:  r.WorkspaceID,
			RunID:        r.RunID,
			NodeID:       deref(r.NodeID),
			LeaseToken:   r.LeaseToken,
			Attempt:      int(r.Attempt),
			Released:     int(r.Released),
			Redrive:      int(r.Redrive),
			RedriveToken: r.RedriveToken,
		}
	}
	return jobs, nil
}

func (repository) deadJob(ctx context.Context, db store.DBTX, workspaceID, runID string) (Job, error) {
	r, err := store.New(db).GetDeadJob(ctx, store.GetDeadJobParams{WorkspaceID: workspaceID, RunID: runID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Job{}, nil
	case err != nil:
		return Job{}, fmt.Errorf("find the dead job of run %s: %w", runID, err)
	}
	return Job{ID: r.ID, WorkspaceID: workspaceID, RunID: runID, NodeID: deref(r.NodeID)}, nil
}

func (repository) redrive(ctx context.Context, db store.DBTX, j Job) error {
	n, err := store.New(db).RedriveJob(ctx, store.RedriveJobParams{ID: j.ID, WorkspaceID: j.WorkspaceID})
	if err != nil {
		return fmt.Errorf("redrive job %s: %w", j.ID, err)
	}
	if n == 0 {
		return fmt.Errorf("redrive job %s: %w", j.ID, ErrNotDead)
	}
	return nil
}

func (repository) finish(ctx context.Context, db store.DBTX, j Job) error {
	n, err := store.New(db).FinishJob(ctx, store.FinishJobParams{ID: j.ID, WorkspaceID: j.WorkspaceID, LeaseToken: j.LeaseToken})
	if err != nil {
		return fmt.Errorf("finish job %s: %w", j.ID, err)
	}
	if n == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (repository) retry(ctx context.Context, db store.DBTX, j Job, delay time.Duration, lastError string) error {
	n, err := store.New(db).RetryJob(ctx, store.RetryJobParams{
		ID:          j.ID,
		WorkspaceID: j.WorkspaceID,
		LeaseToken:  j.LeaseToken,
		DelayMs:     delay.Milliseconds(),
		LastError:   lastError,
	})
	if err != nil {
		return fmt.Errorf("retry job %s: %w", j.ID, rejected(err))
	}
	if n == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (repository) bury(ctx context.Context, db store.DBTX, j Job, lastError string) error {
	n, err := store.New(db).BuryJob(ctx, store.BuryJobParams{ID: j.ID, WorkspaceID: j.WorkspaceID, LeaseToken: j.LeaseToken, LastError: lastError})
	if err != nil {
		return fmt.Errorf("move job %s to the dead letter: %w", j.ID, rejected(err))
	}
	if n == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (repository) closeUncertainAttempts(ctx context.Context, db store.DBTX, jobs []Job, now time.Time) error {
	ids, workspaces := jobKeys(jobs)
	err := store.New(db).CloseUncertainAttempts(ctx, store.CloseUncertainAttemptsParams{Now: now, JobIds: ids, WorkspaceIds: workspaces})
	if err != nil {
		return fmt.Errorf("close uncertain attempts: %w", err)
	}
	return nil
}

type attemptSummary struct {
	finished  int
	uncertain bool
}

func (repository) summarizeAttempts(ctx context.Context, db store.DBTX, jobs []Job) (map[string]attemptSummary, error) {
	ids, workspaces := jobKeys(jobs)
	rows, err := store.New(db).SummarizeAttempts(ctx, store.SummarizeAttemptsParams{JobIds: ids, WorkspaceIds: workspaces})
	if err != nil {
		return nil, fmt.Errorf("summarize attempts: %w", err)
	}
	byJob := make(map[string]attemptSummary, len(rows))
	for _, r := range rows {
		byJob[r.ID] = attemptSummary{finished: int(r.Finished), uncertain: r.Uncertain > 0}
	}
	return byJob, nil
}

func jobKeys(jobs []Job) (ids, workspaces []string) {
	ids, workspaces = make([]string, len(jobs)), make([]string, len(jobs))
	for i, j := range jobs {
		ids[i], workspaces[i] = j.ID, j.WorkspaceID
	}
	return ids, workspaces
}

func (repository) startAttempt(ctx context.Context, db store.DBTX, j Job, started time.Time) error {
	n, err := store.New(db).StartAttempt(ctx, store.StartAttemptParams{
		ID:          j.ID,
		WorkspaceID: j.WorkspaceID,
		LeaseToken:  j.LeaseToken,
		StartedAt:   started,
	})
	if err != nil {
		return fmt.Errorf("start attempt of job %s: %w", j.ID, err)
	}
	if n == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (repository) finishAttempt(ctx context.Context, db store.DBTX, j Job, o outcome, reason string, finished time.Time) error {
	err := store.New(db).FinishAttempt(ctx, store.FinishAttemptParams{
		Outcome:     string(o),
		Error:       ref(reason),
		FinishedAt:  finished,
		WorkspaceID: j.WorkspaceID,
		RunID:       j.RunID,
		NodeID:      j.NodeID,
		LeaseToken:  j.LeaseToken,
	})
	if err != nil {
		return fmt.Errorf("finish attempt of job %s: %w", j.ID, rejected(err))
	}
	return nil
}

func (repository) extendLease(ctx context.Context, db store.DBTX, j Job, lease time.Duration) (bool, error) {
	n, err := store.New(db).ExtendLease(ctx, store.ExtendLeaseParams{
		ID:          j.ID,
		WorkspaceID: j.WorkspaceID,
		LeaseToken:  j.LeaseToken,
		LeaseMs:     lease.Milliseconds(),
	})
	if err != nil {
		return false, fmt.Errorf("extend lease of job %s: %w", j.ID, err)
	}
	return n == 1, nil
}

func (repository) release(ctx context.Context, db store.DBTX, j Job, delay time.Duration) (bool, error) {
	n, err := store.New(db).ReleaseJob(ctx, store.ReleaseJobParams{
		ID:          j.ID,
		WorkspaceID: j.WorkspaceID,
		LeaseToken:  j.LeaseToken,
		DelayMs:     delay.Milliseconds(),
	})
	if err != nil {
		return false, fmt.Errorf("release job %s: %w", j.ID, err)
	}
	return n == 1, nil
}

func rejected(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, dataExceptionClass) {
		return &RejectedError{Err: pgErr}
	}
	return err
}

func ref(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func refTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func derefTime(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
