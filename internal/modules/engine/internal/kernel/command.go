package kernel

import "encoding/json"

type Command interface{ isCommand() }

type RunAction struct {
	NodeID         string
	Type           string
	Config         json.RawMessage
	IdempotencyKey string
}

type Complete struct{}

type Fail struct{ Reason string }

func (RunAction) isCommand() {}
func (Complete) isCommand()  {}
func (Fail) isCommand()      {}

func IdempotencyKey(runID, nodeID string) string {
	return runID + ":" + nodeID
}
