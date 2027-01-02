package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type removalCrash struct{ step string }

// crashedRemoval removes the source lab and stops the process right after a
// step. It gives the settings file, and the ID of a run that has a step of the
// source and was not over.
func crashedRemoval(t *testing.T, choice, step string) (file, runID string) {
	t.Helper()
	e := sourcesAPIEngine(t, raceSources)
	lab := queuedPrompt(91, "queued.md", "a", "source", "waiting.md", "Queued")
	lab.entry.Source = "lab"
	other := queuedPrompt(92, "other.md", "b", "source", "waiting.md", "Other")
	other.entry.Source = "other"
	withQueue(t, e, lab, other)
	r := labRun(t, e)
	tag := sourcesTag(t, e)
	saved := removalStep
	removalStep = func(at string) {
		if at == step {
			panic(removalCrash{at})
		}
	}
	defer func() { removalStep = saved }()
	func() {
		defer func() {
			if _, crashed := recover().(removalCrash); !crashed {
				t.Fatalf("the removal has no step %q", step)
			}
		}()
		sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody(choice, e.queue.Revision), tag)
	}()
	e.mu.Unlock() // The process is gone, and so are its locks.
	must(t, e.lock.Close())
	return e.s.file, r.ID
}

func notePath(t *testing.T, file string) string {
	t.Helper()
	s, err := loadSettings(file)
	must(t, err)
	return removalPath(s)
}

func restartAt(t *testing.T, file string) *engine {
	t.Helper()
	s, err := loadSettings(file)
	must(t, err)
	return idleEngine(t, s)
}

func runOf(t *testing.T, e *engine, id string) *run {
	t.Helper()
	for _, r := range e.runs {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("run %s is gone", id)
	return nil
}

func queuedNames(t *testing.T, e *engine) map[string]bool {
	t.Helper()
	detached := map[string]bool{}
	for _, entry := range e.queue.Entries {
		detached[entry.Name] = entry.Detached
	}
	return detached
}

func TestSourcesAPIRemovalCrash(t *testing.T) {
	for _, choice := range []string{"keep", "drop"} {
		for _, step := range []string{"intent", "settings", "queue", "run", "clients"} {
			t.Run(choice+" after "+step, func(t *testing.T) {
				file, runID := crashedRemoval(t, choice, step)
				e := restartAt(t, file)
				_, there := e.s.sourceNamed("lab")
				queued, detached := queuedNames(t, e), runOf(t, e, runID).Steps[0].Detached
				if step == "intent" { // Nothing was removed yet.
					if !there || detached || len(queued) != 2 || queued["queued.md"] {
						t.Fatalf("source %t, queue %v, run detached %t", there, queued, detached)
					}
				} else {
					lab, isQueued := queued["queued.md"]
					if there || !detached || isQueued != (choice == "keep") || lab != (choice == "keep") {
						t.Fatalf("source %t, queue %v, run detached %t", there, queued, detached)
					}
					var disk queueDisk
					must(t, json.Unmarshal(mustRead(t, queuePath(e.s)), &disk))
					if len(disk.Entries) != len(queued) {
						t.Errorf("the saved queue has %d prompts, want %d", len(disk.Entries), len(queued))
					}
					if exists(filepath.Join(queueDir(e.s), queuedPrompt(91, "", "", "", "", "").entry.ID)) != (choice == "keep") {
						t.Error("the queued copy does not fit the choice")
					}
				}
				if _, isQueued := queued["other.md"]; !isQueued || queued["other.md"] {
					t.Errorf("the prompt of the other source changed: %v", queued)
				}
				if exists(removalPath(e.s)) {
					t.Error("the note of the removal stayed")
				}
			})
		}
	}
}

// The note must not reach a source that has the ID again.
func TestSourcesAPIRemovalCrashAndAddedAgain(t *testing.T) {
	file, runID := crashedRemoval(t, "drop", "clients")
	note := mustRead(t, notePath(t, file))
	e := restartAt(t, file)
	write(t, e.s.file, raceSources)
	must(t, e.lock.Close())
	s, err := loadSettings(e.s.file)
	must(t, err)
	must(t, os.WriteFile(removalPath(s), note, 0600)) // It could not be deleted.
	e = idleEngine(t, s)
	fresh := queuedPrompt(93, "fresh.md", "c", "source", "waiting.md", "Fresh")
	fresh.entry.Source = "lab"
	withQueue(t, e, fresh)
	r := labRun(t, e)
	must(t, e.lock.Close())
	must(t, os.WriteFile(removalPath(s), note, 0600))
	e = restartAt(t, file)
	if queued := queuedNames(t, e); len(queued) != 2 || queued["fresh.md"] || runOf(t, e, r.ID).Steps[0].Detached || !runOf(t, e, runID).Steps[0].Detached {
		t.Fatalf("the source that was added again lost something: %v", queued)
	}
	if exists(removalPath(e.s)) {
		t.Error("the note stayed")
	}
}

// A note that outlived its removal does not drop what was queued later.
func TestSourcesAPIRemovalNoteIsForOneQueue(t *testing.T) {
	file, _ := crashedRemoval(t, "drop", "clients")
	note := mustRead(t, notePath(t, file))
	e := restartAt(t, file)
	again := queuedPrompt(94, "again.md", "c", "history", "waiting.md", "Again")
	again.entry.Source = "lab"
	withQueue(t, e, again)
	must(t, e.lock.Close())
	must(t, os.WriteFile(removalPath(e.s), note, 0600))
	if _, isQueued := queuedNames(t, restartAt(t, file))["again.md"]; !isQueued {
		t.Fatal("a prompt queued after the removal was dropped")
	}
}

// Without the note nothing says what the user chose, so nothing starts from
// the queue.
func TestSourcesAPIRemovalNoteDamaged(t *testing.T) {
	file, _ := crashedRemoval(t, "drop", "settings")
	write(t, notePath(t, file), "{")
	if e := restartAt(t, file); e.queueFault == nil {
		t.Fatal("the queue is used although the choice is not known")
	}
}

// The note goes with a removal that ended, well or not, and holds no settings.
func TestSourcesAPIRemovalNote(t *testing.T) {
	for _, fails := range []bool{false, true} {
		e, tag := sourceRemovalEngine(t)
		saved, seen, save := removalStep, "", writeQueue
		removalStep = func(at string) {
			if at == "intent" {
				seen = string(mustRead(t, removalPath(e.s)))
			}
		}
		if fails {
			writeQueue = func(*settings, *queueState) error { return os.ErrPermission }
		}
		status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody("keep", e.queue.Revision), tag)
		removalStep, writeQueue = saved, save
		if (status == http.StatusOK) == fails {
			t.Fatalf("removal answered %d: %s", status, raw)
		}
		var note map[string]any
		must(t, json.Unmarshal([]byte(seen), &note))
		if len(note) != 4 || note["source"] != "lab" || note["queued"] != "keep" || exists(removalPath(e.s)) {
			t.Errorf("note = %s, still there %t", seen, exists(removalPath(e.s)))
		}
	}
}
