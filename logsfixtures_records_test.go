package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// checkNightRecords holds every record to the registry and section 6 of the
// specification: levels, fields, order, files by day, folding.
func checkNightRecords(t *testing.T, records []nightRecord, runs []nightRun) {
	zone, err := time.LoadLocation(nightZone)
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]bool{}
	for _, r := range runs {
		steps[r.ID] = true
		for _, p := range r.Steps {
			steps[r.ID+"/"+p.Name] = true
		}
	}
	problems := 0
	for i, r := range records {
		where := fmt.Sprintf("%s:%d %s", r.file, r.offset, r.Event)
		for _, problem := range recordProblems(r.record) {
			t.Errorf("%s: %s", where, problem)
		}
		if r.Level != r.def.Level { // the fixture is an older night: it may hold retired events
			t.Errorf("%s: level %s, registry %s", where, r.Level, r.def.Level)
		}
		if r.Level == "warn" || r.Level == "error" {
			problems++
		}
		if r.Message == "" || r.Message != strings.Join(strings.Fields(r.Message), " ") || len([]rune(r.Message)) > maxMessageChars {
			t.Errorf("%s: message %q", where, r.Message)
		}
		if !nightSource.MatchString(r.Src) || len(r.line)+1 > maxRecordBytes {
			t.Errorf("%s: src %q, %d bytes", where, r.Src, len(r.line)+1)
		}
		if r.Run != "" && !steps[r.Run] || r.Step != "" && !steps[r.Run+"/"+r.Step] {
			t.Errorf("%s: no run.json has %s %s", where, r.Run, r.Step)
		}
		if r.Repeats > 0 && (!r.def.Folds || r.Since.After(r.Until) || r.Until.After(r.Time)) {
			t.Errorf("%s: repeats %d from %v to %v", where, r.Repeats, r.Since, r.Until)
		}
		if i == 0 || records[i-1].file != r.file {
			if name := logFileName(r.Time, 1); name != "nightagent-"+r.file+".jsonl" {
				t.Errorf("%s: the first record of a file names it %s", where, name)
			}
			continue
		}
		previous := records[i-1]
		if r.Time.Before(previous.Time) {
			t.Errorf("%s: time goes back from %v to %v", where, previous.Time, r.Time)
		}
		if previous.Time.In(zone).Format("2006-01-02") != r.Time.In(zone).Format("2006-01-02") {
			t.Errorf("%s: one file holds two days", where)
		}
	}
	if len(records) < 350 || len(records) > 450 || problems*100 > len(records)*15 {
		t.Errorf("%d records of which %d are problems; want about 400 and few problems", len(records), problems)
	}
}

// newerThanNight lists events added after the fixture night was recorded,
// which the night cannot hold: history retention and another history folder, putting a run back, a start
// without a settings file, a model URL that contains credentials, an output
// folder that could not be checked, a canceled step whose answer was not
// saved, a step that waits for its output folder, schedules that a start did not
// find, errors reported by the web
// UI, and MCP sessions and hooks.
var newerThanNight = map[string]bool{
	"history.copied":         true,
	"history.copy_failed":    true,
	"history.removed":        true,
	"history.remove_failed":  true,
	"prompt.enqueued":        true,
	"prompt.enqueue_failed":  true,
	"prompt.enqueue_refused": true,
	"settings.file_missing":  true,
	"settings.assist_asked":  true,
	"settings.assist_failed": true,
	"settings.url_secret":    true,
	"settings.output_dir":    true,
	"step.answer_not_saved":  true,
	"step.folder_answered":   true,
	"step.folder_waiting":    true,
	"step.moved":             true,
	"ui.error":               true,
	"ui.request_failed":      true,
	"ui.notice":              true,
	"mcp.confirmed":          true,
	"mcp.asked":              true,
	"schedule.missing":       true,
	"mcp.ask_failed":         true,
	"hook.delivered":         true,
	"hook.failed":            true,
}

// checkNightEvents wants every event that can be in a file, apart from
// login.refused, which question 10 needs to be missing.
func checkNightEvents(t *testing.T, records []nightRecord) {
	count := map[string]int{}
	for _, r := range records {
		count[r.Event]++
	}
	for _, d := range eventList {
		if d.Retired { // the fixture is an older night: it may hold events that are no longer written
			continue
		}
		absent := d.Name == "settings.key_removed" || d.Name == "login.refused" || d.Name == "log.write_failed" || strings.HasPrefix(d.Name, "chat.") || strings.HasPrefix(d.Name, "session.") || newerThanNight[d.Name]
		if absent != (count[d.Name] == 0) {
			t.Errorf("%s is in the night %d times", d.Name, count[d.Name])
		}
	}
}
