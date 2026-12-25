package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func importedMarker(s *settings) string { return filepath.Join(queueDir(s), "imported") }

func TestQueueImport(t *testing.T) {
	t.Run("non-default source", func(t *testing.T) {
		s := quietSettings(t, nil)
		config := sourceConfig{ID: "remote", Kind: "memory", Name: "Remote", Enabled: true, Timeout: 30 * time.Second, Fields: map[string]any{}}
		src := newMemorySource(config)
		src.prompts["1a-first.md"] = []byte("First")
		src.prompts["2a-second.md"] = []byte("Second")
		src.files["2a-second.md"] = map[string][]byte{"data.txt": []byte("data")}
		e := withSources(t, s, src)
		answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":"remote"}`), http.StatusOK, "")
		entries, _ := answer["entries"].([]any)
		if len(entries) != 2 || len(e.queue.Entries) != 2 {
			t.Fatalf("remote import = %v, queue %+v", answer, e.queue.Entries)
		}
		for _, entry := range e.queue.Entries {
			if entry.Source != "remote" || entry.File == "" {
				t.Fatalf("remote queue entry = %+v", entry)
			}
		}
		if e.queue.Entries[1].Files == nil || string(src.prompts["1a-first.md"]) != "First" || string(src.prompts["2a-second.md"]) != "Second" {
			t.Fatalf("remote import lost files or waiting originals: %+v", e.queue.Entries)
		}
	})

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
		added, _, err := e.queueImport(t.Context(), "", "upgrade", "upgrade", time.Now())
		must(t, err)
		if len(added) != 1 {
			t.Fatalf("first import: %+v", added)
		}
		added, _, err = e.queueImport(t.Context(), "", "upgrade", "upgrade", time.Now())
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
		added, _, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
		must(t, err)
		if len(added) != 0 || len(e.queue.Entries) != 1 {
			t.Fatalf("same digest imported: %+v %+v", added, e.queue.Entries)
		}
		scheduleFile(t, s, "1a-held.md", "Changed")
		added, _, err = e.queueImport(t.Context(), "", "import", "api", time.Now())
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
		added, _, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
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
		added, _, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
		must(t, err)
		if len(added) != 1 || added[0].Name != "1a-plan-2.md" || added[0].File != "1a-plan.md" {
			t.Fatalf("import kept a queued name in another case: %+v", added)
		}
	})

	t.Run("upgrade over the limit", func(t *testing.T) {
		if defaultQueueMaxEntries != 1000 {
			t.Fatalf("the product queue limit is %d", defaultQueueMaxEntries)
		}
		previous := queueMaxEntries
		queueMaxEntries = 20
		t.Cleanup(func() { queueMaxEntries = previous })
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		_, err := e.createRun(time.Now().Add(-time.Hour), []prompt{{Name: "old.md", Chain: "a", Raw: []byte("Old")}}, nil, nil, "manual")
		must(t, err)
		e.close()
		for n := 1; n <= queueMaxEntries+1; n++ {
			scheduleFile(t, s, fmt.Sprintf("%04da-step.md", n), fmt.Sprintf("Step %d", n))
		}
		must(t, os.Remove(importedMarker(s)))
		got := captureEvents(t)
		e, err = newEngine(s)
		must(t, err)
		t.Cleanup(e.close)
		if len(e.queue.Entries) != 0 || e.queueFault != nil {
			t.Fatalf("an import past the limit added %d entries (fault %v)", len(e.queue.Entries), e.queueFault)
		}
		imports := got.named("queue.imported")
		if len(imports) != 1 || !is(imports[0], "entries", 0) {
			t.Fatalf("import events: %+v", imports)
		}
		if left, _ := imports[0].Data["left"].([]string); len(left) != maxImportedLeft {
			t.Fatalf("left: %+v", imports[0])
		}
		if _, err := os.Stat(importedMarker(s)); err != nil {
			t.Fatalf("marker after an import past the limit: %v", err)
		}
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		if err != nil || len(r.Steps) != queueMaxEntries+1 {
			t.Fatalf("scheduling by name did not take the files the import left: %v", err)
		}
	})

	t.Run("api over the limit", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-first.md", "First")
		scheduleFile(t, s, "2a-second.md", "Second")
		e := idleEngine(t, s)
		q := &queueState{Revision: newQueueRevision(), Chains: []string{"q"}}
		for n := 1; n < queueMaxEntries; n++ {
			var after []string
			if n > 1 {
				after = []string{q.Entries[n-2].ID}
			}
			q.Entries = append(q.Entries, queueTestEntry(n, fmt.Sprintf("%04d.md", n), "q", after...))
		}
		e.queue = q
		answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":""}`), http.StatusConflict, "queue_full")
		if len(e.queue.Entries) != queueMaxEntries-1 || e.queue.Revision != q.Revision {
			t.Fatalf("a refused import changed the queue: %d entries, %v", len(e.queue.Entries), answer)
		}
		if staged, _ := filepath.Glob(filepath.Join(queueDir(s), ".staging-*")); len(staged) > 0 {
			t.Fatalf("a refused import left %v", staged)
		}
	})

	t.Run("name too long for the queue", func(t *testing.T) {
		s := quietSettings(t, nil)
		long := "1a-" + strings.Repeat("x", 200) + ".md"
		scheduleFile(t, s, long, "Long")
		scheduleFile(t, s, "1b-short.md", "Short")
		e := idleEngine(t, s)
		added, left, err := e.queueImport(t.Context(), "", "upgrade", "upgrade", time.Now())
		if err != nil || len(added) != 1 || added[0].File != "1b-short.md" || !slices.Equal(left, []string{long}) {
			t.Fatalf("upgrade: added=%+v left=%v err=%v", added, left, err)
		}
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":""}`), http.StatusUnprocessableEntity, "invalid_prompt")
	})

	t.Run("reads like scheduling a file", func(t *testing.T) {
		t.Run("over 8 MiB", func(t *testing.T) {
			s := quietSettings(t, nil)
			scheduleFile(t, s, "1a-huge.md", strings.Repeat("x", maxRequestBytes+1))
			scheduleFile(t, s, "1b-small.md", "Small")
			e := idleEngine(t, s)
			answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":""}`), http.StatusUnprocessableEntity, "invalid_prompt")
			fields, _ := answer["fields"].(map[string]any)
			if len(e.queue.Entries) != 0 || !strings.Contains(fmt.Sprint(fields["1a-huge.md"]), "8 MiB") {
				t.Fatalf("an import with a file over 8 MiB: %v, queue %+v", answer, e.queue.Entries)
			}
			added, left, err := e.queueImport(t.Context(), "", "upgrade", "upgrade", time.Now())
			if err != nil || len(added) != 1 || added[0].File != "1b-small.md" || !slices.Equal(left, []string{"1a-huge.md"}) {
				t.Fatalf("upgrade: added=%+v left=%v err=%v", added, left, err)
			}
		})

		t.Run("saved while it is read", func(t *testing.T) {
			s := quietSettings(t, nil)
			path := filepath.Join(s.folder("inbox"), "1a-edited.md")
			scheduleFile(t, s, "1a-edited.md", "First version, the whole of it\n")
			e := idleEngine(t, s)
			read := readWaitingFile
			t.Cleanup(func() { readWaitingFile = read })
			// An editor writes the same file in place while the first half is read.
			readWaitingFile = func(r io.Reader) ([]byte, error) {
				first := make([]byte, 14)
				if _, err := io.ReadFull(r, first); err != nil {
					return nil, err
				}
				must(t, os.WriteFile(path, []byte("Second version, saved over the first one meanwhile\n"), 0600))
				rest, err := io.ReadAll(r)
				return append(first, rest...), err
			}
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":""}`), http.StatusUnprocessableEntity, "invalid_prompt")
			if len(e.queue.Entries) != 0 {
				t.Fatalf("a torn read was imported: %+v", e.queue.Entries)
			}
			readWaitingFile = read
			added, _, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
			if err != nil || len(added) != 1 || added[0].Digest != digest([]byte("Second version, saved over the first one meanwhile\n")) {
				t.Fatalf("the import after the save: added=%+v err=%v", added, err)
			}
		})
	})

	t.Run("invalid api is atomic", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-good.md", "Good")
		scheduleFile(t, s, "2a-bad.md", "---\ninvalid: true\n---\nBad")
		e := idleEngine(t, s)
		added, left, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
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
				added, _, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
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
