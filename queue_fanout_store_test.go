package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fanPrompts are a diamond behind root.md, as prompts that can be queued.
func fanPrompts() []queuedTestPrompt {
	return []queuedTestPrompt{
		queuedPrompt(1, "root.md", "a", "upload", "", "Root"),
		queuedPrompt(2, "left.md", "a", "upload", "", "Left", fanID("1")),
		queuedPrompt(3, "right.md", "b", "upload", "", "Right", fanID("1")),
		queuedPrompt(4, "join.md", "a", "upload", "", "Join", fanID("2"), fanID("3")),
	}
}

// TestQueueFanOutOldRule: the release before refuses every split as a whole,
// and reads the queue again once the split is gone.
func TestQueueFanOutOldRule(t *testing.T) {
	for name, lines := range map[string][]string{
		"two children":     {"1 a", "2 a 1", "3 b 1"},
		"a diamond":        {"1 a", "2 a 1", "3 b 1", "4 a 2 3"},
		"three children":   {"1 a", "2 a 1", "3 b 1", "4 c 1"},
		"behind a join":    {"1 a", "2 b", "3 a 1 2", "4 a 3", "5 c 3"},
		"a step and after": {"1 a", "2 a 1", "3 a 1 2"},
	} {
		t.Run(name, func(t *testing.T) {
			q := fanQueue(lines...)
			must(t, queueCheck(q))
			if err := oldQueueLinks(q); err == nil || !strings.Contains(err.Error(), "both follow") {
				t.Fatalf("the release before says %v", err)
			}
			for fanSplits(q) {
				q = queueWithout(q, q.Entries[len(q.Entries)-1].ID)
			}
			if err := oldQueueLinks(q); err != nil {
				t.Fatalf("without the split the release before refuses %s: %v", fanText(q), err)
			}
		})
	}
}

// TestQueueFanOutOldRuleRuns: two prompts behind the same step of a run are no
// split inside the file, so the release before reads it and runs them.
func TestQueueFanOutOldRuleRuns(t *testing.T) {
	q := fanQueue("1 a", "2 b", "3 a 1")
	q.Entries[0].AfterSteps, q.Entries[1].AfterSteps = []stepRef{{"run", "x.md"}}, []stepRef{{"run", "x.md"}}
	must(t, queueCheck(q))
	if err := oldQueueLinks(q); err != nil {
		t.Fatalf("the release before refuses two prompts behind a step of a run: %v", err)
	}
}

// TestQueueFanOutOldRelease: a start of the release before with a split in the
// file. It says what is wrong, starts nothing and leaves the file as it is.
func TestQueueFanOutOldRelease(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["folders"]["schedule_by_name"] = false
		c["schedule"]["days"], c["schedule"]["start"], c["schedule"]["stop_after"] = everyDay, "00:00", ""
	})
	e, err := newEngine(s)
	must(t, err)
	e.mu.Lock()
	withQueue(t, e, fanPrompts()...)
	e.mu.Unlock()
	e.close()
	before, err := os.ReadFile(queuePath(s))
	must(t, err)

	checkLoadedQueue = oldQueueLinks
	t.Cleanup(func() { checkLoadedQueue = queueCheck })
	got := captureEvents(t)
	old, err := newEngine(s)
	must(t, err)
	chainTick(old, saturday(s, "01:00:00"))
	old.mu.Lock()
	_, startErr := old.trigger("manual", saturday(s, "01:00:00"))
	fault, runs := old.queueFault, len(old.runs)
	old.mu.Unlock()
	if fault == nil || !strings.Contains(fault.Error(), "both follow") || startErr == nil || runs != 0 {
		t.Fatalf("fault %v, start %v, %d runs", fault, startErr, runs)
	}
	queueWant(t, queueCall(t, old, http.MethodPost, "/api/queue", queueUpload("new.md", "New", `"new_chain":true`)), http.StatusServiceUnavailable, "")
	if failed := got.named("queue.state_failed"); len(failed) != 1 {
		t.Fatalf("queue.state_failed: %+v", failed)
	}
	old.close()
	after, err := os.ReadFile(queuePath(s))
	must(t, err)
	if string(after) != string(before) {
		t.Fatalf("the file changed:\n%s", after)
	}

	checkLoadedQueue = queueCheck
	again := idleEngine(t, s)
	for _, item := range fanPrompts() {
		raw, err := os.ReadFile(filepath.Join(queueDir(s), item.entry.ID, "prompt.md"))
		if err != nil || string(raw) != string(item.raw) {
			t.Fatalf("%s: %q, %v", item.entry.Name, raw, err)
		}
	}
	if chain := chainNames(again); chain != "[1a root.md 2a left.md 2b right.md 3a join.md]" {
		t.Fatalf("back in this release: %s", chain)
	}
}

// TestQueueStoreFanOut: a split is written as version 2 and read again, and a
// file with a circle through a split is refused and stays as it is.
func TestQueueStoreFanOut(t *testing.T) {
	s := quietSettings(t, nil)
	e, err := newEngine(s)
	must(t, err)
	e.mu.Lock()
	withQueue(t, e, fanPrompts()...)
	e.mu.Unlock()
	e.close()
	if version := readQueueFile(t, s)["version"]; version != float64(2) {
		t.Fatalf("version %v", version)
	}
	raw, err := os.ReadFile(queuePath(s))
	must(t, err)
	e, err = newEngine(s)
	must(t, err)
	chain := chainNames(e)
	e.close()
	if chain != "[1a root.md 2a left.md 2b right.md 3a join.md]" {
		t.Fatalf("after a restart: %s", chain)
	}

	circle := strings.Replace(string(raw), `"name": "root.md",`, `"name": "root.md", "after": ["`+fanID("4")+`"],`, 1)
	must(t, os.WriteFile(queuePath(s), []byte(circle), 0600))
	e = idleEngine(t, s)
	e.mu.Lock()
	fault := e.queueFault
	e.mu.Unlock()
	left, err := os.ReadFile(queuePath(s))
	must(t, err)
	if fault == nil || !strings.Contains(fault.Error(), "cycle") || string(left) != circle {
		t.Fatalf("a file with a circle: %v", fault)
	}
}
