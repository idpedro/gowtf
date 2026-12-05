package run

import (
	"errors"
	"fmt"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

var (
	ErrNotFound  = errors.New("run: not found")
	ErrLeaseLost = errors.New("run: lease lost: another worker owns this job")
	ErrNotDead   = errors.New("run: the run has no job in the dead letter")
)

type RejectedError struct {
	Err error
}

func (e *RejectedError) Error() string {
	return fmt.Sprintf("run: the database rejected the data: %v", e.Err)
}

func (e *RejectedError) Unwrap() error { return e.Err }

type Job struct {
	ID               string
	WorkspaceID      string
	RunID            string
	NodeID           string
	LeaseToken       int64
	Attempt          int
	Released         int
	Redrive          int
	RedriveToken     int64
	FinishedAttempts int
	Uncertain        bool
}

func (j Job) Starts() bool { return j.NodeID == "" }

func (j Job) IdempotencyKey() string { return kernel.IdempotencyKey(j.RunID, j.NodeID) }

func (j Job) ClaimsWithoutResult() int64 {
	return j.LeaseToken - j.RedriveToken - int64(j.Released) - int64(j.FinishedAttempts)
}

type outcome string

const (
	outcomeCompleted outcome = "completed"
	outcomeFailed    outcome = "failed"
	outcomeRetry     outcome = "retry"
	outcomeUncertain outcome = "uncertain"
)

type Run struct {
	WorkspaceID string
	VersionID   string
	State       kernel.RunState
}
