package run

import (
	"errors"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

var (
	ErrNotFound  = errors.New("run not found")
	ErrLeaseLost = errors.New("lease lost: another worker owns this job")
)

type Job struct {
	ID          string
	WorkspaceID string
	RunID       string
	NodeID      string
	LeaseToken  int64
	Attempt     int
}

func (j Job) Starts() bool { return j.NodeID == "" }

func (j Job) IdempotencyKey() string { return kernel.IdempotencyKey(j.RunID, j.NodeID) }

type Run struct {
	WorkspaceID string
	VersionID   string
	State       kernel.RunState
}
