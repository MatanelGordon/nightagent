package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestEventLogTwoProcesses: a second process without the lock writes to its
// journal only, and a newest file that cannot be opened is left as it is.
func TestEventLogTwoProcesses(t *testing.T) {
	if dir := os.Getenv("NIGHTAGENT_TEST_SECOND"); dir != "" {
		c := defaults()
		c["folders"]["share"] = dir
		s, err := effective(filepath.Join(dir, "nightagent.yaml"), c)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		events.journal = os.Stderr
		err = serve(context.Background(), s, net.Listen)
		fmt.Fprintln(os.Stderr, "serve:", err)
		os.Exit(0)
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	t.Run("a second process", func(t *testing.T) {
		s := testSettings(t, func(c config) { c["server"]["port"] = 29211 })
		lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
		must(t, err)
		defer lock.Close()
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		before := l.lines(t)
		cmd := exec.Command(os.Args[0], "-test.run=^TestEventLogTwoProcesses$")
		cmd.Env = append(os.Environ(), "NIGHTAGENT_TEST_SECOND="+s.path(s.str("folders", "share")))
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		must(t, cmd.Run())
		if !strings.Contains(stderr.String(), "ERROR service.failed") || !strings.Contains(stderr.String(), "already owned") {
			t.Errorf("the journal of the second process:\n%s", stderr.String())
		}
		if names, after := l.names(t), l.lines(t); len(names) != 1 || strings.Join(after, "\n") != strings.Join(before, "\n") {
			t.Errorf("the second process changed the files: %v", names)
		}
	})
	t.Run("a newest file that cannot be opened", func(t *testing.T) {
		for _, c := range []struct {
			name    string
			prepare func(t *testing.T, folder string) string
		}{
			{"a folder", func(t *testing.T, folder string) string {
				path := filepath.Join(folder, logFileName(now.Add(-time.Hour), 1))
				must(t, os.MkdirAll(filepath.Join(path, "inside"), 0750))
				return path
			}},
			{"read-only", func(t *testing.T, folder string) string {
				if os.Geteuid() == 0 {
					t.Skip("root can write a read-only file")
				}
				path := putLogFile(t, folder, now.Add(-time.Hour), []string{recordLine(now.Add(-time.Hour), "run.paused")}, 0)
				must(t, os.Chmod(path, 0440))
				return path
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				s := testSettings(t, nil)
				old := c.prepare(t, s.folder("logs"))
				before, err := os.Lstat(old)
				must(t, err)
				l := newTestLog(t, s, now)
				l.open(s)
				l.emit(runPaused, where{Run: "r"}, "Paused", nil)
				after, err := os.Lstat(old)
				must(t, err)
				if names := l.names(t); names[len(names)-1] != logFileName(now, 1) || after.Size() != before.Size() || after.Mode() != before.Mode() {
					t.Errorf("files: %v", names)
				}
			})
		}
	})
}

// TestEventLogKilled: a process that is killed while it writes leaves only
// lines that can be read, and loses at most the record it was writing.
func TestEventLogKilled(t *testing.T) {
	if folder := os.Getenv("NIGHTAGENT_TEST_KILLED"); folder != "" {
		writeUntilKilled(folder, os.Getenv("NIGHTAGENT_TEST_ROUND"))
		return
	}
	const killAfter = 500
	s := testSettings(t, nil)
	folder := s.folder("logs")
	for round := 1; round <= 5; round++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestEventLogKilled$")
		cmd.Env = append(os.Environ(), "NIGHTAGENT_TEST_KILLED="+folder, "NIGHTAGENT_TEST_ROUND="+strconv.Itoa(round))
		out, err := cmd.StdoutPipe()
		must(t, err)
		must(t, cmd.Start())
		numbers := bufio.NewScanner(out)
		written := 0
		for numbers.Scan() {
			if n, err := strconv.Atoi(numbers.Text()); err == nil {
				written = n
			}
			if written >= killAfter {
				must(t, cmd.Process.Signal(syscall.SIGKILL))
				break
			}
		}
		for numbers.Scan() {
			if n, err := strconv.Atoi(numbers.Text()); err == nil {
				written = n
			}
		}
		cmd.Wait()
		if written < killAfter {
			t.Fatalf("round %d: the writer stopped after %d records", round, written)
		}
		l := newTestLog(t, s, time.Now())
		if previous := l.open(s); previous.Stop != "unclean" {
			t.Errorf("round %d: the last stop was %q", round, previous.Stop)
		}
		found := map[int]bool{}
		for _, r := range l.records(t) {
			if r["run"] == strconv.Itoa(round) {
				found[int(dataOf(r)["n"].(float64))] = true
			}
		}
		for n := 1; n <= written; n++ {
			if !found[n] {
				t.Errorf("round %d: record %d of %d is missing", round, n, written)
				break
			}
		}
		if len(found) > written+1 {
			t.Errorf("round %d: %d records, but only %d were written", round, len(found), written)
		}
		l.release()
	}
}

// writeUntilKilled writes records as fast as it can and prints the number of
// each one that was written.
func writeUntilKilled(folder, round string) {
	c := defaults()
	c["folders"]["logs"] = folder
	s, err := effective(filepath.Join(filepath.Dir(folder), "nightagent.yaml"), c)
	if err != nil {
		fmt.Println(err)
		os.Exit(3)
	}
	l := newEventLog(io.Discard)
	l.open(s)
	out := bufio.NewWriterSize(os.Stdout, 64)
	for n := 1; ; n++ {
		l.emit(filler, where{Run: round}, "A record that is written while the process may be killed", fields{"n": n, "text": strings.Repeat("k", 200)})
		fmt.Fprintln(out, n)
		out.Flush()
	}
}

// TestEventLogConcurrent: many goroutines write while the settings change, and
// every record is one whole line.
func TestEventLogConcurrent(t *testing.T) {
	l := openTestLog(t, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), func(c config) { c["logs"]["file_mb"] = 1 })
	l.now = time.Now
	other := testSettings(t, func(c config) {
		c["logs"]["level"] = "debug"
		c["logs"]["file_mb"] = 2
		c["logs"]["keep_days"] = 3
		c["schedule"]["timezone"] = "UTC"
	})
	const writers, each = 50, 200
	var wg sync.WaitGroup
	done := make(chan struct{})
	go func() {
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			if i%2 == 0 {
				l.configure(other)
			} else {
				l.configure(l.s)
			}
			l.tick(time.Now())
			l.health()
			l.scrubber()
		}
	}()
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for n := 0; n < each; n++ {
				l.emit(filler, where{Run: strconv.Itoa(w)}, "Filler", fields{"n": n, "text": strings.Repeat("c", 200)})
			}
		}(w)
	}
	wg.Wait()
	close(done)
	l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 1})
	seen := map[string]bool{}
	for _, r := range l.records(t) {
		if r["event"] == "test.filler" {
			seen[fmt.Sprint(r["run"], "/", dataOf(r)["n"])] = true
		}
	}
	if len(seen) != writers*each {
		t.Errorf("%d of %d records", len(seen), writers*each)
	}
}
