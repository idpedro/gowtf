package condition

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

const Type = "condition"

type Op string

const (
	OpEq       Op = "eq"
	OpNeq      Op = "neq"
	OpGt       Op = "gt"
	OpGte      Op = "gte"
	OpLt       Op = "lt"
	OpLte      Op = "lte"
	OpContains Op = "contains"
	OpIn       Op = "in"
	OpExists   Op = "exists"
)

var Spec = nodes.Spec{
	Type:        Type,
	Kind:        nodes.KindCompute,
	Branches:    []string{"true", "false"},
	ParseConfig: func(raw json.RawMessage) (any, error) { return Parse(raw) },
}

type Predicate struct{}

func (Predicate) Check(config any, run nodes.Run) (bool, error) {
	e, ok := config.(Expr)
	if !ok {
		return false, fmt.Errorf("condition: config is %T, want a parsed condition.Expr", config)
	}
	return e.eval(run)
}

type Expr interface {
	eval(run nodes.Run) (bool, error)
}

type all []Expr

type some []Expr

type comparison struct {
	path nodes.Path
	op   Op
	want any
}

func Parse(raw json.RawMessage) (Expr, error) {
	return parse(raw, "")
}

func parse(raw json.RawMessage, at string) (Expr, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil || keys == nil {
		return nil, located(at, "want an object with and, or, or path and op")
	}
	for _, group := range []string{"and", "or"} {
		if _, ok := keys[group]; !ok {
			continue
		}
		if len(keys) > 1 {
			return nil, located(at, "%s must be the only field", group)
		}
		return parseGroup(group, keys[group], at)
	}
	return parseComparison(keys, at)
}

func parseGroup(group string, raw json.RawMessage, at string) (Expr, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return nil, located(at, "%s needs a non-empty list", group)
	}
	exprs := make([]Expr, len(items))
	for i, item := range items {
		e, err := parse(item, fmt.Sprintf("%s%s[%d]", prefix(at), group, i))
		if err != nil {
			return nil, err
		}
		exprs[i] = e
	}
	if group == "and" {
		return all(exprs), nil
	}
	return some(exprs), nil
}

func parseComparison(keys map[string]json.RawMessage, at string) (Expr, error) {
	for k := range keys {
		if k != "path" && k != "op" && k != "value" {
			return nil, located(at, "unknown field %q", k)
		}
	}
	var c comparison
	var path string
	if err := json.Unmarshal(keys["path"], &path); err != nil || path == "" {
		return nil, located(at, "path must be a non-empty string")
	}
	p, err := nodes.ParsePath(path)
	if err != nil {
		return nil, located(at, "%v", err)
	}
	c.path = p
	if err := json.Unmarshal(keys["op"], &c.op); err != nil || c.op == "" {
		return nil, located(at, "op must be a non-empty string")
	}

	value, hasValue := keys["value"]
	if c.op == OpExists {
		if hasValue {
			return nil, located(at, "exists takes no value")
		}
		return c, nil
	}
	if !hasValue {
		return nil, located(at, "%s needs a value", c.op)
	}
	if err := json.Unmarshal(value, &c.want); err != nil {
		return nil, located(at, "invalid value: %v", err)
	}

	switch c.op {
	case OpEq, OpNeq, OpContains:
	case OpGt, OpGte, OpLt, OpLte:
		if _, ok := c.want.(float64); !ok {
			return nil, located(at, "%s compares numbers, got %s", c.op, value)
		}
	case OpIn:
		if _, ok := c.want.([]any); !ok {
			return nil, located(at, "in needs a list, got %s", value)
		}
	default:
		return nil, located(at, "unknown operator %q", c.op)
	}
	return c, nil
}

func prefix(at string) string {
	if at == "" {
		return ""
	}
	return at + "."
}

func located(at, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if at == "" {
		return errors.New("condition: " + msg)
	}
	return fmt.Errorf("condition: %s: %s", at, msg)
}

func (a all) eval(run nodes.Run) (bool, error) {
	for _, e := range a {
		ok, err := e.eval(run)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

func (s some) eval(run nodes.Run) (bool, error) {
	for _, e := range s {
		ok, err := e.eval(run)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func (c comparison) eval(run nodes.Run) (bool, error) {
	got, found, err := run.Lookup(c.path)
	if err != nil {
		return false, fmt.Errorf("condition: look up %s: %w", c.path, err)
	}

	switch c.op {
	case OpExists:
		return found, nil
	case OpNeq:
		return !found || !reflect.DeepEqual(got, c.want), nil
	}
	if !found {
		return false, nil
	}

	switch c.op {
	case OpEq:
		return reflect.DeepEqual(got, c.want), nil
	case OpIn:
		return slices.ContainsFunc(c.want.([]any), func(v any) bool { return reflect.DeepEqual(got, v) }), nil
	case OpContains:
		return contains(c.path, got, c.want)
	default:
		return compare(c.path, c.op, got, c.want.(float64))
	}
}

func contains(p nodes.Path, got, want any) (bool, error) {
	switch g := got.(type) {
	case string:
		w, ok := want.(string)
		if !ok {
			return false, fmt.Errorf("condition: %s is a string; contains needs a string value, got %T", p, want)
		}
		return strings.Contains(g, w), nil
	case []any:
		return slices.ContainsFunc(g, func(v any) bool { return reflect.DeepEqual(v, want) }), nil
	default:
		return false, fmt.Errorf("condition: contains needs a string or a list at %s, got %T", p, got)
	}
}

func compare(p nodes.Path, op Op, got any, want float64) (bool, error) {
	n, ok := got.(float64)
	if !ok {
		return false, fmt.Errorf("condition: %s compares numbers, but %s is %T", op, p, got)
	}
	switch op {
	case OpGt:
		return n > want, nil
	case OpGte:
		return n >= want, nil
	case OpLt:
		return n < want, nil
	default:
		return n <= want, nil
	}
}
