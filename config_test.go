package main

import (
	"strings"
	"testing"
)

// The Settings page opens the tab of the setting that an error names, so every
// error has to name one.
func TestSettingsErrorsNameTheSetting(t *testing.T) {
	tests := []struct {
		setting string
		value   any
	}{
		{"schedule.timezone", "Mars/Olympus"},
		{"schedule.days", []string{"Caturday"}},
		{"schedule.start", "25:00"},
		{"schedule.start", ""},
		{"schedule.stop_after", "7:3"},
		{"schedule.windows", []string{"Sunn 18:30-07:30"}},
		{"schedule.windows", make([]string, maxWindows+1)},
		{"budget.cutoff", "late"},
		{"budget.backoff", "soon"},
		{"budget.patterns", []string{"fine", "("}},
		{"budget.lost_session_pattern", "["},
		{"budget.max_retries", -1},
		{"budget.retry_minutes", 0.0},
		{"chains.pattern", "("},
		{"chains.pattern", "(a)"},
		{"chains.max_parallel_chains", 0},
		{"harness.timeout", "-1s"},
		{"harness.command", []string{}},
		{"harness.resume_command", []string{"claude"}},
		{"harness.extra_args", []string{"{extra_args}"}},
		{"report.url", "localhost"},
		{"report.request_timeout", "x"},
		{"report.retry_interval", "0s"},
		{"report.parallel", 0},
		{"report.chars_per_token", 0.0},
		{"report.reserved_output", 0},
		{"report.context_window", 4096},
		{"report.temperature", 2.1},
		{"report.temperature", -0.1},
		{"report.reasoning_effort", "huge"},
		{"folders.snapshot", "burn"},
		{"folders.run_id_format", "2006/01"},
		{"server.base_path", "night/"},
		{"server.port", 70000},
	}
	for _, test := range tests {
		c := defaults()
		section, key, _ := strings.Cut(test.setting, ".")
		c[section][key] = test.value
		_, err := effective("nightagent.yaml", c)
		if err == nil || !strings.HasPrefix(err.Error(), test.setting+" ") && !strings.HasPrefix(err.Error(), test.setting+":") {
			t.Errorf("%s = %v: the error must start with the setting: %v", test.setting, test.value, err)
		}
	}
	for missing, set := range map[string]string{"username": "password", "password": "username"} {
		c := defaults()
		c["server"][set] = "night"
		if _, err := effective("nightagent.yaml", c); err == nil || !strings.HasPrefix(err.Error(), "server."+missing+" ") {
			t.Errorf("without a %s, the error must start with it: %v", missing, err)
		}
	}
}
