package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/engine"
)

type fakeRedriver struct {
	node  string
	err   error
	calls []redriveArgs
}

func (f *fakeRedriver) Redrive(_ context.Context, workspaceID, runID string) (string, error) {
	f.calls = append(f.calls, redriveArgs{workspaceID: workspaceID, runID: runID})
	return f.node, f.err
}

func TestRedriveReportsTheReopenedNode(t *testing.T) {
	a, err := parseRedrive([]string{"--workspace", "acme", "run-1"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	f := &fakeRedriver{node: "notify"}
	var out strings.Builder

	if err := redrive(t.Context(), f, a, &out); err != nil {
		t.Fatalf("redrive: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != (redriveArgs{workspaceID: "acme", runID: "run-1"}) {
		t.Errorf("calls = %+v, want one for run-1 in acme", f.calls)
	}
	if got := out.String(); !strings.Contains(got, "run-1") || !strings.Contains(got, `"notify"`) {
		t.Errorf("output = %q, want the run and the reopened node", got)
	}
}

func TestRedriveReturnsWhyTheRunCannotBeReopened(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"completed or in progress", engine.ErrRunNotFailed},
		{"another workspace or nonexistent", engine.ErrRunNotFound},
		{"failed for another reason", engine.ErrNotRedrivable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			err := redrive(t.Context(), &fakeRedriver{err: tt.err}, redriveArgs{workspaceID: "acme", runID: "run-1"}, &out)

			if !errors.Is(err, tt.err) || !strings.Contains(err.Error(), "run-1") {
				t.Errorf("err = %v, want %v naming the run", err, tt.err)
			}
			if out.Len() != 0 {
				t.Errorf("output = %q, want nothing on a refused redrive", out.String())
			}
		})
	}
}

func TestRedriveNeedsAWorkspaceAndOneRunID(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"nothing", nil},
		{"no workspace", []string{"run-1"}},
		{"empty workspace", []string{"--workspace", "", "run-1"}},
		{"no run id", []string{"--workspace", "acme"}},
		{"two run ids", []string{"--workspace", "acme", "run-1", "run-2"}},
		{"unknown flag", []string{"--workspace", "acme", "--all", "run-1"}},
		{"run id before the flag", []string{"run-1", "--workspace", "acme"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseRedrive(tt.args); !errors.Is(err, ErrUsage) {
				t.Errorf("parse %q: err = %v, want ErrUsage", tt.args, err)
			}
		})
	}
}

func TestParseRefusesAnUnknownRoleAndArgumentsARoleDoesNotTake(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want error
	}{
		{"nothing", nil, ErrUsage},
		{"unknown role", []string{"nope"}, ErrUnknownRole},
		{"api with an argument", []string{"api", "extra"}, ErrUsage},
		{"worker with an argument", []string{"worker", "extra"}, ErrUsage},
		{"migrate with an argument", []string{"migrate", "extra"}, ErrUsage},
		{"redrive without a run id", []string{"redrive", "--workspace", "acme"}, ErrUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse(tt.args); !errors.Is(err, tt.want) {
				t.Errorf("parse %q: err = %v, want %v", tt.args, err, tt.want)
			}
		})
	}
}

func TestParseReadsTheRoleAndTheRedriveArguments(t *testing.T) {
	for _, role := range []string{"api", "worker", "migrate"} {
		if c, err := Parse([]string{role}); err != nil || c.Role != role {
			t.Errorf("parse %s = %+v, %v", role, c, err)
		}
	}
	c, err := Parse([]string{"redrive", "--workspace", "acme", "run-1"})
	if err != nil || c.Role != "redrive" || c.redrive != (redriveArgs{workspaceID: "acme", runID: "run-1"}) {
		t.Errorf("parse redrive = %+v, %v; want run-1 in acme", c, err)
	}
}
