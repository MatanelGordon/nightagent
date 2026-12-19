package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLogSettings tries every setting of the log at its limits. A refused value
// is named first in the message, because the Settings page opens its tab by it.
func TestLogSettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	load := func(text string) (*settings, error) {
		write(t, file, text)
		return loadSettings(file)
	}
	s, err := load("")
	must(t, err)
	for key, want := range map[string]any{"level": "info", "file_mb": 10, "keep_days": 30, "total_mb": 200, "step_max_mb": 200, "step_keep_days": 7} {
		if got := s.values["logs"][key]; got != want {
			t.Errorf("logs.%s is %v by default, want %v", key, got, want)
		}
	}
	if s.str("folders", "logs") != "logs" || s.folder("logs") != filepath.Join(filepath.Dir(file), "share", "logs") {
		t.Errorf("the log folder is %q at %s", s.str("folders", "logs"), s.folder("logs"))
	}
	for _, c := range []struct {
		key   string
		value any
		good  bool
	}{
		{"level", "error", true}, {"level", "warn", true}, {"level", "info", true}, {"level", "debug", true}, {"level", "verbose", false}, {"level", "", false}, {"level", "INFO", false},
		{"file_mb", 1, true}, {"file_mb", 100, true}, {"file_mb", 0, false}, {"file_mb", 101, false},
		{"keep_days", 0, true}, {"keep_days", 3650, true}, {"keep_days", -1, false}, {"keep_days", 3651, false},
		{"total_mb", 20, true}, {"total_mb", 1 << 20, true}, {"total_mb", 19, false}, {"total_mb", 0, false}, {"total_mb", 1<<20 + 1, false}, {"total_mb", 9000000000000, false}, {"total_mb", 99999999999999, false},
		{"step_max_mb", 0, true}, {"step_max_mb", 10000, true}, {"step_max_mb", -1, false}, {"step_max_mb", 10001, false},
		{"step_keep_days", 0, true}, {"step_keep_days", 3650, true}, {"step_keep_days", -1, false}, {"step_keep_days", 3651, false},
	} {
		name := fmt.Sprintf("logs.%s: %v", c.key, c.value)
		text := fmt.Sprintf("logs:\n  %s: %v\n", c.key, c.value)
		if word, ok := c.value.(string); ok {
			text = fmt.Sprintf("logs:\n  %s: %q\n", c.key, word)
		}
		s, err := load(text)
		if c.good && (err != nil || fmt.Sprint(s.values["logs"][c.key]) != fmt.Sprint(c.value)) {
			t.Errorf("%s was refused: %v", name, err)
		}
		if !c.good && (err == nil || !strings.HasPrefix(err.Error(), "logs."+c.key+" ")) {
			t.Errorf("%s gave %v", name, err)
		}
	}
	// The total is compared with the size of one file.
	if _, err := load("logs:\n  file_mb: 10\n  total_mb: 19\n"); err == nil || !strings.HasPrefix(err.Error(), "logs.total_mb ") {
		t.Errorf("19 MB for files of 10 MB gave %v", err)
	}
	if _, err := load("logs:\n  file_mb: 100\n  total_mb: 200\n"); err != nil {
		t.Errorf("two whole files were refused: %v", err)
	}
	if _, err := load("logs:\n  file_mb: 100\n"); err != nil {
		t.Errorf("the largest file with the default total was refused: %v", err)
	}
	if _, err := load("logs:\n  colour: red\n"); err == nil || !strings.Contains(err.Error(), "logs.colour") {
		t.Errorf("an unknown setting gave %v", err)
	}
	t.Setenv("NIGHTAGENT_LOGS_LEVEL", "debug")
	if s, err := load(""); err != nil || s.str("logs", "level") != "debug" || s.env["logs.level"] != "NIGHTAGENT_LOGS_LEVEL" {
		t.Errorf("the environment did not set the level: %v", err)
	}
}

// TestChatSettings tries the three settings of the chat at their limits. The limit
// of a call is compared with the context window only when the chat is used, so
// a window that was valid before the chat stays valid.
func TestChatSettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	load := func(text string) (*settings, error) {
		write(t, file, text)
		return loadSettings(file)
	}
	s, err := load("")
	must(t, err)
	for key, want := range map[string]any{"chat_context": 16000, "chat_rounds": 8, "chat_template": "templates/logs-chat.txt"} {
		if got := s.values["logs"][key]; got != want {
			t.Errorf("logs.%s is %v by default, want %v", key, got, want)
		}
	}
	for _, c := range []struct {
		key   string
		value any
		good  bool
	}{
		{"chat_context", 8000, true}, {"chat_context", 32000, true}, {"chat_context", 7999, false}, {"chat_context", 32001, false}, {"chat_context", 0, false},
		{"chat_rounds", 1, true}, {"chat_rounds", 12, true}, {"chat_rounds", 0, false}, {"chat_rounds", 13, false},
		{"chat_template", "templates/logs-chat.txt", true}, {"chat_template", "/srv/nightagent/chat.txt", true}, {"chat_template", "", false},
	} {
		name := fmt.Sprintf("logs.%s: %v", c.key, c.value)
		text := fmt.Sprintf("logs:\n  %s: %v\n", c.key, c.value)
		if word, ok := c.value.(string); ok {
			text = fmt.Sprintf("logs:\n  %s: %q\n", c.key, word)
		}
		s, err := load(text)
		if c.good && (err != nil || fmt.Sprint(s.values["logs"][c.key]) != fmt.Sprint(c.value)) {
			t.Errorf("%s was refused: %v", name, err)
		}
		if !c.good && (err == nil || !strings.HasPrefix(err.Error(), "logs."+c.key+" ")) {
			t.Errorf("%s gave %v", name, err)
		}
	}
	for _, text := range []string{
		"report:\n  context_window: 8000\n",
		"report:\n  context_window: 8000\n  reserved_output: 4096\nlogs:\n  chat_context: 32000\n",
		"report:\n  context_window: 5000\n  reserved_output: 1000\n",
	} {
		if _, err := load(text); err != nil {
			t.Errorf("%q was refused: %v", text, err)
		}
	}
	t.Setenv("NIGHTAGENT_LOGS_CHAT_ROUNDS", "12")
	if s, err := load(""); err != nil || s.integer("logs", "chat_rounds") != 12 {
		t.Errorf("the environment did not set the rounds: %v", err)
	}
}

// Settings files written before the log existed still load, and get its defaults.
func TestLogSettingsOldFiles(t *testing.T) {
	for name, text := range map[string]string{"0.1.1": settingsOfRelease, "main": settingsOfMain, "recurring": settingsOfMain + recurringSection, "claude": "claude:\n  command: [claude, -p, '{prompt}']\n  model: sonnet\n"} {
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, text)
		s, err := loadSettings(file)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s.str("logs", "level") != "info" || s.integer("logs", "file_mb") != 10 || s.integer("logs", "step_keep_days") != 7 || s.str("folders", "logs") != "logs" {
			t.Errorf("%s: the log has %v", name, s.values["logs"])
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != text {
			t.Errorf("%s: loading changed the file", name)
		}
	}
}

// The log folder is not one of those that stop the service when they are missing.
func TestLogFolder(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	for _, blocked := range []bool{false, true} {
		s := testSettings(t, func(c config) { c["report"]["url"] = "" })
		folder := s.folder("logs")
		if blocked {
			write(t, folder, "a file in place of the log folder")
		}
		if err := s.dirs(); err != nil {
			t.Fatalf("blocked %t: %v", blocked, err)
		}
		var line string
		for _, text := range strings.Split(captureOutput(t, func() { doctor(context.Background(), s) }), "\n") {
			if strings.Contains(text, " logs writable") {
				line = text
			}
		}
		if want := map[bool]string{false: "OK logs writable", true: "FAIL logs writable"}[blocked]; !strings.HasPrefix(line, want) {
			t.Errorf("blocked %t: doctor said %q", blocked, line)
		}
		var report struct {
			Folders map[string]struct{ Path string }
		}
		must(t, json.Unmarshal([]byte(captureOutput(t, func() { must(t, diagnostics(s)) })), &report))
		if report.Folders["logs"].Path != folder {
			t.Errorf("blocked %t: diagnostics lists the folders %v", blocked, report.Folders)
		}
	}
}

// The values of nightagent.example.yaml in release 0.1.1, without its comments.
const settingsOfRelease = `schedule:
  timezone: Asia/Jerusalem
  days: [Sunday, Monday, Tuesday, Wednesday, Thursday]
  start: '17:00'
  stop_after: '07:30'
budget:
  patterns: ['(?i)usage limit|rate.?limit|quota|budget|overloaded|\b429\b']
  exit_codes: []
  retry_minutes: 5
  cutoff: ''
  max_retries: 3
  backoff: 15s
  lost_session_pattern: '(?i)(session.*(not found|does not exist)|no conversation found)'
chains:
  max_parallel_chains: 2
  pattern: '^(\d+)([a-z]?)(?:[-_ ](.+))?\.md$'
  repo: ''
  branch_pattern: 'night/{date}/chain-{chain}'
  base_branch: HEAD
  git_command: git
  never_push: true
  cleanup_days: 0
claude:
  command: [claude, -p, '{prompt}', --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}']
  resume_args: [--resume, '{session_id}']
  extra_args: []
  workdir: .
  model: ''
  timeout: 2h
  night_note: templates/night-note.txt
  continue_prompt: templates/continue.txt
  settings_wanted: templates/claude-settings.json
  settings_prompt: templates/claude-settings-merge.txt
report:
  url: ''
  token: ''
  model: ''
  context_window: 64000
  reserved_output: 4096
  reasoning_effort: ''
  temperature: 0.2
  request_timeout: 2m
  parallel: 1
  chars_per_token: 3
  retry_interval: 5m
  map_template: templates/map.txt
  reduce_template: templates/reduce.txt
  final_template: templates/final.txt
  html_template: templates/report.html
folders:
  share: share
  inbox: inbox
  results: results
  responses: responses
  archive: archive
  worktrees: worktrees
  snapshot: move
  run_id_format: '2006-01-02_1504'
server:
  bind: 0.0.0.0
  port: 8080
  base_path: ''
  username: ''
  password: ''
`

// The same of main before the log, at bf1f241.
const settingsOfMain = `schedule:
  timezone: Asia/Jerusalem
  days: [Sunday, Monday, Tuesday, Wednesday, Thursday]
  start: '17:00'
  stop_after: '07:30'
budget:
  patterns: ['(?i)usage limit|hit your .*limit|rate.?limit|quota|budget|overloaded|\b429\b']
  exit_codes: []
  retry_minutes: 5
  cutoff: ''
  max_retries: 3
  backoff: 15s
  lost_session_pattern: '(?i)(session.*(not found|does not exist)|no (conversation|rollout|session)\b.*\b(found|matched))'
chains:
  max_parallel_chains: 2
  pattern: '^(\d+)([a-z]?)(?:[-_ ](.+))?\.md$'
  repo: ''
  branch_pattern: 'night/{date}/chain-{chain}'
  base_branch: HEAD
  git_command: git
  never_push: true
  cleanup_days: 0
harness:
  command: [claude, -p, --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
  extra_args: []
  resume_args: [--resume, '{session_id}']
  resume_command: []
  workdir: .
  model: ''
  timeout: 2h
  night_note: templates/night-note.txt
  continue_prompt: templates/continue.txt
claude:
  settings_wanted: templates/claude-settings.json
  settings_prompt: templates/claude-settings-merge.txt
report:
  url: ''
  token: ''
  model: ''
  context_window: 64000
  reserved_output: 4096
  reasoning_effort: ''
  temperature: 0.2
  request_timeout: 2m
  parallel: 1
  chars_per_token: 3
  retry_interval: 5m
  map_template: templates/map.txt
  reduce_template: templates/reduce.txt
  final_template: templates/final.txt
  html_template: templates/report.html
folders:
  share: share
  inbox: inbox
  results: results
  responses: responses
  archive: archive
  worktrees: worktrees
  snapshot: move
  run_id_format: '2006-01-02_1504'
server:
  bind: 0.0.0.0
  port: 8080
  base_path: ''
  username: ''
  password: ''
`

// What recurring prompts added before the log.
const recurringSection = `recurring:
  enabled: false
  scripts_enabled: false
  scan_interval: 5s
`
