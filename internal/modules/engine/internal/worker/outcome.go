package worker

import (
	"time"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

type attemptKind int

const (
	succeeded attemptKind = iota + 1
	transient
	permanent
	uncertain
)

type attempt struct {
	step kernel.StepResult
	kind attemptKind
}

type outcome interface{ isOutcome() }

type advanced struct {
	after kernel.RunState
	cmds  []kernel.Command
}

type retry struct {
	delay time.Duration
	step  kernel.StepResult
}

type buried struct {
	reason string
	after  kernel.RunState
	cmds   []kernel.Command
}

type buriedUncertain struct {
	cause string
	after kernel.RunState
	cmds  []kernel.Command
}

func (advanced) isOutcome()        {}
func (retry) isOutcome()           {}
func (buried) isOutcome()          {}
func (buriedUncertain) isOutcome() {}
