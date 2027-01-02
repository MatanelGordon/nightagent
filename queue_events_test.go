package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var _ = registerEventLines(
	"queue.added info entry file chain after? after_steps? from source? join requires_success project_use? project?",
	"queue.changed info entry file bytes was? after_steps? requires_success? project_use? project?",
	"queue.removed info entry file spliced",
	"queue.imported info why entries chains left?",
	"queue.held warn entry file behind",
	"queue.save_failed error file action",
	"queue.state_failed error file",
)

func init() {
	for _, name := range []string{"queue.added", "queue.changed", "queue.removed", "queue.imported", "queue.held", "queue.save_failed", "queue.state_failed"} {
		newerThanNight[name] = true
	}
}

func queueEventEngine(t *testing.T) (*engine, *settings) {
	t.Helper()
	s := quietSettings(t, nil)
	return idleEngine(t, s), s
}

var _ = addEventCases(
	eventCase{event: "queue.added", cause: func(t *testing.T, got *capturedEvents) {
		e, _ := queueEventEngine(t)
		withQueue(t, e, queuedPrompt(101, "added.md", "a", "upload", "", "Added"))
	}},
	eventCase{event: "queue.changed", cause: func(t *testing.T, got *capturedEvents) {
		e, s := queueEventEngine(t)
		item := queuedPrompt(102, "changed.md", "a", "upload", "", "Before")
		withQueue(t, e, item)
		staged, err := queueStage(s, []byte("After"))
		must(t, err)
		next := cloneQueueForTest(e.queue)
		next.Entries[0].Bytes = 5
		next.Entries[0].Digest = digest([]byte("After"))
		must(t, e.queueReplace(next, item.entry.ID, staged))
	}},
	eventCase{event: "queue.removed", cause: func(t *testing.T, got *capturedEvents) {
		e, _ := queueEventEngine(t)
		item := queuedPrompt(103, "removed.md", "a", "upload", "", "Removed")
		withQueue(t, e, item)
		folders, err := e.queueDrop([]string{item.entry.ID})
		must(t, err)
		for _, folder := range folders {
			must(t, os.RemoveAll(folder))
		}
	}},
	eventCase{event: "queue.held", cause: func(t *testing.T, got *capturedEvents) {
		e, _ := queueEventEngine(t)
		empty := queuedPrompt(104, "empty.md", "a", "upload", "", "")
		withQueue(t, e, empty, queuedPrompt(105, "behind.md", "a", "upload", "", "Behind", empty.entry.ID), queuedPrompt(106, "free.md", "b", "upload", "", "Free"))
		r := startQueuedNight(t, e)
		held := got.named("queue.held")
		if len(r.Steps) != 1 || len(held) != 1 || !is(held[0], "entry", empty.entry.ID) || !is(held[0], "file", "empty.md") || !is(held[0], "behind", 1) || len(e.queue.Entries) != 2 {
			t.Fatalf("held: %+v, the run took %d prompts, the chain keeps %d", held, len(r.Steps), len(e.queue.Entries))
		}
	}},
	eventCase{event: "queue.imported", cause: func(t *testing.T, got *capturedEvents) {
		e, s := queueEventEngine(t)
		scheduleFile(t, s, "1a-imported.md", "Imported")
		_, _, err := e.queueImport(t.Context(), "", "import", false, time.Now())
		must(t, err)
	}},
	eventCase{event: "queue.save_failed", cause: func(t *testing.T, got *capturedEvents) {
		e, s := queueEventEngine(t)
		item := queuedPrompt(104, "failed.md", "a", "upload", "", "Failed")
		staged, err := queueStage(s, item.raw)
		must(t, err)
		next, err := queueWith(e.queue, item.entry)
		must(t, err)
		save := writeQueue
		t.Cleanup(func() { writeQueue = save })
		writeQueue = func(*settings, *queueState) error { return errors.New("full") }
		if err := e.queueCommit(next, map[string]string{item.entry.ID: staged}); err == nil {
			t.Fatal("save succeeded")
		}
	}},
	eventCase{event: "queue.state_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		write(t, filepath.Join(queueDir(s), "queue.json"), "bad")
		e := idleEngine(t, s)
		if e.queueFault == nil {
			t.Fatal("bad state did not fault")
		}
	}},
)

func TestQueueEvents(t *testing.T) {
	e, _ := queueEventEngine(t)
	got := captureEvents(t)
	first := queuedPrompt(110, "first.md", "a", "upload", "", "First")
	second := queuedPrompt(111, "second.md", "a", "source", "2a-second.md", "Second", first.entry.ID)
	withQueue(t, e, first, second)
	added := got.named("queue.added")
	if len(added) != 2 || !lacks(added[1], "source") || !is(added[1], "after", []string{"1a"}) {
		t.Fatalf("added events: %+v", added)
	}
}
