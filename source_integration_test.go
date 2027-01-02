package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceIntegration(t *testing.T) {
	t.Run("routes and polls", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		response := send(e, http.MethodGet, "/api/sources", "", nil)
		var answer struct {
			Items []sourceAPIItem `json:"items"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &answer); response.Code != http.StatusOK || err != nil || len(answer.Items) != 1 || answer.Items[0].Status["health"] != "unknown" || answer.Items[0].Status["copies_waiting"] != float64(0) {
			t.Fatalf("/api/sources answered %d: %s", response.Code, response.Body.String())
		}
		response = send(e, http.MethodGet, "/api/sources/default/prompts", "", nil)
		if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "[]" {
			t.Fatalf("prompt route answered %d: %s", response.Code, response.Body.String())
		}
		if !polled(http.MethodGet, []string{"api", "sources"}, http.StatusOK) || !polled(http.MethodGet, []string{"api", "sources", "default", "prompts"}, http.StatusOK) {
			t.Fatal("source GET routes are not classified as polls")
		}
	})

	t.Run("save reopens sources", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, "sources:\n  - id: team\n    kind: folder\n    path: team\n")
		s, err := loadSettings(file)
		must(t, err)
		e := &engine{s: s, pending: s, sourceStates: map[string]sourceState{}}
		must(t, e.reopenSources(s))
		before := e.currentSources().byID["team"]
		req := httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"budget":{"max_retries":4}}`))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		e.saveSettings(response, req, s)
		if response.Code != http.StatusOK || e.currentSources().byID["team"] == before {
			t.Fatalf("save answered %d and source was reopened = %t: %s", response.Code, e.currentSources().byID["team"] != before, response.Body.String())
		}
	})

	t.Run("validate all folder sources and environment names", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, "folders:\n  schedule_by_name: false\nsources:\n  - id: team\n    kind: folder\n    path: team\n")
		must(t, os.MkdirAll(filepath.Join(filepath.Dir(file), "team", "inbox"), 0750))
		write(t, filepath.Join(filepath.Dir(file), "team", "inbox", "1a-empty.md"), "")
		s, err := loadSettings(file)
		must(t, err)
		must(t, s.dirs())
		issues, failures, err := validateSourcePrompts(context.Background(), s)
		if err != nil || failures != 1 || len(issues) != 1 {
			t.Fatalf("validation = %v, %d, %v", issues, failures, err)
		}
		s.unknownSourceEnv = []string{"NIGHTAGENT_SOURCE_GONE_TOKEN"}
		if err := validateSourceEnvironment(s); err == nil || !strings.Contains(err.Error(), "NIGHTAGENT_SOURCE_GONE_TOKEN") {
			t.Fatalf("unknown environment = %v", err)
		}
	})

	t.Run("diagnostics and scrubber omit source secrets", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, "sources:\n  - id: team\n    kind: config-test\n    endpoint: example.com\n    token: source-super-secret\n")
		s, err := loadSettings(file)
		must(t, err)
		output := captureOutput(t, func() { must(t, diagnostics(s)) })
		if strings.Contains(output, "source-super-secret") {
			t.Fatalf("diagnostics leaked source token: %s", output)
		}
		var report struct{ Sources []map[string]any }
		must(t, json.Unmarshal([]byte(output), &report))
		if len(report.Sources) != 2 || report.Sources[1]["id"] != "team" {
			t.Fatalf("diagnostic sources = %v", report.Sources)
		}
		if !strings.Contains(strings.Join(settingSecrets(s), " "), "source-super-secret") {
			t.Fatalf("source token is not scrubbed: %v", settingSecrets(s))
		}
	})
}
