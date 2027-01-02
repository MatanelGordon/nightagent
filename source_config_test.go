package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func init() {
	registerSourceKind(sourceKind{
		Name: "config-test", Label: "Config test", Remote: true,
		Fields: []sourceField{
			{Key: "endpoint", Type: "text", Required: true},
			{Key: "token", Type: "text", Secret: true, Default: ""},
			{Key: "count", Type: "number", Default: 2},
			{Key: "active", Type: "bool", Default: true},
			{Key: "mode", Type: "choice", Choices: []string{"one", "two"}, Default: "one"},
		},
	})
}

func TestSourceConfig(t *testing.T) {
	load := func(t *testing.T, text string) (*settings, error) {
		t.Helper()
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, text)
		return loadSettings(file)
	}
	t.Run("absent", func(t *testing.T) {
		s, err := load(t, "")
		must(t, err)
		list := s.sourceList()
		if len(list) != 1 || list[0].ID != defaultSourceID || list[0].Kind != "folder" || !list[0].Enabled || list[0].ScheduleByName != s.flag("folders", "schedule_by_name") || len(s.storedSources) != 0 {
			t.Fatalf("implicit source = %+v, stored %+v", list, s.storedSources)
		}
	})
	t.Run("shape", func(t *testing.T) {
		for _, text := range []string{"sources: value\n", "sources: {id: one}\n", "sources: [one, two]\n"} {
			if _, err := load(t, text); err == nil || !strings.HasPrefix(err.Error(), "sources") {
				t.Errorf("%q gave %v", text, err)
			}
		}
	})
	t.Run("values and environment", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_SOURCE_TEAM_COUNT", "7")
		t.Setenv("NIGHTAGENT_SOURCE_TEAM_TOKEN", "environment-secret")
		s, err := load(t, "sources:\n  - id: default\n    priority: 40\n  - id: team\n    kind: config-test\n    name: Team\n    endpoint: example.com\n    timeout: 12s\n")
		must(t, err)
		team, ok := s.sourceNamed("team")
		if !ok || team.Name != "Team" || team.Priority != 50 || team.Timeout != 12*time.Second || team.Fields["count"] != 7 || team.Fields["active"] != true || team.Fields["token"] != "environment-secret" {
			t.Fatalf("team source = %+v, %v", team, ok)
		}
		if s.sourceEnv["team.count"] != "NIGHTAGENT_SOURCE_TEAM_COUNT" || s.sourceEnv["team.token"] != "NIGHTAGENT_SOURCE_TEAM_TOKEN" {
			t.Fatalf("environment = %v", s.sourceEnv)
		}
	})
	t.Run("invalid", func(t *testing.T) {
		cases := []string{
			"sources:\n  - id: Bad\n    kind: config-test\n    endpoint: x\n",
			"sources:\n  - id: one\n    kind: missing\n",
			"sources:\n  - id: one\n    kind: config-test\n    endpoint: x\n    extra: true\n",
			"sources:\n  - id: one\n    kind: config-test\n    endpoint: x\n  - id: one\n    kind: config-test\n    endpoint: y\n",
			"sources:\n  - id: default\n    kind: config-test\n",
			"sources:\n  - id: default\n    schedule_by_name: true\n",
			"sources:\n  - id: one\n    kind: config-test\n    endpoint: x\n    priority: 101\n",
			"sources:\n  - id: one\n    kind: config-test\n    endpoint: x\n    timeout: 1s\n",
			"sources:\n  - id: one\n    kind: config-test\n    endpoint: x\n    active: yes\n",
		}
		for _, text := range cases {
			if _, err := load(t, text); err == nil || !strings.HasPrefix(err.Error(), "sources") {
				t.Errorf("%q gave %v", text, err)
			}
		}
	})
	t.Run("unknown environment", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_SOURCE_MISSING_TOKEN", "secret")
		s, err := load(t, "")
		must(t, err)
		if len(s.unknownSourceEnv) != 1 || s.unknownSourceEnv[0] != "NIGHTAGENT_SOURCE_MISSING_TOKEN" {
			t.Fatalf("unknown source environment = %v", s.unknownSourceEnv)
		}
	})
	t.Run("environment is validated", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_SOURCE_TEAM_INBOX", "../outside")
		if _, err := load(t, "sources:\n  - id: team\n    kind: folder\n    path: team\n"); err == nil || !strings.Contains(err.Error(), "sources.team.inbox") {
			t.Fatalf("invalid folder environment gave %v", err)
		}
	})
}

func TestSettingsKeepSources(t *testing.T) {
	for _, withSources := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "present"}[withSources], func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "nightagent.yaml")
			text := "budget:\n  max_retries: 3\n"
			if withSources {
				text += "sources:\n  - id: default\n    priority: 40\n"
			}
			write(t, file, text)
			s, err := loadSettings(file)
			must(t, err)
			e := &engine{s: s, pending: s, sourceStates: map[string]sourceState{}}
			req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"budget":{"max_retries":4}}`))
			req.Header.Set("Content-Type", "application/json")
			answer := httptest.NewRecorder()
			e.saveSettings(answer, req, s)
			if answer.Code != 200 {
				t.Fatalf("save answered %d: %s", answer.Code, answer.Body.String())
			}
			body, err := os.ReadFile(file)
			must(t, err)
			hasSources := strings.Contains(string(body), "sources:")
			if hasSources != withSources {
				t.Fatalf("saved file has sources = %t, want %t:\n%s", hasSources, withSources, body)
			}
			again, err := loadSettings(file)
			must(t, err)
			if again.integer("budget", "max_retries") != 4 || len(again.storedSources) != map[bool]int{false: 0, true: 1}[withSources] {
				t.Fatalf("saved settings = %+v, sources %+v", again.values["budget"], again.storedSources)
			}
		})
	}
}
