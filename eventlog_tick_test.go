package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestEventLogTicking: the goroutine of open removes old files at the start
// and after a change of the settings, finds a removed file, and ends with close.
func TestEventLogTicking(t *testing.T) {
	now := time.Now()
	s := testSettings(t, nil)
	old := putLogFile(t, s.folder("logs"), now.Add(-40*24*time.Hour), []string{recordLine(now, "run.paused")}, 0)
	l := newTestLog(t, s, now)
	l.now = time.Now
	l.every = 20 * time.Millisecond
	l.open(s)
	eventually(t, "the old file is removed", func() bool { _, err := os.Lstat(old); return err != nil })
	l.emit(runPaused, where{Run: "r"}, "Paused", nil)
	first := l.names(t)
	must(t, os.Remove(filepath.Join(l.folder, first[0])))
	eventually(t, "a new file", func() bool {
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		return len(l.names(t)) == 1 && l.names(t)[0] != first[0]
	})
	l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 1})
	if l.ticker != nil {
		t.Error("the goroutine still runs")
	}
	t.Run("a change of the settings", func(t *testing.T) {
		l := newTestLog(t, s, now)
		l.now = time.Now
		l.every = time.Hour
		l.open(s)
		old := putLogFile(t, s.folder("logs"), now.Add(-40*24*time.Hour), nil, 0)
		l.configure(s)
		eventually(t, "the old file is removed", func() bool { _, err := os.Lstat(old); return err != nil })
	})
}
