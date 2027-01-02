package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// schedule runs `nightagent schedule` with the given words and returns its output.
func schedule(t *testing.T, s *settings, args ...string) (string, error) {
	t.Helper()
	var err error
	output := captureOutput(t, func() { err = runSchedule(context.Background(), s, args) })
	return output, err
}

func wantOutput(t *testing.T, output string, err error, parts ...string) {
	t.Helper()
	must(t, err)
	for _, part := range parts {
		if !strings.Contains(output, part) {
			t.Errorf("%q is missing from:\n%s", part, output)
		}
	}
}

func TestRecurringCommandAddRules(t *testing.T) {
	s := recurringSettings(t, nil)
	script := filepath.Join(t.TempDir(), "rule.js")
	write(t, script, fridayScript)
	for id, test := range map[string]struct {
		args    []string
		summary string
		want    scheduleRule
	}{
		"daily":  {[]string{"-at", "09:00"}, "Every day at 09:00", scheduleRule{Type: "daily", At: "09:00"}},
		"weekly": {[]string{"-days", "Thursday, Monday", "-at", "09:00"}, "Monday, Thursday at 09:00", scheduleRule{Type: "weekly", Days: []string{"Monday", "Thursday"}, At: "09:00"}},
		"cron":   {[]string{"-cron", "*/15 * * * *"}, "Cron */15 * * * *", scheduleRule{Type: "cron", Expression: "*/15 * * * *"}},
		"every":  {[]string{"-every", "90m", "-anchor", "2026-12-18T08:00:00Z"}, "Every 90m", scheduleRule{Type: "interval", Every: "90m", Anchor: "2026-12-18T08:00:00Z"}},
		"script": {[]string{"-script", script}, "JavaScript", scheduleRule{Type: "script"}},
	} {
		t.Run(id, func(t *testing.T) {
			output, err := schedule(t, s, append([]string{"add", id, "-prompt", "Work"}, test.args...)...)
			wantOutput(t, output, err, "Added "+id, test.summary, "Folder: "+filepath.Join(s.folder("scheduled"), id), "Next date: ")
			d := readBack(t, s.folder("scheduled"), id)
			if d.Issue != nil || !d.Settings.Enabled || d.Settings.Name != id || d.Settings.Timezone != "UTC" || string(d.Files.Prompt) != "Work" {
				t.Fatalf("stored %+v", d)
			}
			if got := d.Settings.Schedule; got.summary() != test.want.summary() || got.Type != test.want.Type || got.Anchor != test.want.Anchor {
				t.Fatalf("rule %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestRecurringCommandAddOptions(t *testing.T) {
	s := recurringSettings(t, nil)
	prompt := filepath.Join(t.TempDir(), "prompt.md")
	write(t, prompt, "---\nmodel: special\n---\nFrom a file")
	before := time.Now().Add(-time.Second)
	output, err := schedule(t, s, "add", "-every", "6h", "-file", prompt, "-name", "Build check", "-timezone", "Asia/Jerusalem", "-disabled", "build")
	wantOutput(t, output, err, "Added build", "nightagent schedule enable build")
	if strings.Contains(output, "Next date") {
		t.Errorf("a disabled schedule has no next date:\n%s", output)
	}
	d := readBack(t, s.folder("scheduled"), "build")
	if d.Issue != nil || d.Settings.Enabled || d.Settings.Name != "Build check" || d.Settings.Timezone != "Asia/Jerusalem" || d.Options.Model != "special" {
		t.Fatalf("stored %+v", d)
	}
	if anchor := instant(t, d.Settings.Schedule.Anchor); anchor.Before(before) || anchor.After(time.Now()) {
		t.Fatalf("an interval without an anchor starts now, not at %v", anchor)
	}

	stdin := os.Stdin
	defer func() { os.Stdin = stdin }()
	os.Stdin, err = os.Open(prompt)
	must(t, err)
	output, err = schedule(t, s, "add", "piped", "-at", "09:00", "-file", "-")
	wantOutput(t, output, err, "Added piped")
	if d = readBack(t, s.folder("scheduled"), "piped"); d.Options.Model != "special" {
		t.Fatalf("the prompt was not read from standard input: %+v", d)
	}
}

func TestRecurringCommandRejects(t *testing.T) {
	s := recurringSettings(t, func(c config) { c["recurring"]["scripts_enabled"] = false })
	script := filepath.Join(t.TempDir(), "rule.js")
	write(t, script, fridayScript)
	_, err := schedule(t, s, "add", "taken", "-at", "09:00", "-prompt", "Keep me")
	must(t, err)
	for name, test := range map[string]struct{ args, want string }{
		"no action":         {"", "list, add, enable or disable"},
		"unknown action":    {"remove taken", "list, add, enable or disable"},
		"list arguments":    {"list taken", "no arguments"},
		"no ID":             {"add -at 09:00 -prompt x", "one ID"},
		"two IDs":           {"add a b -at 09:00 -prompt x", "one ID"},
		"bad ID":            {"add ../x -at 09:00 -prompt x", "lowercase letters"},
		"taken ID":          {"add taken -at 10:00 -prompt x", "already exists"},
		"no prompt":         {"add a -at 09:00", "-prompt or -file"},
		"two prompts":       {"add a -at 09:00 -prompt x -file y", "-prompt or -file"},
		"missing file":      {"add a -at 09:00 -file " + script + ".missing", "no such file"},
		"no rule":           {"add a -prompt x", "-at"},
		"bad time":          {"add a -at 25:00 -prompt x", "24-hour"},
		"days without at":   {"add a -days Monday -prompt x", "needs at"},
		"two rules":         {"add a -cron 1 -at 09:00 -prompt x", "does not use at"},
		"bad zone":          {"add a -at 09:00 -timezone Mars -prompt x", "time zone"},
		"scripts are off":   {"add a -script " + script + " -prompt x", "scripts_enabled"},
		"unknown flag":      {"add a -often", "not defined"},
		"enable without ID": {"enable", "one ID"},
		"enable missing":    {"enable other", "does not exist"},
		"enable outside":    {"enable ../inbox", "does not exist"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := schedule(t, s, strings.Fields(test.args)...); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v, want %q", err, test.want)
			}
		})
	}
	entries, err := os.ReadDir(s.folder("scheduled"))
	must(t, err)
	if len(entries) != 1 || string(readBack(t, s.folder("scheduled"), "taken").Files.Prompt) != "Keep me" {
		t.Fatalf("a rejected command changed the folder: %v", entries)
	}
	if createDefinition(s.folder("scheduled"), "missing/folder", filesFor(settingsJSON("New", true, dailyRule), "Work")) == nil {
		t.Fatal("a schedule was stored outside the folder")
	}
	if left, _ := filepath.Glob(filepath.Join(s.folder("scheduled"), ".new-*")); len(left) != 0 {
		t.Fatalf("a failed save left files behind: %v", left)
	}
	if output, err := schedule(t, s, "add", "-h"); err != nil || output != "" {
		t.Fatalf("help is not an error: %q %v", output, err)
	}
}

func TestRecurringCommandSwitch(t *testing.T) {
	s := recurringSettings(t, nil)
	root := s.folder("scheduled")
	writeSchedule(t, root, "review", filesFor(settingsJSON("Review", false, dailyRule), "Work"))
	settingsFile := filepath.Join(root, "review", scheduleSettingsFile)
	must(t, os.Chmod(settingsFile, 0664)) // Shared with a group.
	output, err := schedule(t, s, "enable", "review")
	wantOutput(t, output, err, "Enabled review", "Every day at 09:00", "Next date: ")
	d := readBack(t, root, "review")
	if d.Issue != nil || !d.Settings.Enabled || d.Settings.Name != "Review" || string(d.Files.Prompt) != "Work" {
		t.Fatalf("stored %+v", d)
	}
	if info, err := os.Stat(settingsFile); err != nil || info.Mode().Perm() != 0664 {
		t.Fatalf("the file mode changed: %v %v", info.Mode(), err)
	}
	output, err = schedule(t, s, "enable", "review")
	wantOutput(t, output, err, "review is already enabled")
	if again := readBack(t, root, "review"); again.Revision != d.Revision {
		t.Fatal("enabling twice changed the files")
	}
	output, err = schedule(t, s, "disable", "review")
	wantOutput(t, output, err, "Disabled review")
	if readBack(t, root, "review").Settings.Enabled {
		t.Fatal("the schedule is still enabled")
	}
	write(t, settingsFile, "{")
	if _, err = schedule(t, s, "enable", "review"); err == nil || !strings.Contains(err.Error(), "settings.json") {
		t.Fatalf("a broken schedule was changed: %v", err)
	}
}

func TestRecurringCommandSwitchScript(t *testing.T) {
	s := recurringSettings(t, func(c config) { c["recurring"]["scripts_enabled"] = false })
	files := filesFor(settingsJSON("Adaptive", false, `{"type":"script"}`), "Work")
	files.Script = []byte(fridayScript)
	writeSchedule(t, s.folder("scheduled"), "adaptive", files)
	_, err := schedule(t, s, "enable", "adaptive")
	wantCode(t, err, "scripts_disabled")
	if readBack(t, s.folder("scheduled"), "adaptive").Settings.Enabled {
		t.Fatal("a script was enabled although scripts are off")
	}
	files = filesFor(settingsJSON("Adaptive", true, `{"type":"script"}`), "Work")
	files.Script = []byte("for (")
	writeSchedule(t, s.folder("scheduled"), "adaptive", files)
	output, err := schedule(t, s, "disable", "adaptive") // A broken script can always be stopped.
	wantOutput(t, output, err, "Disabled adaptive")
}

// Someone saves in the browser while the command waits for a script.
func TestRecurringCommandKeepsOtherEdits(t *testing.T) {
	root := t.TempDir()
	before := filesFor(settingsJSON("Before", false, dailyRule), "Work")
	writeSchedule(t, root, "review", before)
	seen := readBack(t, root, "review")
	other := filesFor(settingsJSON("Other", false, dailyRule), "Work")
	writeSchedule(t, root, "review", other)
	raw := []byte(settingsJSON("Before", true, dailyRule))
	wantCode(t, replaceSettings(root, seen, raw), "revision_changed")
	if d := readBack(t, root, "review"); d.Settings.Name != "Other" {
		t.Fatalf("another person's save was lost: %+v", d.Settings)
	}
	must(t, replaceSettings(root, readBack(t, root, "review"), raw))
}

func TestRecurringCommandList(t *testing.T) {
	s := recurringSettings(t, nil)
	output, err := schedule(t, s, "list")
	wantOutput(t, output, err, "No schedules in "+s.folder("scheduled"))

	m := manual(t, s)
	const hourly = `{"type":"interval","every":"1h","anchor":"2020-01-01T00:00:00Z"}`
	for _, id := range []string{"late", "edited", "stopped", "pending", "damaged"} {
		m.add(id, hourly, "Work")
	}
	m.add("tabbed", `{"type":"cron","expression":"0\t9 * * *"}`, "Work")
	m.add("broken", `{"type":"daily","at":"25:00"}`, "Work")
	writeSchedule(t, m.root, "off", filesFor(settingsJSON("Off", false, dailyRule), "Work"))
	script := filesFor(settingsJSON("Script", true, `{"type":"script"}`), "Work")
	script.Script = []byte(fridayScript)
	writeSchedule(t, m.root, "script", script)
	must(t, os.Mkdir(filepath.Join(m.root, "Bad Name"), 0750))
	m.settle(instant(t, "2020-01-01T08:30:00Z"))

	stopped, pending := m.items["stopped"].record, m.items["pending"].record
	stopped.Issue = newScheduleError(500, "script_error", "first\nsecond\x1b[31m")
	must(t, m.store.save(stopped))
	pending.Next = time.Time{}
	must(t, m.store.save(pending))
	write(t, m.store.path("damaged"), "{")
	m.add("fresh", dailyRule, "Work")
	m.add("edited", `{"type":"daily","at":"10:00"}`, "Work")
	s.values["recurring"]["scripts_enabled"] = false

	output, err = schedule(t, s, "list")
	wantOutput(t, output, err, "24-hour", "Bad Name: ", "Cron 0 9 * * *")
	if strings.ContainsAny(output, "\x1b\t") {
		t.Errorf("control characters reach the terminal: %q", output)
	}
	rows := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			rows[fields[0]] = strings.Join(fields[1:], " ")
		}
	}
	for id, want := range map[string]string{
		"late":    "enabled Every 1h Wed 1 Jan 2020 09:00 UTC, waiting",
		"off":     "disabled Every day at 09:00 -",
		"fresh":   "enabled Every day at 09:00 not seen by the service yet",
		"edited":  "enabled Every day at 10:00 not seen by the service yet",
		"stopped": "enabled Every 1h stopped: first second",
		"pending": "enabled Every 1h being calculated",
		"damaged": "enabled Every 1h its saved state cannot be read",
		"tabbed":  "enabled Cron 0 9 * * * Wed 1 Jan 2020 09:00 UTC",
		"script":  "enabled JavaScript JavaScript schedules are turned off.",
		"broken":  "invalid",
	} {
		if !strings.HasPrefix(rows[id], want) {
			t.Errorf("%s: %q, want %q\n%s", id, rows[id], want, output)
		}
	}
	if strings.Contains(output, "Schedules are off") {
		t.Error("recurring prompts are on")
	}
}

func TestRecurringCommandWhileOff(t *testing.T) {
	s := recurringSettings(t, func(c config) { c["recurring"]["enabled"] = false })
	output, err := schedule(t, s, "add", "review", "-at", "09:00", "-prompt", "Work")
	wantOutput(t, output, err, "Added review", "recurring.enabled")
	output, err = schedule(t, s, "list")
	wantOutput(t, output, err, "review", "recurring.enabled")
	if strings.Contains(output, "not seen by the service yet") {
		t.Errorf("no service will see it while recurring prompts are off:\n%s", output)
	}
}

func TestRecurringCommandAccount(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root owns the folders of this test")
	}
	s := recurringSettings(t, nil)
	if err := checkAccount(s, 0); err == nil || !strings.Contains(err.Error(), "sudo -u") {
		t.Fatalf("root may write files that the service cannot read: %v", err)
	}
	must(t, checkAccount(s, os.Geteuid()))
	must(t, os.RemoveAll(s.folder("results"))) // Installed, but the service never ran.
	if checkAccount(s, 0) == nil {
		t.Fatal("root may create the folders that the service needs")
	}
	must(t, os.RemoveAll(s.path(s.str("folders", "share"))))
	must(t, checkAccount(s, 0))
}

// The command edits the folder that a running service watches.
func TestRecurringCommandReachesService(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	_, err := schedule(t, s, "add", "build", "-every", "1h", "-anchor", "2026-12-21T09:00:00Z", "-prompt", "Work")
	must(t, err)
	due := instant(t, "2026-12-21T09:00:00Z")
	m.settle(due.Add(-time.Minute))
	m.wantNext("build", "2026-12-21T09:00:00Z")
	_, err = schedule(t, s, "disable", "build")
	must(t, err)
	m.settle(due.Add(-30 * time.Second))
	m.tick(due)
	m.wantRuns()
	_, err = schedule(t, s, "enable", "build")
	must(t, err)
	m.settle(due.Add(time.Minute))
	m.tick(due.Add(time.Hour))
	m.wantRuns("build@2026-12-21T10:00:00Z")
}
