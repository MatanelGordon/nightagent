package main

import (
	"io"
	"os"
	"strings"
	stdatomic "sync/atomic"
	"syscall"
	"testing"
	"time"
)

// failingFile is a log file whose writes fail while broken is set: the first
// one after half of its line, as on a full disk.
type failingFile struct {
	logFile
	broken *stdatomic.Bool
	halves *stdatomic.Int32
}

func (f failingFile) Write(p []byte) (int, error) {
	if !f.broken.Load() {
		return f.logFile.Write(p)
	}
	if f.halves.Add(1) == 1 {
		n, _ := f.logFile.Write(p[:len(p)/2])
		return n, &os.PathError{Op: "write", Path: "log", Err: syscall.ENOSPC}
	}
	return 0, &os.PathError{Op: "write", Path: "log", Err: syscall.ENOSPC}
}

// breakable lets a log write through failingFile.
func breakable(l *eventLog) *stdatomic.Bool {
	broken := &stdatomic.Bool{}
	halves := &stdatomic.Int32{}
	l.openFile = func(path string, flag int, perm os.FileMode) (logFile, error) {
		f, err := openLogFile(path, flag, perm)
		if err != nil {
			return nil, err
		}
		return failingFile{logFile: f, broken: broken, halves: halves}, nil
	}
	return broken
}

// TestEventLogReadOnly: a log that cannot be written goes on in the journal,
// says so once, and counts what the files missed when they work again.
func TestEventLogReadOnly(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	t.Run("the writer fails", func(t *testing.T) {
		l := newTestLog(t, testSettings(t, nil), noon)
		broken := breakable(l.eventLog)
		l.open(l.s)
		l.emit(filler, where{}, "Before", fields{"n": 0})
		broken.Store(true)
		for n := 1; n <= 100; n++ {
			l.clock.add(time.Second)
			l.emit(filler, where{}, "Missed", fields{"n": n})
		}
		journal := l.journal.String()
		if strings.Count(journal, "ERROR log.write_failed") != 1 || strings.Count(journal, "INFO test.filler") != 101 || !strings.Contains(journal, "n=100") {
			t.Errorf("journal:\n%.2000s", journal)
		}
		h := l.health()
		if h.Writable || !strings.Contains(h.Error, "no space left") || !h.Since.Equal(noon.Add(time.Second)) {
			t.Errorf("health: %+v", h)
		}
		l.tick(l.clock.now())
		if h := l.health(); h.Writable {
			t.Error("writable while the writer still fails")
		}
		broken.Store(false)
		l.clock.add(10 * time.Second)
		l.tick(l.clock.now())
		l.emit(filler, where{}, "After", fields{"n": 101})
		records := l.records(t)
		if got := recordEvents(records); got != "test.filler log.write_resumed test.filler" {
			t.Fatalf("records: %s", got)
		}
		resumed := dataOf(records[1])
		if resumed["missed"] != 100.0 || resumed["since_at"] != "2026-12-18T12:00:01.000Z" || !strings.Contains(resumed["err"].(string), "no space left") {
			t.Errorf("log.write_resumed: %v", resumed)
		}
		if h := l.health(); !h.Writable || h.Error != "" {
			t.Errorf("health: %+v", h)
		}
	})
	t.Run("the folder is a file at the start", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		must(t, os.WriteFile(folder, []byte("not a folder"), 0640))
		l := newTestLog(t, s, noon)
		l.open(s)
		if h := l.health(); h.Writable || h.Error == "" {
			t.Errorf("health: %+v", h)
		}
		for n := 1; n <= 3; n++ {
			l.emit(filler, where{}, "Missed", fields{"n": n})
		}
		must(t, os.Remove(folder))
		l.clock.add(10 * time.Second)
		l.tick(l.clock.now())
		records := l.records(t)
		if got := recordEvents(records); got != "log.write_resumed" || dataOf(records[0])["missed"] != 3.0 {
			t.Errorf("records: %v", records)
		}
		if journal := l.journal.String(); strings.Count(journal, "ERROR log.write_failed") != 1 || strings.Count(journal, "INFO test.filler") != 3 {
			t.Errorf("journal:\n%s", journal)
		}
	})
}

// TestEventLogJournal: each record is one readable line in the journal.
func TestEventLogJournal(t *testing.T) {
	l := openTestLog(t, time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC), func(c config) { c["logs"]["level"] = "debug" })
	l.emit(stepFailed, where{Run: "2026-12-18_1700", Step: "02a-refactor.md"}, "02a-refactor failed after 4 attempts", fields{"cause": "attempt", "exit_code": 1, "attempts": 4, "err": "tests failed"})
	emitLevels(l)
	for i := 0; i < 3; i++ {
		l.emit(loginRefused, where{}, "A wrong password", fields{"address": "192.0.2.7", "err": "wrong name or password"})
	}
	l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 5})
	want := []string{
		`ERROR step.failed run=2026-12-18_1700 step=02a-refactor.md 02a-refactor failed after 4 attempts · cause=attempt exit_code=1 attempts=4 err="tests failed"`,
		`ERROR run.state_failed run=r Not saved · file=run.json err="disk full"`,
		`WARN step.retrying run=r step=s Retries · phase=run failures=1 max_retries=3 retry_at=2026-12-18T17:00:00Z err=failed`,
		`INFO run.paused run=r Paused`,
		`DEBUG model.called One call · endpoint=/v1/chat/completions duration_ms=3 purpose=report`,
		`INFO service.started NightAgent 0.1.1 listening on 127.0.0.1:8080 · version=0.1.1 mode=serve address=127.0.0.1:8080 previous_stop=none runs=0`,
		`WARN login.refused A wrong password · address=192.0.2.7 err="wrong name or password"`,
		`WARN login.refused A wrong password · address=192.0.2.7 err="wrong name or password" repeats=2 since=2026-12-18T17:00:00Z until=2026-12-18T17:00:00Z`,
		`INFO service.stopped NightAgent stopped · mode=serve reason=signal uptime_s=5`,
	}
	if got := strings.Split(strings.TrimSuffix(l.journal.String(), "\n"), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("journal:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The cases of a log that cannot be written, run by TestEveryEvent with the log
// of the program.
var _ = addEventCases(
	eventCase{event: "log.write_failed", variant: "the writer fails", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var broken *stdatomic.Bool
		clock := useEvents(t, testSettings(t, nil), now, func(l *eventLog) { broken = breakable(l) })
		journal := &lockedBuffer{}
		events.mu.Lock()
		events.journal = journal
		events.mu.Unlock()
		t.Cleanup(func() {
			events.mu.Lock()
			events.journal = io.Discard
			events.mu.Unlock()
		})
		events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		broken.Store(true)
		for i := 0; i < 100; i++ {
			clock.add(time.Second)
			events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		}
		failed := got.named("log.write_failed")
		if len(failed) != 1 || !strings.Contains(failed[0].Data["file"].(string), "nightagent-") || strings.Count(journal.String(), "ERROR log.write_failed") != 1 || strings.Count(journal.String(), "INFO run.paused") != 101 {
			t.Errorf("log.write_failed: %v", failed)
		}
		if h := events.health(); h.Writable || h.Error == "" || !h.Since.Equal(now.Add(time.Second)) {
			t.Errorf("health: %+v", h)
		}
	}},
	eventCase{event: "log.write_resumed", variant: "the writer works again", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var broken *stdatomic.Bool
		clock := useEvents(t, testSettings(t, nil), now, func(l *eventLog) { broken = breakable(l) })
		events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		broken.Store(true)
		for i := 0; i < 100; i++ {
			clock.add(time.Second)
			events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		}
		broken.Store(false)
		events.tick(clock.add(10 * time.Second))
		resumed := got.named("log.write_resumed")
		if len(resumed) != 1 || resumed[0].Data["missed"] != 100 || !resumed[0].Data["since_at"].(time.Time).Equal(now.Add(time.Second)) || !strings.Contains(resumed[0].Data["err"].(string), "no space left") {
			t.Errorf("log.write_resumed: %v", resumed)
		}
	}},
)
