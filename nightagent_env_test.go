package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The tests never read the settings in the environment of whoever runs them
// (review 2, docs-2): NIGHTAGENT_<SECTION>_<KEY> and VLLM_URL, VLLM_MODEL and
// VLLM_TOKEN of the shell would change counts, defaults and the timezone, and
// send calls to a real model server. Only what a test set with t.Setenv counts.

func init() {
	settingsEnv = testSettingsEnv
}

// testSettingsEnv looks a name up, unless its value is the one the tests began
// with (startEnviron).
func testSettingsEnv(name string) (string, bool) {
	value, ok := os.LookupEnv(name)
	if !ok || startEnviron[name+"="+value] {
		return "", false
	}
	return value, true
}

// shellSettings is what the test below runs with as if a shell had set it.
var shellSettings = []string{"NIGHTAGENT_LOGS_LEVEL=debug", "VLLM_URL=http://127.0.0.1:9", "VLLM_TOKEN=from-the-shell", "NIGHTAGENT_SCHEDULE_TIMEZONE=UTC", "NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0"}

// TestSettingsShell: the test binary, started with settings in its
// environment, makes the same settings as without them, and t.Setenv still
// changes them.
func TestSettingsShell(t *testing.T) {
	if os.Getenv("NIGHTAGENT_TEST_SHELL_SETTINGS") == "" {
		executable, err := os.Executable()
		must(t, err)
		child := exec.Command(executable, "-test.run=^TestSettingsShell$", "-test.count=1")
		child.Env = append(append(os.Environ(), "NIGHTAGENT_TEST_SHELL_SETTINGS=1"), shellSettings...)
		if output, err := child.CombinedOutput(); err != nil || !strings.Contains(string(output), "PASS") {
			t.Fatalf("%v:\n%s", err, output)
		}
		return
	}
	s := testSettings(t, nil)
	defaults := defaults()
	if level := s.str("logs", "level"); level != defaults["logs"]["level"] {
		t.Errorf("logs.level %q from the shell", level)
	}
	if url, token := s.str("report", "url"), s.str("report", "token"); url != "http://fake.internal" || token != "" {
		t.Errorf("report.url %q and token %q from the shell", url, token)
	}
	if zone, keep := s.str("schedule", "timezone"), s.integer("logs", "step_keep_days"); zone != defaults["schedule"]["timezone"] || keep != defaults["logs"]["step_keep_days"] {
		t.Errorf("schedule.timezone %q and logs.step_keep_days %d from the shell", zone, keep)
	}
	if len(s.env) != 0 {
		t.Errorf("settings named as set by the environment: %v", s.env)
	}
	t.Setenv("NIGHTAGENT_LOGS_LEVEL", "warn")
	t.Setenv("VLLM_URL", "http://127.0.0.1:10")
	if s := testSettings(t, nil); s.str("logs", "level") != "warn" || s.str("report", "url") != "http://127.0.0.1:10" {
		t.Errorf("what a test set is not used: %s, %s", s.str("logs", "level"), s.str("report", "url"))
	}
}
