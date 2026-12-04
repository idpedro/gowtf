package kernel

import (
	"encoding/json"
	"fmt"
	"time"
)

type StepStatus string

const (
	StepCompleted StepStatus = "completed"
	StepFailed    StepStatus = "failed"
)

type StepResult struct {
	NodeID   string          `json:"node_id"`
	Status   StepStatus      `json:"status"`
	Output   json.RawMessage `json:"output,omitempty"`
	Branch   Branch          `json:"branch,omitempty"`
	Error    *StepError      `json:"error,omitempty"`
	Started  time.Time       `json:"started"`
	Finished time.Time       `json:"finished"`
}

type StepError struct {
	Message string `json:"message"`
}

func (s StepResult) failure() string {
	switch s.Status {
	case StepCompleted:
		return ""
	case StepFailed:
		msg := "no error reported"
		if s.Error != nil {
			msg = s.Error.Message
		}
		return fmt.Sprintf("node %q failed: %s", s.NodeID, msg)
	default:
		return fmt.Sprintf("node %q reported unknown status %q", s.NodeID, s.Status)
	}
}
