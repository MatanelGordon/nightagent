package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// timesOf reads a .times file as its pairs of offset and time.
func timesOf(t *testing.T, path string) [][2]int64 {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	var pairs [][2]int64
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if line == "" {
			continue
		}
		var pair [2]int64
		if _, err := fmt.Sscanf(line, "%d %d", &pair[0], &pair[1]); err != nil {
			t.Fatalf("a line of .times: %q", line)
		}
		pairs = append(pairs, pair)
	}
	return pairs
}

// wantTimesFit fails unless .times has one entry for each line of the log, at
// the offset where that line begins, with times that never go back.
func wantTimesFit(t *testing.T, path string) [][2]int64 {
	t.Helper()
	log, err := os.ReadFile(path)
	must(t, err)
	pairs := timesOf(t, strings.TrimSuffix(path, ".log")+".times")
	if lines := bytes.Count(log, []byte("\n")); lines != len(pairs) {
		t.Fatalf("%d lines and %d times", lines, len(pairs))
	}
	offset := int64(0)
	for i, pair := range pairs {
		if pair[0] != offset {
			t.Fatalf("line %d begins at %d, .times says %d", i+1, offset, pair[0])
		}
		if i > 0 && pair[1] < pairs[i-1][1] {
			t.Fatalf("line %d goes back in time", i+1)
		}
		offset += int64(bytes.IndexByte(log[offset:], '\n') + 1)
	}
	return pairs
}

// failingWriter fails from its write number after+1 on.
type failingWriter struct {
	w      io.Writer
	after  int
	writes int
}

func (f *failingWriter) Write(b []byte) (int, error) {
	f.writes++
	if f.writes > f.after {
		return 0, errors.New("the share is full")
	}
	return f.w.Write(b)
}

func TestStepLog(t *testing.T) {
	dir := t.TempDir()
	at := where{Run: "2026-12-18_1700", Step: "1a-work.md"}
	t.Run("lines", func(t *testing.T) {
		path := filepath.Join(dir, "lines.log")
		l, err := openStepLog(path, 0, at)
		must(t, err)
		var want strings.Builder
		for i := 0; i < 1000; i++ {
			line := fmt.Sprintf("line %d", i)
			switch {
			case i%100 == 7:
				line = ""
			case i == 500 || i == 900:
				line = strings.Repeat("ü", 2<<20) // 4 MB
			}
			l.write(line)
			want.WriteString(line + "\n")
		}
		must(t, l.close())
		got, err := os.ReadFile(path)
		must(t, err)
		if string(got) != want.String() || l.cut {
			t.Fatal("nothing may be lost without a limit")
		}
		wantTimesFit(t, path)
	})
	t.Run("limit", func(t *testing.T) {
		got := captureEvents(t)
		path := filepath.Join(dir, "limit.log")
		for attempt := 1; attempt <= 2; attempt++ {
			l, err := openStepLog(path, 10<<10, at) // the limit falls inside the third line
			must(t, err)
			for i := 0; i < 5; i++ {
				l.write(fmt.Sprintf("attempt %d %s", attempt, strings.Repeat("x", 4000)))
			}
			must(t, l.close())
			if !l.cut {
				t.Fatal("not cut")
			}
		}
		b, err := os.ReadFile(path)
		must(t, err)
		lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		if len(lines) != 6 || !strings.HasPrefix(lines[2], "[NightAgent]") || !strings.Contains(lines[2], "limit") || !strings.HasPrefix(lines[3], "attempt 2 ") || lines[5] != lines[2] {
			t.Fatalf("lines: %d, %.60q", len(lines), lines)
		}
		wantTimesFit(t, path)
		if full := got.named("step.log_full"); len(full) != 2 || full[0].Step != "1a-work.md" {
			t.Fatalf("full: %+v", full)
		}
	})
	// The limit stops the attempt's output, not NightAgent's own lines, such as
	// why the attempt failed (review 2, log-5).
	t.Run("own lines after the limit", func(t *testing.T) {
		captureEvents(t)
		path := filepath.Join(dir, "own.log")
		l, err := openStepLog(path, 100, at)
		must(t, err)
		l.write("[NightAgent] attempt at 2026-12-18T17:00:00Z (resuming: false)")
		l.write(strings.Repeat("x", 200))
		l.write("more output")
		l.write("[NightAgent] the harness reported: tests failed\nin two lines")
		l.write("[NightAgent] " + strings.Repeat("y", 3*stepLogNoteChars))
		must(t, l.close())
		b, err := os.ReadFile(path)
		must(t, err)
		lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		if len(lines) != 5 || !strings.Contains(lines[1], "limit") || lines[2] != "[NightAgent] the harness reported: tests failed" || lines[3] != "in two lines" ||
			utf8.RuneCountInString(lines[4]) != stepLogNoteChars || strings.Contains(string(b), "more output") {
			t.Fatalf("lines: %.80q", lines)
		}
		wantTimesFit(t, path)
	})
	t.Run("writer fails", func(t *testing.T) {
		got := captureEvents(t)
		path := filepath.Join(dir, "fails.log")
		l, err := openStepLog(path, 0, at)
		must(t, err)
		l.out = &failingWriter{w: l.out, after: 2}
		for i := 0; i < 10; i++ {
			l.write(fmt.Sprintf("line %d", i))
		}
		must(t, l.close())
		failed := got.named("step.log_failed")
		if len(failed) != 1 || !is(failed[0], "lost_lines", 8) || !is(failed[0], "file", path) || !strings.Contains(fieldText(failed[0].Data["err"]), "full") {
			t.Fatalf("failed: %+v", failed)
		}
		wantTimesFit(t, path)
	})
	t.Run("times cannot be written", func(t *testing.T) {
		got := captureEvents(t)
		path := filepath.Join(dir, "notimes.log")
		must(t, os.MkdirAll(timesPath(path), 0750))
		write(t, filepath.Join(timesPath(path), "keep"), "a folder in place of the times")
		l, err := openStepLog(path, 0, at)
		must(t, err)
		l.write("one")
		l.write("two")
		must(t, l.close())
		if b, err := os.ReadFile(path); err != nil || string(b) != "one\ntwo\n" {
			t.Fatalf("the step log lost lines: %q, %v", b, err)
		}
		failed := got.named("step.log_failed")
		if len(failed) != 1 || !is(failed[0], "file", timesPath(path)) || !is(failed[0], "lost_lines", 2) {
			t.Fatalf("failed: %+v", failed)
		}
	})
	t.Run("clock goes back", func(t *testing.T) {
		path := filepath.Join(dir, "clock.log")
		clock := []int64{2000, 3000, 1000, 4000}
		for attempt := 0; attempt < 2; attempt++ {
			l, err := openStepLog(path, 0, at)
			must(t, err)
			l.now = func() time.Time {
				next := clock[0]
				clock = clock[1:]
				return time.UnixMilli(next)
			}
			l.write("one")
			l.write("two")
			must(t, l.close())
		}
		pairs := wantTimesFit(t, path)
		if pairs[2][1] != 3000 || pairs[3][1] != 4000 {
			t.Fatalf("times: %v", pairs)
		}
	})
	// An error of Git or of the harness can hold several lines: each gets its
	// own time, and the log has the same bytes as before.
	t.Run("several lines in one write", func(t *testing.T) {
		path := filepath.Join(dir, "several.log")
		l, err := openStepLog(path, 0, at)
		must(t, err)
		texts := []string{
			"git worktree: exit status 128: Preparing worktree (new branch 'nightagent/r-a')\nfatal: 'nightagent/r-a' is already checked out at '/srv/w'",
			"[NightAgent] attempt at 2026-12-18T17:00:00Z (resuming: false)",
			"ends in a newline\n",
			"\n\nthree empty lines before this one",
		}
		var want strings.Builder
		for _, text := range texts {
			l.write(text)
			want.WriteString(text + "\n")
		}
		must(t, l.close())
		if b, err := os.ReadFile(path); err != nil || string(b) != want.String() {
			t.Fatalf("the step log changed: %q, %v", b, err)
		}
		if pairs := wantTimesFit(t, path); len(pairs) != 8 {
			t.Fatalf("times: %v", pairs)
		}
	})
}

// TestStepLogUnchanged: the step log is the same, byte for byte, as the one
// written before the times, so the live view and the report that read it are too.
func TestStepLogUnchanged(t *testing.T) {
	sample, err := os.ReadFile(filepath.Join("testdata", "harness", "claude.jsonl"))
	must(t, err)
	lines := append([]string{"[NightAgent] attempt at 2026-12-18T17:00:00Z (resuming: false)", "", "[stderr] warning: ünïcode"}, strings.Split(strings.TrimSuffix(string(sample), "\n"), "\n")...)
	var before bytes.Buffer
	for _, line := range lines {
		fmt.Fprintln(&before, line) // what the runner wrote until now
	}
	path := filepath.Join(t.TempDir(), "1a-work.md.log")
	l, err := openStepLog(path, 200<<20, where{})
	must(t, err)
	for _, line := range lines {
		l.write(line)
	}
	must(t, l.close())
	after, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(before.Bytes(), after) {
		t.Fatal("the step log changed")
	}
}

// oldRun writes a run that finished at that time, with a step log, times, an
// answer and a report for each step, as an earlier start left them.
func oldRun(t *testing.T, s *settings, id string, finished time.Time, steps ...*step) {
	t.Helper()
	state := filepath.Join(s.folder("results"), id, ".state")
	must(t, os.MkdirAll(state, 0750))
	must(t, os.MkdirAll(filepath.Join(s.folder("responses"), id), 0750))
	for _, p := range steps {
		p.Chain, p.Attempts = "a", 1
		write(t, filepath.Join(state, p.Name+".log"), "a session\n")
		write(t, filepath.Join(state, p.Name+".times"), "0 1765990800000\n")
		write(t, filepath.Join(s.folder("results"), id, outputName(p.Name, ".md")), "the answer")
		write(t, filepath.Join(s.folder("responses"), id, outputName(p.Name, ".html")), "the report")
	}
	b, err := json.Marshal(run{ID: id, Started: finished.Add(-time.Hour), Finished: finished, Steps: steps})
	must(t, err)
	write(t, filepath.Join(state, "run.json"), string(b))
}

// sessionKept says whether the step log and its times of a step are still there.
func sessionKept(s *settings, id, name string) bool {
	_, logErr := os.Stat(filepath.Join(s.folder("results"), id, ".state", name+".log"))
	_, timesErr := os.Stat(filepath.Join(s.folder("results"), id, ".state", name+".times"))
	return logErr == nil && timesErr == nil
}

// storedOutput reads the output state of a step from run.json on disk.
func storedOutput(t *testing.T, s *settings, id, name string) *outputState {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.folder("results"), id, ".state", "run.json"))
	must(t, err)
	var r run
	must(t, json.Unmarshal(b, &r))
	return r.getStep(name).Output
}

func TestStepLogRemoval(t *testing.T) {
	now := time.Now()
	t.Run("30 days", func(t *testing.T) {
		got := captureEvents(t)
		s := testSettings(t, func(c config) { c["logs"]["step_keep_days"] = 30 })
		oldRun(t, s, "old", now.AddDate(0, 0, -31), &step{Name: "1a-done.md", Status: "done", Report: "ready"}, &step{Name: "2a-waits.md", Status: "done", Report: "queued"})
		oldRun(t, s, "young", now.AddDate(0, 0, -29), &step{Name: "1a-done.md", Status: "done", Report: "ready"})
		oldRun(t, s, "rerun", time.Time{}, &step{Name: "1a-running.md", Status: "running"})
		e := idleEngine(t, s)
		e.removeStepLogs(now)
		if sessionKept(s, "old", "1a-done.md") || !sessionKept(s, "old", "2a-waits.md") || !sessionKept(s, "young", "1a-done.md") || !sessionKept(s, "rerun", "1a-running.md") {
			t.Fatal("wrong sessions removed")
		}
		output := storedOutput(t, s, "old", "1a-done.md")
		if output == nil || output.State != "removed" || output.KeepDays != 30 || output.At.IsZero() || storedOutput(t, s, "old", "2a-waits.md") != nil {
			t.Fatalf("output: %+v", output)
		}
		for _, path := range []string{filepath.Join(s.folder("results"), "old", "1a-done.md"), filepath.Join(s.folder("responses"), "old", "1a-done.html")} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("the answer or the report went: %v", err)
			}
		}
		if removed := got.named("log.removed"); len(removed) != 1 || !is(removed[0], "kind", "sessions") || !is(removed[0], "files", 2) || !is(removed[0], "because", "age") {
			t.Fatalf("removed: %+v", removed)
		}
		e.removeStepLogs(now)
		if len(got.named("log.removed")) != 1 {
			t.Fatal("a round that removed nothing wrote a record")
		}
	})
	t.Run("0 keeps them", func(t *testing.T) {
		s := testSettings(t, func(c config) { c["logs"]["step_keep_days"] = 0 })
		oldRun(t, s, "ancient", now.AddDate(-5, 0, 0), &step{Name: "1a-done.md", Status: "done", Report: "ready"})
		idleEngine(t, s).removeStepLogs(now)
		if !sessionKept(s, "ancient", "1a-done.md") {
			t.Fatal("0 removed a session")
		}
	})
	t.Run("a week by default", func(t *testing.T) {
		s := testSettings(t, nil)
		oldRun(t, s, "eight", now.AddDate(0, 0, -8), &step{Name: "1a-done.md", Status: "done", Report: "ready"})
		oldRun(t, s, "six", now.AddDate(0, 0, -6), &step{Name: "1a-done.md", Status: "done", Report: "ready"})
		idleEngine(t, s).removeStepLogs(now)
		if sessionKept(s, "eight", "1a-done.md") || !sessionKept(s, "six", "1a-done.md") {
			t.Fatal("the default is not a week")
		}
	})
}

var _ = addEventCases(
	eventCase{event: "step.log_failed", cause: func(t *testing.T, got *capturedEvents) {
		previous := stepLogOutput
		stepLogOutput = func(f *os.File) io.Writer { return &failingWriter{w: f, after: 2} }
		t.Cleanup(func() { stepLogOutput = previous })
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		if r := finish(t, e, id, ended); r.Steps[0].Status != "done" {
			t.Fatalf("step: %+v", r.Steps[0])
		}
		failed := oneAbout(t, got, "step.log_failed", "1a-work.md")
		if lost, err := strconv.Atoi(fmt.Sprint(failed.Data["lost_lines"])); err != nil || lost < 1 {
			t.Fatalf("failed: %+v", failed)
		}
	}},
	eventCase{event: "step.log_full", cause: func(t *testing.T, got *capturedEvents) {
		dir := t.TempDir()
		script := filepath.Join(dir, "loud")
		write(t, script, "#!/bin/sh\nyes \"$(printf '%0999d' 0)\" | head -n 3000\nif [ ! -e \"$LOUD_STATE/first\" ]; then : > \"$LOUD_STATE/first\"; exit 1; fi\necho Finished\n")
		must(t, os.Chmod(script, 0700))
		t.Setenv("LOUD_STATE", dir)
		s := quietSettings(t, func(c config) {
			c["harness"]["command"] = []string{script, "{prompt}"}
			c["logs"]["step_max_mb"] = 1
		})
		e, id := startNight(t, s, map[string]string{"1a-loud.md": "Print a lot"})
		r := finish(t, e, id, ended)
		if p := r.Steps[0]; p.Status != "done" || p.Attempts != 2 || p.Output == nil || p.Output.State != "cut" || p.Output.LimitMB != 1 {
			t.Fatalf("step: %+v, %+v", p, p.Output)
		}
		full := about(got, "step.log_full", "1a-loud.md")
		if len(full) != 2 || !is(full[0], "limit_mb", 1) {
			t.Fatalf("full: %+v", full)
		}
		b, err := os.ReadFile(filepath.Join(s.folder("results"), id, ".state", "1a-loud.md.log"))
		must(t, err)
		attempts := strings.Split(string(b), "[NightAgent] attempt at")
		if len(attempts) != 3 || !strings.Contains(attempts[2], "000\n") || len(b) > 3<<20 {
			t.Fatalf("the second attempt was not stored again: %d attempts, %d bytes", len(attempts), len(b))
		}
	}},
	eventCase{event: "log.removed", variant: "sessions", cause: func(t *testing.T, got *capturedEvents) {
		s := testSettings(t, func(c config) { c["logs"]["step_keep_days"] = 30 })
		oldRun(t, s, "old", time.Now().AddDate(0, 0, -31), &step{Name: "1a-done.md", Status: "done", Report: "ready"})
		e := idleEngine(t, s)
		e.removeStepLogs(time.Now())
		removed := got.named("log.removed")
		if len(removed) != 1 || !is(removed[0], "kind", "sessions") || !is(removed[0], "files", 2) || !is(removed[0], "bytes", len("a session\n")+len("0 1765990800000\n")) || !is(removed[0], "because", "age") {
			t.Fatalf("removed: %+v", removed)
		}
		e.removeStepLogs(time.Now())
		if len(got.named("log.removed")) != 1 {
			t.Fatal("nothing removed gave a record")
		}
	}},
	eventCase{event: "log.remove_failed", variant: "sessions", cause: func(t *testing.T, got *capturedEvents) {
		s := testSettings(t, func(c config) { c["logs"]["step_keep_days"] = 30 })
		oldRun(t, s, "old", time.Now().AddDate(0, 0, -31), &step{Name: "1a-stuck.md", Status: "done", Report: "ready"}, &step{Name: "2a-done.md", Status: "done", Report: "ready"})
		stuck := filepath.Join(s.folder("results"), "old", ".state", "1a-stuck.md.log")
		must(t, os.Remove(stuck))
		must(t, os.MkdirAll(stuck, 0750))
		write(t, filepath.Join(stuck, "keep"), "a folder in place of a step log")
		idleEngine(t, s).removeStepLogs(time.Now())
		failed := got.named("log.remove_failed")
		if len(failed) != 1 || !is(failed[0], "kind", "sessions") || !is(failed[0], "files", 1) || !is(failed[0], "paths", []string{stuck}) {
			t.Fatalf("failed: %+v", failed)
		}
		if sessionKept(s, "old", "2a-done.md") || storedOutput(t, s, "old", "1a-stuck.md") != nil {
			t.Fatal("the other old files were not removed, or the stuck one counts as removed")
		}
	}},
)
