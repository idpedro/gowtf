package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/idpedro/gowtf/internal/app"
	"github.com/idpedro/gowtf/internal/platform/config"
)

func succeeds(context.Context, app.Command, config.Config, *slog.Logger, io.Writer) error { return nil }

func TestTheExitCodeTellsAUsageErrorFromAFailure(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		code   int
		stderr string
	}{
		{name: "no role", args: nil, code: 2, stderr: usage},
		{name: "unknown role", args: []string{"nope"}, code: 2, stderr: usage},
		{name: "redrive without arguments", args: []string{"redrive"}, code: 2, stderr: usage},
		{name: "redrive without a workspace", args: []string{"redrive", "run-1"}, code: 2, stderr: usage},
		{name: "redrive that fails", args: []string{"redrive", "--workspace", "acme", "run-1"}, code: 1, stderr: "exited with error"},
		{name: "redrive with the run id first that fails", args: []string{"redrive", "run-1", "--workspace", "acme"}, code: 1, stderr: "exited with error"},
		{name: "redrive with a run id on each side of the workspace", args: []string{"redrive", "run-1", "--workspace", "acme", "run-2"}, code: 2, stderr: usage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "postgres://gowtf@127.0.0.1:1/gowtf?connect_timeout=1")
			var stdout, stderr strings.Builder

			if code := run(tt.args, &stdout, &stderr, app.Run); code != tt.code {
				t.Errorf("exit code = %d, want %d; stderr:\n%s", code, tt.code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.stderr) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.stderr)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", stdout.String())
			}
		})
	}
}

func TestBadArgumentsAreRefusedBeforeTheEnvironmentIsRead(t *testing.T) {
	tests := [][]string{
		nil,
		{"nope"},
		{"api", "extra"},
		{"worker", "extra"},
		{"migrate", "extra"},
		{"redrive"},
		{"redrive", "--workspace", "acme"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Setenv("DATABASE_URL", "")
			var stdout, stderr strings.Builder

			if code := run(args, &stdout, &stderr, succeeds); code != 2 {
				t.Errorf("exit code = %d, want 2; stderr:\n%s", code, stderr.String())
			}
			if strings.Contains(stderr.String(), "invalid configuration") {
				t.Errorf("stderr = %q, want the usage before the configuration is read", stderr.String())
			}
			if n := strings.Count(stderr.String(), "usage:"); n != 1 {
				t.Errorf("stderr says usage %d times, want once:\n%s", n, stderr.String())
			}
		})
	}
}

func TestOnlyARoleThatRunsUntilStoppedLogsThatItStopped(t *testing.T) {
	tests := []struct {
		args    []string
		stopped bool
	}{
		{args: []string{"api"}, stopped: true},
		{args: []string{"worker"}, stopped: true},
		{args: []string{"migrate"}, stopped: false},
		{args: []string{"redrive", "--workspace", "acme", "run-1"}, stopped: false},
	}
	for _, tt := range tests {
		t.Run(tt.args[0], func(t *testing.T) {
			t.Setenv("DATABASE_URL", "postgres://gowtf@127.0.0.1:1/gowtf")
			var stdout, stderr strings.Builder

			if code := run(tt.args, &stdout, &stderr, succeeds); code != 0 {
				t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr.String())
			}
			if got := strings.Contains(stderr.String(), "stopped"); got != tt.stopped {
				t.Errorf("logged stopped = %v, want %v; stderr:\n%s", got, tt.stopped, stderr.String())
			}
		})
	}
}
