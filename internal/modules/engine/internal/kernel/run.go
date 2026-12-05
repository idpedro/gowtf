package kernel

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"
)

var (
	ErrNotFailed       = errors.New("kernel: the run has not failed")
	ErrNotFailedOnNode = errors.New("kernel: the run did not fail on this node")
)

type RunStatus string

const (
	RunPending   RunStatus = "pending"
	RunRunning   RunStatus = "running"
	RunCompleted RunStatus = "completed"
	RunFailed    RunStatus = "failed"
)

type RunState struct {
	ID         string                `json:"id"`
	Status     RunStatus             `json:"status"`
	Trigger    json.RawMessage       `json:"trigger"`
	Steps      map[string]StepResult `json:"steps"`
	Current    string                `json:"current,omitempty"`
	Failure    string                `json:"failure,omitempty"`
	StartedAt  time.Time             `json:"started_at"`
	FinishedAt time.Time             `json:"finished_at"`
}

func (r RunState) Terminal() bool {
	return r.Status == RunCompleted || r.Status == RunFailed
}

func (r RunState) Awaits(nodeID string) bool {
	return r.Status == RunRunning && nodeID != "" && nodeID == r.Current
}

func (r RunState) start(now time.Time) RunState {
	r.Status = RunRunning
	r.StartedAt = now
	return r
}

func (r RunState) record(s StepResult) RunState {
	steps := make(map[string]StepResult, len(r.Steps)+1)
	maps.Copy(steps, r.Steps)
	steps[s.NodeID] = s
	r.Steps = steps
	return r
}

func (r RunState) await(nodeID string) RunState {
	r.Current = nodeID
	return r
}

func (r RunState) complete(now time.Time) (RunState, []Command) {
	r.Status = RunCompleted
	r.Current = ""
	r.FinishedAt = now
	return r, []Command{Complete{}}
}

func (r RunState) fail(now time.Time, reason string) (RunState, []Command) {
	r.Status = RunFailed
	r.Current = ""
	r.Failure = reason
	r.FinishedAt = now
	return r, []Command{Fail{Reason: reason}}
}

func (r RunState) failf(now time.Time, format string, args ...any) (RunState, []Command) {
	return r.fail(now, fmt.Sprintf(format, args...))
}

func (r RunState) Abort(now time.Time, reason string) RunState {
	if r.Terminal() {
		return r
	}
	r, _ = r.fail(now, reason)
	return r
}

func (r RunState) Reopen(nodeID string) (RunState, error) {
	if r.Status != RunFailed {
		return r, ErrNotFailed
	}
	if step, ok := r.Steps[nodeID]; !ok || step.Status != StepFailed {
		return r, fmt.Errorf("%w: %q", ErrNotFailedOnNode, nodeID)
	}
	steps := maps.Clone(r.Steps)
	delete(steps, nodeID)
	r.Steps = steps
	r.Status = RunRunning
	r.Current = nodeID
	r.Failure = ""
	r.FinishedAt = time.Time{}
	return r, nil
}
