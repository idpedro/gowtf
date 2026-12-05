package main

import (
	"strings"
	"testing"
)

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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "postgres://gowtf@127.0.0.1:1/gowtf?connect_timeout=1")
			var stdout, stderr strings.Builder

			if code := run(tt.args, &stdout, &stderr); code != tt.code {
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
