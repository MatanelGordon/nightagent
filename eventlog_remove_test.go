package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEventLogRemoval: files go by the time in their name, then the oldest
// until all are below total_mb; never the file in use or a file of others.
func TestEventLogRemoval(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	// aged makes old files whose file times say the opposite of their names.
	aged := func(t *testing.T, folder string) map[string]string {
		paths := map[string]string{}
		for _, c := range []struct {
			name string
			age  time.Duration
			mod  time.Time
		}{{"29", 29 * day, now.Add(-40 * day)}, {"30", 30 * day, now.Add(-40 * day)}, {"31", 31 * day, now}, {"31 old", 31*day + time.Hour, now.Add(-40 * day)}} {
			paths[c.name] = putLogFile(t, folder, now.Add(-c.age), []string{recordLine(now.Add(-c.age), "run.paused")}, 1024)
			must(t, os.Chtimes(paths[c.name], c.mod, c.mod))
		}
		return paths
	}
	exists := func(path string) bool {
		_, err := os.Lstat(path)
		return err == nil
	}
	// removed are the records about removal in the file that the log wrote.
	removed := func(t *testing.T, l *testLog) []map[string]any {
		var found []map[string]any
		for _, line := range fileLines(t, filepath.Join(l.folder, logFileName(now, 1))) {
			r := parseRecord(t, line)
			if r["event"] == "log.removed" || r["event"] == "log.remove_failed" {
				found = append(found, r)
			}
		}
		return found
	}

	t.Run("by the time in the name", func(t *testing.T) {
		s := testSettings(t, nil)
		paths := aged(t, s.folder("logs"))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		if exists(paths["31"]) || exists(paths["31 old"]) || !exists(paths["30"]) || !exists(paths["29"]) {
			t.Errorf("29 %v, 30 %v, 31 %v, 31 old %v", exists(paths["29"]), exists(paths["30"]), exists(paths["31"]), exists(paths["31 old"]))
		}
		found := removed(t, l)
		if len(found) != 1 || fmt.Sprint(dataOf(found[0])) != "map[because:age bytes:2048 files:2 kind:records]" {
			t.Errorf("records: %v", found)
		}
		l.configure(l.s)
		l.tick(now)
		if len(removed(t, l)) != 1 {
			t.Error("a round removed nothing and was written down")
		}
	})
	t.Run("keep_days 0", func(t *testing.T) {
		s := testSettings(t, func(c config) { c["logs"]["keep_days"] = 0 })
		paths := aged(t, s.folder("logs"))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		for name, path := range paths {
			if !exists(path) {
				t.Errorf("%s was removed", name)
			}
		}
		if found := removed(t, l); len(found) != 0 {
			t.Errorf("records: %v", found)
		}
	})
	t.Run("by size", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		var paths []string
		for i := 25; i >= 1; i-- {
			paths = append(paths, putLogFile(t, folder, now.Add(-time.Duration(i)*time.Hour), nil, 10*megabyte))
		}
		foreign := filepath.Join(folder, "notes.txt")
		must(t, os.WriteFile(foreign, nil, 0640))
		must(t, os.Truncate(foreign, 300*megabyte))
		almost := filepath.Join(folder, "nightagent-latest.jsonl")
		must(t, os.WriteFile(almost, []byte("x\n"), 0640))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		// 25 files of 10 MB and the one in use: six go, and 200 MB of them stay.
		for i, path := range paths {
			if exists(path) != (i >= 6) {
				t.Errorf("file %d: there %v", i, exists(path))
			}
		}
		if !exists(foreign) || !exists(almost) {
			t.Error("a file of others was removed")
		}
		found := removed(t, l)
		if len(found) != 1 || dataOf(found[0])["files"] != 6.0 || dataOf(found[0])["bytes"] != float64(60*megabyte) || dataOf(found[0])["because"] != "size" {
			t.Errorf("records: %v", found)
		}
	})
	t.Run("the file in use alone is above the total", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		var paths []string
		for i := 3; i >= 1; i-- {
			paths = append(paths, putLogFile(t, folder, now.Add(-time.Duration(48+i)*time.Hour), []string{recordLine(now, "run.paused")}, 0))
		}
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		current := filepath.Join(folder, l.names(t)[3])
		must(t, os.Truncate(current, 210*megabyte))
		l.tick(now)
		if names := l.names(t); len(names) != 1 || filepath.Join(folder, names[0]) != current {
			t.Errorf("left: %v", names)
		}
	})
	t.Run("a file that cannot be removed", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		paths := aged(t, folder)
		blocked := filepath.Join(folder, logFileName(now.Add(-35*day), 1))
		must(t, os.MkdirAll(filepath.Join(blocked, "inside"), 0750))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		if exists(paths["31"]) || !exists(blocked) {
			t.Errorf("31 %v, blocked %v", exists(paths["31"]), exists(blocked))
		}
		found := removed(t, l)
		if len(found) != 2 || found[0]["event"] != "log.removed" || found[1]["event"] != "log.remove_failed" {
			t.Fatalf("records: %v", found)
		}
		failed := dataOf(found[1])
		if failed["kind"] != "records" || failed["files"] != 1.0 || fmt.Sprint(failed["paths"]) != "["+blocked+"]" || failed["err"] == "" {
			t.Errorf("log.remove_failed: %v", failed)
		}
	})
	// The settings refuse such sizes, but no size in MB may turn negative as
	// bytes and so remove every file but the one in use.
	t.Run("sizes too large for bytes", func(t *testing.T) {
		s := testSettings(t, nil)
		s.values["logs"]["total_mb"] = 9000000000000
		s.values["logs"]["file_mb"] = 9000000000000
		folder := s.folder("logs")
		for i := 3; i >= 1; i-- {
			putLogFile(t, folder, now.Add(-time.Duration(i)*time.Hour), []string{recordLine(now.Add(-time.Duration(i)*time.Hour), "run.paused")}, 0)
		}
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		if names := l.names(t); len(names) != 3 {
			t.Errorf("left: %v", names)
		}
		if lines := l.lines(t); len(lines) != 4 {
			t.Errorf("the newest file was not continued: %d records", len(lines))
		}
	})
}

// The cases of removal, run by TestEveryEvent with the log of the program.
var _ = addEventCases(
	eventCase{event: "log.removed", variant: "age and size", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		s := testSettings(t, func(c config) { c["logs"]["total_mb"] = 205 })
		folder := s.folder("logs")
		putLogFile(t, folder, now.Add(-31*24*time.Hour), nil, megabyte)
		for i := 21; i >= 1; i-- {
			putLogFile(t, folder, now.Add(-time.Duration(i)*time.Hour), nil, 10*megabyte)
		}
		clock := useEvents(t, s, now, nil)
		events.tick(now)
		removed := got.named("log.removed")
		if len(removed) != 1 || fmt.Sprint(removed[0].Data) != fmt.Sprintf("map[because:age, size bytes:%d files:2 kind:records]", 11*megabyte) {
			t.Errorf("log.removed: %v", removed)
		}
		clock.add(2 * time.Hour)
		events.tick(clock.now())
		if len(got.named("log.removed")) != 1 {
			t.Error("a round that removed nothing was written down")
		}
	}},
	eventCase{event: "log.remove_failed", variant: "a folder in place of a file", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		s := testSettings(t, nil)
		folder := s.folder("logs")
		old := putLogFile(t, folder, now.Add(-32*24*time.Hour), nil, 0)
		var blocked []string
		for i := 0; i < 7; i++ {
			path := filepath.Join(folder, logFileName(now.Add(-40*24*time.Hour), i+1))
			must(t, os.MkdirAll(filepath.Join(path, "inside"), 0750))
			blocked = append(blocked, path)
		}
		useEvents(t, s, now, nil)
		events.tick(now)
		failed := got.named("log.remove_failed")
		if len(failed) != 1 || failed[0].Data["files"] != 7 || len(failed[0].Data["paths"].([]string)) != maxRemovedPaths || failed[0].Data["paths"].([]string)[0] != blocked[0] {
			t.Errorf("log.remove_failed: %v", failed)
		}
		if _, err := os.Lstat(old); err == nil || len(got.named("log.removed")) != 1 {
			t.Error("the other old file stayed")
		}
	}},
)
