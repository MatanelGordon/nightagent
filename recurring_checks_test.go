package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// captureOutput returns what f prints to standard output.
func captureOutput(t *testing.T, f func()) string {
	t.Helper()
	original := os.Stdout
	read, write, err := os.Pipe()
	must(t, err)
	os.Stdout = write
	defer func() { os.Stdout = original }()
	output := make(chan string)
	go func() {
		b, _ := io.ReadAll(read)
		output <- string(b)
	}()
	f()
	write.Close()
	return <-output
}

func TestRecurringConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	load := func(yaml string) (*settings, error) {
		write(t, file, yaml)
		s, err := loadSettings(file)
		if err == nil {
			err = s.dirs()
		}
		return s, err
	}
	s, err := load("server:\n  port: 9091\n") // A file from before this feature.
	must(t, err)
	if s.flag("recurring", "enabled") || s.flag("recurring", "scripts_enabled") || s.folder("scheduled") != filepath.Join(filepath.Dir(file), "share", "scheduled") {
		t.Fatal("recurring prompts must be off by default")
	}
	for _, bad := range []string{"scan_interval: 500ms", "scan_interval: 6m", "scan_interval: often", "enabled: sometimes", "other: 1"} {
		if _, err = load("recurring:\n  " + bad + "\n"); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	overlaps := []string{"inbox", ".", "results/inner", "../share/archive"}
	for _, folder := range overlaps {
		yaml := "folders:\n  scheduled: " + folder + "\n"
		if _, err = load(yaml + "recurring:\n  enabled: true\n"); err == nil {
			t.Errorf("accepted scheduled folder %s", folder)
		}
		if _, err = load(yaml); err != nil {
			t.Errorf("an unused overlap stopped the service: %v", err)
		}
	}
	// A link can hide an overlap from the configuration check.
	share := filepath.Join(filepath.Dir(file), "share")
	must(t, os.Symlink(filepath.Join(share, "inbox"), filepath.Join(share, "linked")))
	s, err = load("folders:\n  scheduled: linked\nrecurring:\n  enabled: true\n")
	must(t, err)
	if s.prepareScheduled() == nil {
		t.Error("accepted a link to the inbox")
	}
	t.Setenv("NIGHTAGENT_RECURRING_ENABLED", "true")
	t.Setenv("NIGHTAGENT_FOLDERS_SCHEDULED", "repeat")
	s, err = load("")
	must(t, err)
	if !s.flag("recurring", "enabled") || filepath.Base(s.folder("scheduled")) != "repeat" {
		t.Fatal("environment overrides were ignored")
	}
}

// A problem with the scheduled folder must not stop the inbox.
func TestRecurringConfigUnusableFolder(t *testing.T) {
	s := recurringSettings(t, nil)
	must(t, os.RemoveAll(s.folder("scheduled")))
	write(t, s.folder("scheduled"), "This file blocks the folder.")
	e := engineFor(t, s)
	defer e.close()
	if e.startRecurring() == nil {
		t.Fatal("recurring prompts started without their folder")
	}
	e.mu.Lock()
	overview := e.recurringOverview(time.Now())
	e.mu.Unlock()
	if issue, _ := overview["issue"].(*scheduleError); issue == nil || issue.Code != "runtime_unavailable" {
		t.Fatalf("the problem is not reported: %v", overview)
	}
	must(t, os.Remove(s.folder("scheduled")))
	failures, err := validateSchedules(context.Background(), s)
	if err != nil || failures != 0 {
		t.Fatalf("a missing folder failed validation: %d, %v", failures, err)
	}
}

// An existing inbox may already have the name of the new folder.
func TestRecurringConfigInboxNamedScheduled(t *testing.T) {
	s := recurringSettings(t, func(c config) {
		c["recurring"]["enabled"] = false
		c["folders"]["inbox"] = "scheduled"
	})
	write(t, filepath.Join(s.folder("inbox"), "1a-work.md"), "Work")
	failures, err := validateSchedules(context.Background(), s)
	if err != nil || failures != 0 {
		t.Fatalf("inbox prompts were checked as schedules: %d, %v", failures, err)
	}
	e := engineFor(t, s)
	defer e.close()
	if e.startRecurring() == nil {
		t.Fatal("recurring prompts use the inbox folder")
	}
	if _, err := os.Stat(filepath.Join(s.folder("inbox"), ".nightagent.lock")); err == nil {
		t.Fatal("the inbox was touched")
	}
}

func TestRecurringChecksValidate(t *testing.T) {
	s := recurringSettings(t, nil)
	root := s.folder("scheduled")
	count := func() (failures int, output string) {
		output = captureOutput(t, func() {
			var err error
			failures, err = validateSchedules(context.Background(), s)
			must(t, err)
		})
		return failures, output
	}
	writeSchedule(t, root, "good", filesFor(settingsJSON("Good", true, dailyRule), "Work"))
	if failures, output := count(); failures != 0 || output != "" {
		t.Fatalf("%d failures: %s", failures, output)
	}
	writeSchedule(t, root, "empty", filesFor(settingsJSON("Empty", true, dailyRule), " "))
	writeSchedule(t, root, "Wrong", scheduleFiles{})
	// Validation must parse this script and never run it.
	writeSchedule(t, root, "loop", scheduleFiles{Settings: []byte(settingsJSON("Loop", true, `{"type":"script"}`)), Prompt: []byte("Work"), Script: []byte("for (;;) {}")})
	writeSchedule(t, root, "syntax", scheduleFiles{Settings: []byte(settingsJSON("Syntax", true, `{"type":"script"}`)), Prompt: []byte("Work"), Script: []byte("for (")})
	failures, output := count()
	if failures != 3 {
		t.Fatalf("%d failures: %s", failures, output)
	}
	for _, expected := range []string{"scheduled/empty: Prompt is empty", "scheduled/Wrong: ", "scheduled/syntax: SyntaxError"} {
		if !strings.Contains(output, expected) {
			t.Errorf("missing %q in %s", expected, output)
		}
	}
}

// The shipped samples and example configuration must stay valid.
func TestRecurringChecksExamples(t *testing.T) {
	found, issues, err := scanSchedules(filepath.Join("examples", "scheduled"))
	must(t, err)
	if len(found) == 0 || len(issues) != 0 {
		t.Fatalf("%d samples, issues %+v", len(found), issues)
	}
	for id, d := range found {
		if d.Issue != nil || d.Settings.Enabled {
			t.Errorf("%s must be valid and disabled: %v", id, d.Issue)
		}
	}
	example, err := os.ReadFile("nightagent.example.yaml")
	must(t, err)
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, string(example))
	s, err := loadSettings(file)
	must(t, err)
	if s.flag("recurring", "enabled") || s.flag("recurring", "scripts_enabled") {
		t.Fatal("the example configuration must leave recurring prompts off")
	}
}

func TestRecurringChecksHost(t *testing.T) {
	must(t, checkLocking(t.TempDir()))
	if checkLocking(filepath.Join(t.TempDir(), "absent")) == nil {
		t.Fatal("a missing folder passed")
	}
	must(t, checkScripts(context.Background()))
	broken := t.TempDir()
	must(t, os.WriteFile(filepath.Join(broken, "node"), []byte("#!/bin/sh\nexit 1\n"), 0700))
	t.Setenv("PATH", broken)
	if err := checkScripts(context.Background()); err == nil || !strings.Contains(err.Error(), "Node.js") {
		t.Fatalf("a broken Node gave: %v", err)
	}
}

func TestRecurringChecksDiagnostics(t *testing.T) {
	s := recurringSettings(t, nil)
	now := time.Date(2026, 12, 21, 9, 0, 30, 0, time.UTC)
	if got := recurringDiagnostics(s, now); got["enabled"] != true || got["next_due"].(*time.Time) != nil {
		t.Fatalf("empty diagnostics: %v", got)
	}
	store := newScheduleStore(s)
	must(t, os.MkdirAll(store.dir, 0750))
	for id, record := range map[string]scheduleRecord{
		"late": {Next: now.Add(-30 * time.Second)}, "soon": {Next: now.Add(time.Hour)}, "off": {}, "gone": {Retired: true},
		"stuck": {Issue: scriptError("script_timeout", "Private text")},
	} {
		record.Version, record.ID = scheduleRecordVersion, id
		must(t, store.save(record))
	}
	write(t, store.path("broken"), "{")
	b, err := json.Marshal(recurringDiagnostics(s, now))
	must(t, err)
	for _, expected := range []string{`"waiting":1`, `"scheduled":1`, `"idle":1`, `"retired":1`, `"blocked":1`, `"damaged":1`, `"oldest_waiting_seconds":30`} {
		if !strings.Contains(string(b), expected) {
			t.Errorf("missing %s in %s", expected, b)
		}
	}
	if strings.Contains(string(b), "Private text") || strings.Contains(string(b), "stuck") {
		t.Fatalf("diagnostics leaked details: %s", b)
	}
}
