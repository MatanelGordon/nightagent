package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 5. Prompts and 7. the nightly start

// nightlySettings start the inbox at 17:00 on Fridays.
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
		e.mu.Lock()
		e.dispatchInbox(friday(s, "17:00:03"))
		e.mu.Unlock()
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
		prompts(t, s, map[string]string{"1a-night.md": "Night work"})
		marker := filepath.Join(s.folder("results"), ".last-schedule")
		must(t, os.MkdirAll(marker, 0750))
		write(t, filepath.Join(marker, "keep"), "a folder in place of the marker")
		e := idleEngine(t, s)
		for i := 0; i < 20; i++ {
			e.mu.Lock()
			e.dispatchInbox(friday(s, "17:00:00").Add(time.Duration(i) * 2 * time.Second))
			e.mu.Unlock()
		}
		if started := got.named("run.started"); len(started) != 1 {
			t.Fatalf("the night started %d times", len(started))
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
		if len(reads) < 19 {
			t.Fatalf("%d records of the marker that cannot be read: %+v", len(reads), failed)
		}
		wantFolds(t, reads)
	}},
	eventCase{event: "schedule.missed", cause: func(t *testing.T, got *capturedEvents) {
		s := nightlySettings(t)
		e := idleEngine(t, s)
		missed := func(last, now time.Time) []record {
			before := len(got.named("schedule.missed"))
			e.noteMissedNight(last, now)
			return got.named("schedule.missed")[before:]
		}
		found := missed(friday(s, "16:00:00"), friday(s, "18:00:00"))
		if len(found) != 1 || !isTime(found[0], "due_at", friday(s, "17:00:00")) || !isTime(found[0], "last_record_at", friday(s, "16:00:00")) || !strings.Contains(fieldText(found[0].Data["err"]), "17:00") {
			t.Fatalf("missed: %+v", found)
		}
		if found = missed(friday(s, "16:00:00").AddDate(0, 0, -21), friday(s, "18:00:00")); len(found) != 1 || !isTime(found[0], "due_at", friday(s, "17:00:00")) {
			t.Fatalf("several missed nights: %+v", found)
		}
		for name, times := range map[string][2]time.Time{
			"the first start ever":       {{}, friday(s, "18:00:00")},
			"a day without a run":        {friday(s, "18:00:00"), friday(s, "18:00:00").AddDate(0, 0, 1)},
			"at 17:00:30, it still runs": {friday(s, "16:00:00"), friday(s, "17:00:30")},
			"a later last record":        {friday(s, "17:30:00"), friday(s, "18:00:00")},
		} {
			if found = missed(times[0], times[1]); len(found) > 0 {
				t.Errorf("%s: %+v", name, found)
			}
		}
	}},
	eventCase{event: "schedule.missed", variant: "start", cause: func(t *testing.T, got *capturedEvents) {
		// A real start reads the last record of the log: service.stopped three hours
		// ago, with the nightly run due two hours ago.
		now := time.Now()
		last, due := now.Add(-3*time.Hour).UTC().Truncate(time.Millisecond), now.Add(-2*time.Hour).Truncate(time.Minute)
		s := quietSettings(t, nil)
		s.values["schedule"]["start"] = due.In(s.zone).Format("15:04")
		s.values["schedule"]["days"] = []string{due.In(s.zone).Weekday().String()}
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

// TestMissedNightRan: no schedule.missed for a night that started, as its
// marker .last-schedule says, when the log holds no record of it: at level
// warn a night writes none, and an unclean stop leaves service.started of the
// start before as the last record (review 2, log-2). The marker of an earlier
// night does not hide a missed one.
func TestMissedNightRan(t *testing.T) {
	for name, back := range map[string]int{"this night": 0, "a week before": 7} {
		t.Run(name, func(t *testing.T) {
			got := captureEvents(t)
			now := time.Now()
			due := now.Add(-2 * time.Hour).Truncate(time.Minute)
			earlier := now.Add(-8 * time.Hour).UTC().Truncate(time.Millisecond)
			s := quietSettings(t, func(c config) { c["logs"]["level"] = "warn" })
			s.values["schedule"]["start"] = due.In(s.zone).Format("15:04")
			s.values["schedule"]["days"] = []string{due.In(s.zone).Weekday().String()}
			folder := s.folder("logs")
			must(t, os.MkdirAll(folder, 0750))
			line := encodeRecord(record{Time: earlier, Level: "info", Event: "service.started", Message: "NightAgent 0.2.0 listening on 127.0.0.1:8080", Src: "service.go:39", def: serviceStarted}, fields{"version": "0.2.0", "mode": "serve", "address": "127.0.0.1:8080", "previous_stop": "clean", "runs": 0})
			must(t, os.WriteFile(filepath.Join(folder, logFileName(earlier, 1)), append(line, '\n'), 0640))
			scheduled := wall(due.In(s.zone), s.str("schedule", "start"))
			write(t, filepath.Join(s.folder("results"), ".last-schedule"), scheduled.AddDate(0, 0, -back).Format(time.RFC3339))
			idleEngine(t, s)
			missed := got.named("schedule.missed")
			if back == 0 && len(missed) > 0 {
				t.Errorf("schedule.missed for a night that started: %+v", missed)
			}
			if back > 0 && (len(missed) != 1 || !isTime(missed[0], "due_at", due)) {
				t.Errorf("missed: %+v", missed)
			}
		})
	}
}
