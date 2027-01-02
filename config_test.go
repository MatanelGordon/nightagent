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
		{"folders.projects", ""},
		{"projects.temporary_days", 0},
		{"projects.clone_timeout", "soon"},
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

func TestSettingsOfProjects(t *testing.T) {
	c := defaults()
	if got := c["projects"]; c["folders"]["projects"] != "projects" || len(got) != 5 || got["temporary_days"] != 7 || got["warn_days"] != 2 || got["trash_days"] != 3 || got["min_free_gb"] != 5 || got["clone_timeout"] != "10m" {
		t.Errorf("the defaults are %v in %v", got, c["folders"]["projects"])
	}
	for _, limit := range []struct {
		key       string
		good, bad []any
	}{
		{"temporary_days", []any{1, 365}, []any{0, 366}},
		{"warn_days", []any{1, 30}, []any{0, 31}},
		{"trash_days", []any{1, 90}, []any{0, 91}},
		{"min_free_gb", []any{0, 10000}, []any{-1, 10001}},
		{"clone_timeout", []any{"1m", "2h"}, []any{"59s", "2h1s", "", "10"}},
	} {
		for i, value := range append(append([]any{}, limit.good...), limit.bad...) {
			c := defaults()
			c["projects"][limit.key] = value
			_, err := effective("nightagent.yaml", c)
			if good := i < len(limit.good); good && err != nil || !good && (err == nil || !strings.HasPrefix(err.Error(), "projects."+limit.key+" must be ")) {
				t.Errorf("projects.%s = %v: %v", limit.key, value, err)
			}
		}
	}
}

func TestSettingsOfProjectsFromVariables(t *testing.T) {
	t.Setenv("NIGHTAGENT_PROJECTS_TEMPORARY_DAYS", "30")
	t.Setenv("NIGHTAGENT_PROJECTS_CLONE_TIMEOUT", "20m")
	t.Setenv("NIGHTAGENT_FOLDERS_PROJECTS", "work")
	s, err := effective("nightagent.yaml", defaults())
	if err != nil || s.integer("projects", "temporary_days") != 30 || s.str("projects", "clone_timeout") != "20m" || s.str("folders", "projects") != "work" || s.env["projects.temporary_days"] != "NIGHTAGENT_PROJECTS_TEMPORARY_DAYS" {
		t.Errorf("the variables gave %+v, %v", s, err)
	}
	t.Setenv("NIGHTAGENT_PROJECTS_WARN_DAYS", "31")
	if _, err := effective("nightagent.yaml", defaults()); err == nil || !strings.HasPrefix(err.Error(), "projects.warn_days ") {
		t.Errorf("a variable beyond the limit: %v", err)
	}
}
