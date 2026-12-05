package app

import (
	"errors"
	"testing"
)

func TestEachRoleIsParsedAndSaysWhetherItRunsUntilStopped(t *testing.T) {
	tests := []struct {
		args             []string
		role             string
		runsUntilStopped bool
		redrive          redriveArgs
	}{
		{args: []string{"api"}, role: "api", runsUntilStopped: true},
		{args: []string{"worker"}, role: "worker", runsUntilStopped: true},
		{args: []string{"migrate"}, role: "migrate"},
		{args: []string{"redrive", "--workspace", "acme", "run-1"}, role: "redrive", redrive: redriveArgs{workspaceID: "acme", runID: "run-1"}},
	}
	for _, tt := range tests {
		t.Run(tt.role, func(t *testing.T) {
			c, err := Parse(tt.args)
			if err != nil {
				t.Fatalf("parse %q: %v", tt.args, err)
			}
			if c.Role() != tt.role || c.RunsUntilStopped() != tt.runsUntilStopped || c.redrive != tt.redrive {
				t.Errorf("parse %q = role %q, runs until stopped %v, redrive %+v; want %q, %v, %+v",
					tt.args, c.Role(), c.RunsUntilStopped(), c.redrive, tt.role, tt.runsUntilStopped, tt.redrive)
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
