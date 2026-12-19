package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tools that the tests of the log share.

// testClock is a clock that a test moves by hand.
type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = at
}

func (c *testClock) add(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
	return c.at
}

// lockedBuffer is a journal that several goroutines may write.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// testLog is a log of its own for one test, on the share of the settings, with
// a clock of the test and its own journal. It has no goroutine, so only tick
// moves it.
type testLog struct {
	*eventLog
	s       *settings
	clock   *testClock
	journal *lockedBuffer
	folder  string
}

func newTestLog(t testing.TB, s *settings, at time.Time) *testLog {
	clock := &testClock{at: at}
	journal := &lockedBuffer{}
	l := newEventLog(journal)
	l.now = clock.now
	l.every = 0
	t.Cleanup(l.release)
	return &testLog{eventLog: l, s: s, clock: clock, journal: journal, folder: s.folder("logs")}
}

// openTestLog makes settings with extra and opens a log on them.
func openTestLog(t *testing.T, at time.Time, extra func(config)) *testLog {
	t.Helper()
	l := newTestLog(t, testSettings(t, extra), at)
	l.open(l.s)
	return l
}

// release closes the file without a last record, as a process that is killed.
func (l *eventLog) release() {
	l.stopTicking()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop()
	l.state = logClosed
}

// names are the log files of the folder, oldest first, without folders that
// have the name of one.
func (l *testLog) names(t testing.TB) []string {
	t.Helper()
	entries, err := listLogFiles(l.folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.regular {
			names = append(names, e.name)
		}
	}
	return names
}

// fileLines are the lines of one log file. The last one must end the file.
func fileLines(t testing.TB, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(content) == 0 {
		return nil
	}
	if content[len(content)-1] != '\n' {
		t.Fatalf("%s ends in half a line", filepath.Base(path))
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
}

// lines are the lines of all log files, oldest first.
func (l *testLog) lines(t testing.TB) []string {
	t.Helper()
	var lines []string
	for _, name := range l.names(t) {
		lines = append(lines, fileLines(t, filepath.Join(l.folder, name))...)
	}
	return lines
}

// parseRecord reads one line as a record. A line that is no JSON object fails the test.
func parseRecord(t testing.TB, line string) map[string]any {
	t.Helper()
	var r map[string]any
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatalf("not a record: %v\n%.300s", err, line)
	}
	return r
}

// records are the lines of all log files as JSON objects.
func (l *testLog) records(t testing.TB) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range l.lines(t) {
		records = append(records, parseRecord(t, line))
	}
	return records
}

func recordEvents(records []map[string]any) string {
	var names []string
	for _, r := range records {
		names = append(names, r["event"].(string))
	}
	return strings.Join(names, " ")
}

func dataOf(r map[string]any) map[string]any {
	data, _ := r["data"].(map[string]any)
	return data
}

// filler is an event that only these tests write, outside the registry.
var filler = &eventDef{Name: "test.filler", Level: "info", Meaning: "A record of a test", Fields: []fieldDef{field("n", "Its number"), field("text?", "Padding")}}

// putLogFile makes a log file with the time of its first record in its name,
// the given lines, and a size of at least size bytes, as a sparse file.
func putLogFile(t testing.TB, folder string, at time.Time, lines []string, size int64) string {
	t.Helper()
	if err := os.MkdirAll(folder, 0750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, logFileName(at, 1))
	content := ""
	for _, line := range lines {
		content += line + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0640); err != nil {
		t.Fatal(err)
	}
	if size > int64(len(content)) {
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func recordLine(at time.Time, event string) string {
	return fmt.Sprintf(`{"time":%q,"level":"info","event":%q,"message":"m","src":"x.go:1"}`, at.UTC().Format(recordTimeLayout), event)
}

func mustTime(t testing.TB, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func appendTo(t testing.TB, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain: %s", what)
		}
	}
}

// useEvents opens the log of the program on the settings with a clock of the
// test, as a new process, and no goroutine; it closes it at the end of the test.
func useEvents(t *testing.T, s *settings, at time.Time, change func(l *eventLog)) *testClock {
	t.Helper()
	clock := &testClock{at: at}
	events.stopTicking()
	events.mu.Lock()
	now, every, openFile, last := events.now, events.every, events.openFile, events.last
	events.now, events.every, events.last = clock.now, 0, time.Time{}
	if change != nil {
		change(events)
	}
	events.mu.Unlock()
	events.open(s)
	t.Cleanup(func() {
		events.close(serviceStopped, "NightAgent stopped", fields{"mode": "run-now", "reason": "finished", "uptime_s": 0})
		events.mu.Lock()
		events.now, events.every, events.openFile, events.last = now, every, openFile, last
		events.mu.Unlock()
	})
	return clock
}
