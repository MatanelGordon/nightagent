package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func importedMarker(s *settings) string { return filepath.Join(queueDir(s), "imported") }

func TestQueueImport(t *testing.T) {
	t.Run("fresh install", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "1a-wait.md", "Wait")
		must(t, os.Remove(importedMarker(s)))
		e, err := newEngine(s)
		must(t, err)
		t.Cleanup(e.close)
		if len(e.queue.Entries) != 0 {
			t.Fatalf("fresh install imported: %+v", e.queue.Entries)
		}
		if _, err := os.Stat(importedMarker(s)); err != nil {
			t.Fatalf("fresh marker: %v", err)
		}
	})

	t.Run("once", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		_, err := e.createRun(time.Now().Add(-time.Hour), []prompt{{Name: "old.md", Chain: "a", Raw: []byte("Old")}}, nil, nil, "manual")
		must(t, err)
		e.close()
		scheduleFile(t, s, "1a-good.md", "Good")
		scheduleFile(t, s, "1b-bad.md", "---\nunknown: true\n---\nBad")
		must(t, os.Remove(importedMarker(s)))
		got := captureEvents(t)
		e, err = newEngine(s)
		must(t, err)
		if len(e.queue.Entries) != 1 || e.queue.Entries[0].From != "upgrade" || e.queue.Entries[0].File != "1a-good.md" {
			t.Fatalf("upgrade import: %+v", e.queue.Entries)
		}
		imports := got.named("queue.imported")
		if len(imports) != 1 || !is(imports[0], "why", "upgrade") || !is(imports[0], "entries", 1) {
			t.Fatalf("import events: %+v", imports)
		}
		left, _ := imports[0].Data["left"].([]string)
		if !slices.Contains(left, "1b-bad.md") {
			t.Fatalf("left: %+v", imports[0])
		}
		e.close()
		e, err = newEngine(s)
		must(t, err)
		t.Cleanup(e.close)
		if len(e.queue.Entries) != 1 {
			t.Fatalf("second start duplicated import: %+v", e.queue.Entries)
		}
	})

	t.Run("marker crash", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-once.md", "Once")
		e := idleEngine(t, s)
		added, _, err := e.queueImport("", "upgrade", "upgrade", time.Now())
		must(t, err)
		if len(added) != 1 {
			t.Fatalf("first import: %+v", added)
		}
		added, _, err = e.queueImport("", "upgrade", "upgrade", time.Now())
		must(t, err)
		if len(added) != 0 || len(e.queue.Entries) != 1 {
			t.Fatalf("repeat import: added=%+v queue=%+v", added, e.queue.Entries)
		}
	})

	t.Run("holds", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-held.md", "Held")
		e := idleEngine(t, s)
		withQueue(t, e, queuedPrompt(20, "held.md", "a", "source", "1a-held.md", "Held"))
		added, _, err := e.queueImport("", "import", "api", time.Now())
		must(t, err)
		if len(added) != 0 || len(e.queue.Entries) != 1 {
			t.Fatalf("same digest imported: %+v %+v", added, e.queue.Entries)
		}
		scheduleFile(t, s, "1a-held.md", "Changed")
		added, _, err = e.queueImport("", "import", "api", time.Now())
		must(t, err)
		if len(added) != 1 || len(e.queue.Entries) != 2 || added[0].Name == e.queue.Entries[0].Name {
			t.Fatalf("changed copy: added=%+v queue=%+v", added, e.queue.Entries)
		}
	})

	t.Run("chains", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-import.md", "A")
		scheduleFile(t, s, "1-default.md", "Default")
		e := idleEngine(t, s)
		withQueue(t, e, queuedPrompt(30, "existing.md", "a", "upload", "", "Existing"))
		added, _, err := e.queueImport("", "import", "api", time.Now())
		must(t, err)
		if len(added) != 2 || added[0].Chain != "b" || added[1].Chain != "c" {
			t.Fatalf("import chains: %+v", added)
		}
	})

	t.Run("names in another case", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-plan.md", "Plan")
		e := idleEngine(t, s)
		withQueue(t, e, queuedPrompt(31, "1A-PLAN.md", "a", "upload", "", "Uploaded"))
		added, _, err := e.queueImport("", "import", "api", time.Now())
		must(t, err)
		if len(added) != 1 || added[0].Name != "1a-plan-2.md" || added[0].File != "1a-plan.md" {
			t.Fatalf("import kept a queued name in another case: %+v", added)
		}
	})

	t.Run("invalid api is atomic", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-good.md", "Good")
		scheduleFile(t, s, "2a-bad.md", "---\ninvalid: true\n---\nBad")
		e := idleEngine(t, s)
		added, left, err := e.queueImport("", "import", "api", time.Now())
		var issue *scheduleError
		if len(added) != 0 || len(left) != 2 || !errors.As(err, &issue) || issue.Code != "invalid_prompt" || len(e.queue.Entries) != 0 {
			t.Fatalf("invalid import: added=%+v left=%v err=%v queue=%+v", added, left, err, e.queue.Entries)
		}
	})

	t.Run("race", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-race.md", "Race")
		e := idleEngine(t, s)
		start := make(chan struct{})
		results := make(chan int, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				added, _, err := e.queueImport("", "import", "api", time.Now())
				if err != nil {
					results <- -1
					return
				}
				results <- len(added)
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		total := 0
		for count := range results {
			if count < 0 {
				t.Fatal("concurrent import failed")
			}
			total += count
		}
		if total != 1 || len(e.queue.Entries) != 1 {
			t.Fatalf("race added %d, queue %+v", total, e.queue.Entries)
		}
	})
}
