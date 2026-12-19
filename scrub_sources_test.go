package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startEnviron is the environment the tests began with: that of whoever runs
// them. No test may take its values for secrets, so the log searches only the
// variables that a test set, and Claude's settings only where a test put them.
var startEnviron = map[string]bool{}

func init() {
	for _, entry := range os.Environ() {
		startEnviron[entry] = true
	}
	secretEnviron, rereadEnviron, claudeSecretFiles = testEnviron, true, testClaudeFiles
	events.mu.Lock()
	events.environ, events.reread = testEnviron, true
	events.env = environmentSecrets(testEnviron())
	events.rebuild()
	events.mu.Unlock()
}

// testEnviron is the environment without what it held at the start.
func testEnviron() []string {
	var set []string
	for _, entry := range os.Environ() {
		if !startEnviron[entry] {
			set = append(set, entry)
		}
	}
	return set
}

// testClaudeFiles are the Claude settings that a test chose: in a
// CLAUDE_CONFIG_DIR that it set, and managed ones in a place of its own.
func testClaudeFiles() []string {
	var paths []string
	if managedSettings != "/etc/claude-code/managed-settings.json" {
		paths = append(paths, managedSettings)
	}
	for _, entry := range testEnviron() {
		if dir, ok := strings.CutPrefix(entry, "CLAUDE_CONFIG_DIR="); ok && dir != "" {
			paths = append(paths, filepath.Join(dir, "settings.json"))
		}
	}
	return paths
}

// TestScrubTestEnvironment: the tests never search the environment they began
// with, only what they set.
func TestScrubTestEnvironment(t *testing.T) {
	t.Setenv("NIGHTAGENT_TEST_SET_TOKEN", "set-by-this-test")
	found := map[string]bool{}
	for _, entry := range testEnviron() {
		if startEnviron[entry] {
			t.Errorf("the environment of the start is searched: %.20s…", entry)
		}
		found[entry] = true
	}
	if !found["NIGHTAGENT_TEST_SET_TOKEN=set-by-this-test"] {
		t.Error("what the test set is not searched")
	}
	if got := events.scrubber().line("set-by-this-test"); got != hidden {
		t.Errorf("scrubbed: %q", got)
	}
}

// TestScrubEnvironmentRead: the service reads its environment for secrets at
// open and configure only, and not for every scrubber.
func TestScrubEnvironmentRead(t *testing.T) {
	environ := []string{"FIRST_API_TOKEN=first-secret-1", "PATH=/usr/bin"}
	reads := 0
	l := newTestLog(t, testSettings(t, nil), time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC))
	l.environ = func() []string {
		reads++
		return environ
	}
	l.reread = false
	l.open(l.s)
	for i := 0; i < 3; i++ {
		if got := l.scrubber().line("first-secret-1"); got != hidden {
			t.Fatalf("scrubbed: %q", got)
		}
	}
	if reads != 1 {
		t.Errorf("the environment was read %d times for an open and three scrubbers", reads)
	}
	environ = append(environ, "LATER_API_TOKEN=later-secret-2")
	if got := l.scrubber().line("later-secret-2"); got != "later-secret-2" {
		t.Errorf("read again before configure: %q", got)
	}
	l.configure(l.s)
	if got := l.scrubber().line("first-secret-1 later-secret-2"); got != hidden+" "+hidden || reads != 2 {
		t.Errorf("after configure, read %d times: %q", reads, got)
	}
}
