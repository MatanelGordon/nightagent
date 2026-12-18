package main

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain lets the test binary act as its own script child, so script tests
// cross a real process boundary.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == scriptCommand {
		code := 0
		if err := runScriptChild(os.Stdin, os.Stdout); err != nil {
			code = 1
		}
		// With the race detector, os.Exit sleeps for half of the script time limit.
		syscall.Exit(code)
	}
	os.Exit(m.Run())
}

const dailyRule = `{"type":"daily","at":"09:00"}`

func settingsJSON(name string, enabled bool, rule string) string {
	state := "false"
	if enabled {
		state = "true"
	}
	return `{"version":1,"name":"` + name + `","enabled":` + state + `,"timezone":"UTC","schedule":` + rule + `}`
}

func filesFor(settings, prompt string) scheduleFiles {
	return scheduleFiles{Settings: []byte(settings), Prompt: []byte(prompt)}
}

func instant(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := parseInstant(value)
	must(t, err)
	return parsed
}

// wantCode fails unless err is a scheduleError with the given code.
func wantCode(t *testing.T, err error, code string) *scheduleError {
	t.Helper()
	var issue *scheduleError
	if !errors.As(err, &issue) || issue.Code != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
	return issue
}

func TestRecurringDefinitionValid(t *testing.T) {
	prompt := "---\r\nmodel: test\r\nmax_retries: 0\r\n---\r\nReview 🌙 the project.\r\n"
	d := parseDefinition("monday-review", filesFor(settingsJSON(" Monday review ", true, `{"type":"weekly","days":["Tuesday","Sunday"],"at":"17:30"}`), prompt))
	if d.Issue != nil {
		t.Fatal(d.Issue)
	}
	if d.Settings.Name != "Monday review" || d.Options.Model != "test" || *d.Options.MaxRetries != 0 {
		t.Fatalf("parsed definition: %+v", d)
	}
	if string(d.Files.Prompt) != prompt {
		t.Fatal("prompt bytes changed")
	}
	if got := d.Settings.Schedule.summary(); got != "Sunday, Tuesday at 17:30" {
		t.Fatalf("summary: %s", got)
	}
}

func TestRecurringDefinitionRejects(t *testing.T) {
	large := strings.Repeat("x", maxScheduleFileBytes)
	valid := settingsJSON("Review", true, dailyRule)
	script := settingsJSON("Review", true, `{"type":"script"}`)
	for name, test := range map[string]struct {
		files scheduleFiles
		code  string
		field string
	}{
		"missing settings":   {scheduleFiles{Prompt: []byte("Work")}, "invalid_schedule", "settings"},
		"missing prompt":     {scheduleFiles{Settings: []byte(valid)}, "invalid_prompt", "prompt"},
		"empty prompt":       {filesFor(valid, "---\nmodel: x\n---\n \n"), "invalid_prompt", "prompt"},
		"bad front matter":   {filesFor(valid, "---\nextra_arg: bad\n---\nWork"), "invalid_prompt", "prompt"},
		"prompt too large":   {filesFor(valid, large+"x"), "too_large", "prompt"},
		"prompt NUL":         {filesFor(valid, "a\x00b"), "invalid_prompt", "prompt"},
		"prompt not UTF-8":   {filesFor(valid, "a\xff"), "invalid_prompt", "prompt"},
		"not JSON":           {filesFor("{\n\n oops}", "Work"), "invalid_schedule", "settings"},
		"empty settings":     {filesFor("", "Work"), "invalid_schedule", "settings"},
		"array":              {filesFor("[]", "Work"), "invalid_schedule", "settings"},
		"trailing input":     {filesFor(valid+"{}", "Work"), "invalid_schedule", "settings"},
		"deep nesting":       {filesFor(strings.Repeat("[", 20000), "Work"), "invalid_schedule", "settings"},
		"duplicate key":      {filesFor(strings.Replace(valid, `"at"`, `"type":"daily","at"`, 1), "Work"), "invalid_schedule", "settings"},
		"unknown key":        {filesFor(strings.Replace(valid, `"version"`, `"next_at":1,"version"`, 1), "Work"), "invalid_schedule", "settings"},
		"wrong case":         {filesFor(strings.Replace(valid, `"enabled"`, `"Enabled"`, 1), "Work"), "invalid_schedule", "settings"},
		"null value":         {filesFor(strings.Replace(valid, `"UTC"`, `null`, 1), "Work"), "invalid_schedule", "settings"},
		"wrong type":         {filesFor(strings.Replace(valid, `true`, `"yes"`, 1), "Work"), "invalid_schedule", "settings"},
		"missing enabled":    {filesFor(strings.Replace(valid, `"enabled":true,`, "", 1), "Work"), "invalid_schedule", "settings.enabled"},
		"missing version":    {filesFor(strings.Replace(valid, `"version":1,`, "", 1), "Work"), "invalid_schedule", "settings.version"},
		"future version":     {filesFor(strings.Replace(valid, `"version":1`, `"version":2,"later":true`, 1), "Work"), "unsupported_version", "settings.version"},
		"blank name":         {filesFor(settingsJSON("  ", true, dailyRule), "Work"), "invalid_schedule", "settings.name"},
		"long name":          {filesFor(settingsJSON(strings.Repeat("é", 121), true, dailyRule), "Work"), "invalid_schedule", "settings.name"},
		"control in name":    {filesFor(settingsJSON(`a\u0007b`, true, dailyRule), "Work"), "invalid_schedule", "settings.name"},
		"zone abbreviation":  {filesFor(strings.Replace(valid, "UTC", "EST", 1), "Work"), "invalid_schedule", "settings.timezone"},
		"local zone":         {filesFor(strings.Replace(valid, "UTC", "Local", 1), "Work"), "invalid_schedule", "settings.timezone"},
		"offset zone":        {filesFor(strings.Replace(valid, "UTC", "+02:00", 1), "Work"), "invalid_schedule", "settings.timezone"},
		"script missing":     {filesFor(script, "Work"), "invalid_schedule", "script"},
		"script blank":       {scheduleFiles{Settings: []byte(script), Prompt: []byte("Work"), Script: []byte(" \n")}, "invalid_schedule", "script"},
		"script not used":    {scheduleFiles{Settings: []byte(valid), Prompt: []byte("Work"), Script: []byte("print()")}, "invalid_schedule", "script"},
		"unknown rule":       {filesFor(settingsJSON("Review", true, `{"type":"hourly"}`), "Work"), "invalid_schedule", "settings.schedule.type"},
		"other rule's field": {filesFor(settingsJSON("Review", true, `{"type":"daily","at":"09:00","every":"5m"}`), "Work"), "invalid_schedule", "settings.schedule.every"},
		"missing rule field": {filesFor(settingsJSON("Review", true, `{"type":"interval","every":"5m"}`), "Work"), "invalid_schedule", "settings.schedule.anchor"},
	} {
		t.Run(name, func(t *testing.T) {
			d := parseDefinition("review", test.files)
			if d.Issue == nil || d.Issue.Code != test.code || d.Issue.Fields[test.field] == "" {
				t.Fatalf("expected %s at %s, got %+v", test.code, test.field, d.Issue)
			}
		})
	}
	if d := parseDefinition("review", filesFor(valid, large)); d.Issue != nil {
		t.Fatalf("a prompt of exactly the limit was refused: %v", d.Issue)
	}
	if d := parseDefinition("review", filesFor(strings.Replace(valid, `"version":1`, `"version":2`, 1), "Work")); d.Protected == "" {
		t.Fatal("a future version can be overwritten")
	}
	if d := parseDefinition("review", filesFor("{\n\n oops}", "Work")); !strings.Contains(d.Issue.Message, "line 3") {
		t.Fatalf("syntax error has no line: %s", d.Issue.Message)
	}
}

func TestRecurringDefinitionRevisionAndTiming(t *testing.T) {
	base := parseDefinition("review", filesFor(settingsJSON("Review", true, dailyRule), "Work"))
	renamed := parseDefinition("review", filesFor(settingsJSON("Renamed", true, `{ "at": "09:00", "type": "daily" }`), "Other work"))
	if base.Revision == renamed.Revision || base.timing() != renamed.timing() {
		t.Fatal("a name, prompt or formatting edit must change the revision and keep the timing")
	}
	retimed := parseDefinition("review", filesFor(settingsJSON("Review", true, `{"type":"daily","at":"10:00"}`), "Work"))
	if base.timing() == retimed.timing() {
		t.Fatal("a rule edit kept the timing")
	}
	if scheduleRevision("review", scheduleFiles{Script: []byte{}}) == scheduleRevision("review", scheduleFiles{}) {
		t.Fatal("an empty file has the same revision as a missing file")
	}
	if scheduleRevision("a", base.Files) == scheduleRevision("b", base.Files) {
		t.Fatal("the revision ignores the ID")
	}
	if d := parseDefinition("review", filesFor(settingsJSON(" ", true, dailyRule), "Work")); !d.Settings.Enabled {
		t.Fatal("an unrelated problem hides that the schedule is enabled, so a repair would disable it")
	}
	if d := parseDefinition("review", filesFor(settingsJSON("Review", true, dailyRule), "---\nmax_retries: PRIVATE_VALUE\n---\nWork")); d.Issue == nil || strings.Contains(d.Issue.Message, "PRIVATE") {
		t.Fatalf("an issue repeats prompt text: %+v", d.Issue)
	}
	if d := parseDefinition("review", filesFor(settingsJSON("Review", true, dailyRule), "---\n\"\\e[31mbad\": 1\n---\nWork")); d.Issue == nil || strings.ContainsAny(d.Issue.Message, "\x1b\n") {
		t.Fatalf("a key must not reach a terminal or a log with its control characters: %+v", d.Issue)
	}
	interval := settingsJSON("Review", true, `{"type":"interval","every":"90m","anchor":"2026-12-18T08:00:00Z"}`)
	moved := strings.Replace(interval, "UTC", "Asia/Jerusalem", 1)
	if parseDefinition("review", filesFor(interval, "Work")).timing() != parseDefinition("review", filesFor(moved, "Work")).timing() {
		t.Fatal("the display zone changed an interval's timing")
	}
	daily := strings.Replace(settingsJSON("Review", true, dailyRule), "UTC", "Asia/Jerusalem", 1)
	if base.timing() == parseDefinition("review", filesFor(daily, "Work")).timing() {
		t.Fatal("the zone must change a daily schedule's timing")
	}
}

func TestRecurringDefinitionInstants(t *testing.T) {
	if got := instant(t, "2026-12-18T10:00:00.250+02:00"); !got.Equal(time.Date(2026, 12, 18, 8, 0, 0, 250e6, time.UTC)) {
		t.Fatalf("parsed %s", got)
	}
	for _, bad := range []string{"", "2026-12-18", "2026-12-18T08:00:00", "2026-12-18T08:00:00.1234Z", "2026-12-18 08:00:00Z", "2026-13-18T08:00:00Z", "2026-12-18T08:00:00Z\n", "9999-12-31T23:30:00-02:00", "0000-01-01T00:00:00+02:00"} {
		if _, err := parseInstant(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
