package mailpittest

import "testing"

type verdict struct {
	testing.TB
	skipped, failed bool
}

func (v *verdict) Helper()      {}
func (v *verdict) Skip(...any)  { v.skipped = true }
func (v *verdict) Fatal(...any) { v.failed = true }

func env(vars map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
}

func TestNewSkipsOutsideCIAndFailsInCIWithoutMailpit(t *testing.T) {
	configured := map[string]string{"MAILPIT_URL": "http://127.0.0.1:8025", "NODES_SMTP_ADDR": "127.0.0.1:1025"}
	tests := []struct {
		name            string
		vars            map[string]string
		skipped, failed bool
	}{
		{name: "configured", vars: configured},
		{name: "configured in CI", vars: map[string]string{"MAILPIT_URL": configured["MAILPIT_URL"], "NODES_SMTP_ADDR": configured["NODES_SMTP_ADDR"], "CI": "true"}},
		{name: "missing locally", vars: map[string]string{}, skipped: true},
		{name: "half missing locally", vars: map[string]string{"MAILPIT_URL": configured["MAILPIT_URL"]}, skipped: true},
		{name: "missing in CI", vars: map[string]string{"CI": "true"}, failed: true},
		{name: "half missing in CI", vars: map[string]string{"NODES_SMTP_ADDR": configured["NODES_SMTP_ADDR"], "CI": "true"}, failed: true},
		{name: "missing with CI set but empty", vars: map[string]string{"CI": ""}, failed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &verdict{}

			m := newFromEnv(v, env(tt.vars))

			if v.skipped != tt.skipped || v.failed != tt.failed {
				t.Errorf("skipped = %v, failed = %v; want %v, %v", v.skipped, v.failed, tt.skipped, tt.failed)
			}
			if ok := !tt.skipped && !tt.failed; ok && (m.URL != configured["MAILPIT_URL"] || m.SMTPAddr != configured["NODES_SMTP_ADDR"]) {
				t.Errorf("Mailpit = %+v, want the configured addresses", m)
			}
		})
	}
}
