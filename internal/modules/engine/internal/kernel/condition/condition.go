package condition

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/idpedro/gowtf/internal/modules/engine/internal/kernel"
)

const Type = "condition"

type Op string

const (
	OpEq     Op = "eq"
	OpNeq    Op = "neq"
	OpGt     Op = "gt"
	OpGte    Op = "gte"
	OpLt     Op = "lt"
	OpLte    Op = "lte"
	OpExists Op = "exists"
)

type Config struct {
	Path  string          `json:"path"`
	Op    Op              `json:"op"`
	Value json.RawMessage `json:"value,omitempty"`
}

type Node struct{}

func (Node) Check(n kernel.Node, run kernel.RunState) (bool, error) {
	cfg, err := parse(n.Config)
	if err != nil {
		return false, err
	}
	return cfg.matches(run)
}

func parse(raw json.RawMessage) (Config, error) {
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("invalid condition config: %w", err)
	}
	return cfg, nil
}

func (c Config) matches(run kernel.RunState) (bool, error) {
	got, found, err := resolve(run, c.Path)
	if err != nil {
		return false, err
	}
	if c.Op == OpExists {
		return found, nil
	}

	var want any
	if err := json.Unmarshal(c.Value, &want); err != nil {
		return false, fmt.Errorf("invalid value for %s: %w", c.Op, err)
	}

	switch c.Op {
	case OpEq:
		return found && reflect.DeepEqual(got, want), nil
	case OpNeq:
		return !found || !reflect.DeepEqual(got, want), nil
	case OpGt, OpGte, OpLt, OpLte:
		if !found {
			return false, nil
		}
		return compare(c.Op, got, want)
	default:
		return false, fmt.Errorf("unknown operator %q", c.Op)
	}
}

func compare(op Op, got, want any) (bool, error) {
	a, okA := got.(float64)
	b, okB := want.(float64)
	if !okA || !okB {
		return false, fmt.Errorf("%s compares numbers, got %T and %T", op, got, want)
	}
	switch op {
	case OpGt:
		return a > b, nil
	case OpGte:
		return a >= b, nil
	case OpLt:
		return a < b, nil
	default:
		return a <= b, nil
	}
}
