package main

import (
	"os"
	"path/filepath"
	"strings"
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
	l.every = 20 * time.Millisecond
	l.open(s)
	eventually(t, "the old file is removed", func() bool { _, err := os.Lstat(old); return err != nil })
	l.emit(runPaused, where{Run: "r"}, "Paused", nil)
	first := l.names(t)
	must(t, os.Remove(filepath.Join(l.folder, first[0])))
	// The clock stands still, so the new file may have the name of the removed one
	// (a name is the millisecond of its first record). The removed file cannot come
	// back by itself, so any file in the folder is the new one. Inodes are no proof
	// either: a freed inode is given out again.
	eventually(t, "a new file", func() bool {
		l.emit(runPaused, where{Run: "r"}, "Paused again", nil)
		return len(l.names(t)) == 1
	})
	body, err := os.ReadFile(filepath.Join(l.folder, l.names(t)[0]))
	must(t, err)
	if !strings.Contains(string(body), "Paused again") {
		t.Errorf("the new file lacks the new record: %s", body)
	}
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
