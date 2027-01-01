package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fanHarness writes the last line of its prompt to out when it starts and ends.
func fanHarness(t *testing.T, pause string) (command []string, out string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "harness")
	out = filepath.Join(dir, "out.txt")
	must(t, os.WriteFile(script, []byte("#!/bin/sh\nname=$(printf '%s' \"$1\" | tail -n 1)\necho \"start $name\" >> '"+out+"'\nsleep "+pause+"\necho \"end $name\" >> '"+out+"'\necho Done\n"), 0700))
	return []string{script, "{prompt}"}, out
}

// fanStarts reads what fanHarness wrote: how often each prompt started, and the
// most that were at work at once.
func fanStarts(t *testing.T, out string) (starts map[string]int, most int) {
	t.Helper()
	raw, err := os.ReadFile(out)
	must(t, err)
	starts = map[string]int{}
	working := 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if name, started := strings.CutPrefix(line, "start "); started {
			starts[name]++
			working++
			most = max(most, working)
		} else if strings.HasPrefix(line, "end ") {
			working--
		}
	}
	return starts, most
}

// TestFanOutRace: eight followers of one step with real workers and three
// lanes. Each runs once, never more than three at once, and the join comes last.
func TestFanOutRace(t *testing.T) {
	command, out := fanHarness(t, "0.05")
	s := quietSettings(t, func(c config) {
		c["harness"]["command"] = command
		c["chains"]["max_parallel_chains"] = 3
		c["folders"]["schedule_by_name"] = false
	})
	e := engineFor(t, s)
	t.Cleanup(e.close)
	items := []queuedTestPrompt{queuedPrompt(1, "root.md", "a", "upload", "", "root")}
	var ids []string
	for n := range 8 {
		child := queuedPrompt(n+2, fmt.Sprintf("child-%d.md", n), string(rune('a'+n)), "upload", "", fmt.Sprintf("child-%d", n), fanID("1"))
		items, ids = append(items, child), append(ids, child.entry.ID)
	}
	items = append(items, queuedPrompt(10, "join.md", "a", "upload", "", "join", ids...))
	e.mu.Lock()
	withQueue(t, e, items...)
	e.mu.Unlock()
	id := startTest(t, e)
	stop, polled := make(chan struct{}), make(chan struct{})
	go func() { // the page asks all the time
		defer close(polled)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				send(e, "GET", "/api/runs/"+id, "", nil)
				send(e, "GET", "/api/queue", "", nil)
			}
		}
	}()
	r := finish(t, e, id, ended)
	close(stop)
	<-polled
	starts, most := fanStarts(t, out)
	if len(starts) != 10 || most < 2 || most > 3 {
		t.Fatalf("%d prompts ran, %d at once: %v", len(starts), most, starts)
	}
	for _, p := range r.Steps {
		if p.Status != "done" || p.Attempts != 1 {
			t.Errorf("%s is %s after %d attempts", p.Name, p.Status, p.Attempts)
		}
	}
	for name, n := range starts {
		if n != 1 {
			t.Errorf("%s started %d times", name, n)
		}
	}
	raw, err := os.ReadFile(out)
	must(t, err)
	if !strings.HasSuffix(string(raw), "start join\nend join\n") {
		t.Errorf("the join did not come last:\n%s", raw)
	}
}
