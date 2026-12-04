package kernel

import (
	"encoding/json"
	"fmt"
	"maps"
	"time"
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

func (r RunState) awaits(in StepResult) bool {
	return r.Status == RunRunning && in.NodeID != "" && in.NodeID == r.Current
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
