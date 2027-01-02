package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 5. Prompts and 7. the start of the chain

// nightlySettings open the working hours at 17:00 on Fridays, for a day.
func nightlySettings(t *testing.T) *settings {
	t.Helper()
	return quietSettings(t, func(c config) {
		c["schedule"]["days"] = []string{"Friday"}
		c["schedule"]["start"] = "17:00"
	})
}

// friday is 2026-12-18, a Friday, at that time in the timezone of the settings.
func friday(s *settings, clock string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-12-18 "+clock, s.zone)
	return t
}

// keep clears the inbox of these prompts, as a run that took them does.
func keep(t *testing.T, s *settings, items ...prompt) {
	t.Helper()
	e := idleEngine(t, s)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clearInbox("2026-12-18_1700", items)
}

// recordsAfter is true when the first record of later comes after the first of earlier.
func recordsAfter(got *capturedEvents, earlier, later string) bool {
	first := map[string]int{}
	for i, r := range got.all() {
		if _, ok := first[r.Event]; !ok {
			first[r.Event] = i
		}
	}
	a, okA := first[earlier]
	b, okB := first[later]
	return okA && okB && a < b
}

var _ = addEventCases(
	eventCase{event: "prompt.kept", variant: "changed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-changed.md": "Edited after the start"})
		keep(t, s, prompt{Name: "1a-changed.md", Raw: []byte("As it started")})
		kept := got.named("prompt.kept")
		if len(kept) != 1 || !is(kept[0], "why", "changed") || !is(kept[0], "file", "1a-changed.md") || kept[0].Run != "2026-12-18_1700" {
			t.Fatalf("kept: %+v", kept)
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-changed.md")); err != nil {
			t.Fatal("the changed prompt was removed")
		}
	}},
	eventCase{event: "prompt.kept", variant: "unreadable", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		must(t, os.MkdirAll(filepath.Join(s.folder("inbox"), "1a-folder.md"), 0750))
		keep(t, s, prompt{Name: "1a-folder.md", Raw: []byte("A prompt")})
		if kept := got.named("prompt.kept"); len(kept) != 1 || !is(kept[0], "why", "unreadable") {
			t.Fatalf("kept: %+v", kept)
		}
	}},
	eventCase{event: "prompt.kept", variant: "not_removed", cause: func(t *testing.T, got *capturedEvents) {
		if os.Geteuid() == 0 {
			t.Skip("root removes a file from a locked folder")
		}
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-locked.md": "A prompt", "1b-gone.md": "Removed meanwhile"})
		must(t, os.Remove(filepath.Join(s.folder("inbox"), "1b-gone.md")))
		must(t, os.Chmod(s.folder("inbox"), 0500))
		t.Cleanup(func() { os.Chmod(s.folder("inbox"), 0750) })
		keep(t, s, prompt{Name: "1a-locked.md", Raw: []byte("A prompt")}, prompt{Name: "1b-gone.md", Raw: []byte("Removed meanwhile")})
		if kept := got.named("prompt.kept"); len(kept) != 1 || !is(kept[0], "why", "not_removed") {
			t.Fatalf("kept: %+v", kept)
		}
	}},
	eventCase{event: "schedule.triggered", variant: "nightly", cause: func(t *testing.T, got *capturedEvents) {
		s := nightlySettings(t)
		prompts(t, s, map[string]string{"1a-night.md": "Night work"})
		e := idleEngine(t, s)
		chainTick(e, friday(s, "17:00:03"))
		triggered := got.named("schedule.triggered")
		if len(triggered) != 1 || !is(triggered[0], "kind", "nightly") || !is(triggered[0], "late_s", 3) || !isTime(triggered[0], "due_at", friday(s, "17:00:00")) || !lacks(triggered[0], "revision") || triggered[0].Run != "" {
			t.Fatalf("triggered: %+v", triggered)
		}
		if !recordsAfter(got, "schedule.triggered", "run.started") {
			t.Fatal("run.started did not follow")
		}
	}},
	eventCase{event: "schedule.state_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := nightlySettings(t)
		marker := filepath.Join(s.folder("results"), ".last-schedule")
		must(t, os.MkdirAll(marker, 0750))
		write(t, filepath.Join(marker, "keep"), "a folder in place of the marker")
		e := idleEngine(t, s)
		// Three Fridays. The marker is read once when working hours open, and
		// written once when their first start is settled.
		for week := range 3 {
			scheduleFile(t, s, "1a-night.md", "Night work")
			for i := range 20 {
				chainTick(e, friday(s, "17:00:00").AddDate(0, 0, 7*week).Add(time.Duration(i)*2*time.Second))
			}
			endRun(t, e, friday(s, "17:10:00").AddDate(0, 0, 7*week))
		}
		if started := got.named("run.started"); len(started) != 3 {
			t.Fatalf("the working hours started %d runs, want one each", len(started))
		}
		failed := got.named("schedule.state_failed")
		var reads []record
		for _, r := range failed {
			if !is(r, "file", marker) {
				t.Fatalf("failed: %+v", r)
			}
			if fieldText(r.Data["err"]) == fieldText(failed[0].Data["err"]) {
				reads = append(reads, r)
			}
		}
		if len(reads) != 3 || len(failed) != 6 {
			t.Fatalf("%d records of the marker that cannot be read, %d in all: %+v", len(reads), len(failed), failed)
		}
		wantFolds(t, reads)
	}},
	eventCase{event: "schedule.missed", cause: func(t *testing.T, got *capturedEvents) {
		s := nightlySettings(t)
		e := idleEngine(t, s)
		missed := func(last, now time.Time) []record {
			before := len(got.named("schedule.missed"))
			e.noteMissedHours(last, now)
			return got.named("schedule.missed")[before:]
		}
		after := friday(s, "17:00:00").AddDate(0, 0, 1) // The hours of the Friday are over.
		found := missed(friday(s, "16:00:00"), after)
		if len(found) != 1 || !isTime(found[0], "due_at", friday(s, "17:00:00")) || !isTime(found[0], "last_record_at", friday(s, "16:00:00")) || !strings.Contains(fieldText(found[0].Data["err"]), "17:00") {
			t.Fatalf("missed: %+v", found)
		}
		if found = missed(friday(s, "16:00:00").AddDate(0, 0, -21), after); len(found) != 1 || !isTime(found[0], "due_at", friday(s, "17:00:00")) {
			t.Fatalf("several missed working hours: %+v", found)
		}
		for name, times := range map[string][2]time.Time{
			"the first start ever":           {{}, after},
			"hours without a run":            {friday(s, "18:00:00"), after.AddDate(0, 0, 1)},
			"inside the hours it still runs": {friday(s, "16:00:00"), friday(s, "23:00:00")},
			"it ran in a part of the hours":  {friday(s, "17:30:00"), after},
		} {
			if found = missed(times[0], times[1]); len(found) > 0 {
				t.Errorf("%s: %+v", name, found)
			}
		}
	}},
	eventCase{event: "schedule.missed", variant: "start", cause: func(t *testing.T, got *capturedEvents) {
		// A real start reads the last record of the log: service.stopped three hours
		// ago. The working hours opened two hours ago and closed one hour ago.
		now := time.Now()
		last, due := now.Add(-3*time.Hour).UTC().Truncate(time.Millisecond), now.Add(-2*time.Hour).Truncate(time.Minute)
		s := quietSettings(t, nil)
		setHours(s, due, due.Add(time.Hour))
		folder := s.folder("logs")
		must(t, os.MkdirAll(folder, 0750))
		line := encodeRecord(record{Time: last, Level: "info", Event: "service.stopped", Message: "NightAgent stopped", Src: "service.go:1", def: serviceStopped}, fields{"mode": "serve", "reason": "signal", "uptime_s": 60})
		must(t, os.WriteFile(filepath.Join(folder, logFileName(last, 1)), append(line, '\n'), 0640))
		idleEngine(t, s)
		found := got.named("schedule.missed")
		if len(found) != 1 || !isTime(found[0], "due_at", due) || !isTime(found[0], "last_record_at", last) {
			t.Fatalf("missed: %+v", found)
		}
	}},
)

// setHours makes the working hours of s open at open and close at shut, on the
// weekday of open.
func setHours(s *settings, open, shut time.Time) {
	s.values["schedule"]["start"] = open.In(s.zone).Format("15:04")
	s.values["schedule"]["stop_after"] = shut.In(s.zone).Format("15:04")
	s.values["schedule"]["days"] = []string{open.In(s.zone).Weekday().String()}
}

// TestMissedNightRan: no schedule.missed for working hours that started, as
// their marker .last-schedule says, when the log holds no record of them: at
// level warn a start writes none, and an unclean stop leaves service.started
// of the start before as the last record (review 2, log-2). The marker of
// earlier hours does not hide missed ones.
func TestMissedNightRan(t *testing.T) {
	for name, back := range map[string]int{"these hours": 0, "a week before": 7} {
		t.Run(name, func(t *testing.T) {
			got := captureEvents(t)
			now := time.Now()
			due := now.Add(-2 * time.Hour).Truncate(time.Minute)
			earlier := now.Add(-8 * time.Hour).UTC().Truncate(time.Millisecond)
			s := quietSettings(t, func(c config) { c["logs"]["level"] = "warn" })
			setHours(s, due, due.Add(time.Hour))
			folder := s.folder("logs")
			must(t, os.MkdirAll(folder, 0750))
			line := encodeRecord(record{Time: earlier, Level: "info", Event: "service.started", Message: "NightAgent 0.2.0 listening on 127.0.0.1:8080", Src: "service.go:39", def: serviceStarted}, fields{"version": "0.2.0", "mode": "serve", "address": "127.0.0.1:8080", "previous_stop": "clean", "runs": 0})
			must(t, os.WriteFile(filepath.Join(folder, logFileName(earlier, 1)), append(line, '\n'), 0640))
			scheduled := wall(due.In(s.zone), s.str("schedule", "start"))
			write(t, filepath.Join(s.folder("results"), ".last-schedule"), scheduled.AddDate(0, 0, -back).Format(time.RFC3339))
			idleEngine(t, s)
			missed := got.named("schedule.missed")
			if back == 0 && len(missed) > 0 {
				t.Errorf("schedule.missed for working hours that started: %+v", missed)
			}
			if back > 0 && (len(missed) != 1 || !isTime(missed[0], "due_at", due)) {
				t.Errorf("missed: %+v", missed)
			}
		})
	}
}
