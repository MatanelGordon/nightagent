package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sourceRemovalEngine(t *testing.T) (*engine, string) {
	t.Helper()
	e := sourcesAPIEngine(t, `sources:
  - id: lab
    kind: api-memory
    endpoint: lab.example
`)
	item := queuedPrompt(91, "queued.md", "a", "source", "waiting.md", "Queued")
	item.entry.Source = "lab"
	withQueue(t, e, item)
	_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	return e, list["etag"].(string)
}

func removalBody(choice, revision string) string {
	return `{"queued":"` + choice + `","queue_revision":"` + revision + `"}`
}

func TestSourcesAPIRemovalRequiresQueueChoice(t *testing.T) {
	e, tag := sourceRemovalEngine(t)
	status, _, answer, _ := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, tag)
	if status != http.StatusConflict || answer["code"] != "queued_prompts" {
		t.Fatalf("removal without queue choice = %d, %v", status, answer)
	}

	e, tag = sourceRemovalEngine(t)
	body := `{"queued":"keep","queue_revision":"stale"}`
	status, _, answer, _ = sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", body, tag)
	if status != http.StatusPreconditionFailed || answer["code"] != "queue_changed" {
		t.Fatalf("removal with stale queue = %d, %v", status, answer)
	}
}

func TestSourcesAPIRemovalKeepDetaches(t *testing.T) {
	e, tag := sourceRemovalEngine(t)
	r, err := e.createRun(time.Now(), []prompt{{Name: "running.md", Chain: "a", Source: "lab", Raw: []byte("Running")}}, nil, nil, "manual")
	must(t, err)
	revision := e.queue.Revision
	status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody("keep", revision), tag)
	if status != http.StatusOK {
		t.Fatalf("keep answered %d: %s", status, raw)
	}
	if len(e.queue.Entries) != 1 || !e.queueEntryDetached(e.queue.Entries[0].ID) || !r.Steps[0].Detached {
		t.Fatalf("keep did not detach queue and run: %+v / %+v", e.queue.Entries, r.Steps)
	}
	var disk queueDisk
	must(t, json.Unmarshal(mustRead(t, queuePath(e.s)), &disk))
	if len(disk.Entries) != 1 || !disk.Entries[0].Detached {
		t.Fatalf("saved queue entry was not detached: %+v", disk.Entries)
	}
	list := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")
	entry := list["entries"].([]any)[0].(map[string]any)
	if entry["detached"] != true {
		t.Fatalf("queue API entry detached = %#v", entry["detached"])
	}
	queueDetachedRestore(e.s, nil)
	must(t, e.loadQueue())
	if !e.queueEntryDetached(e.queue.Entries[0].ID) {
		t.Fatal("detached queue entry did not survive reload")
	}
	var saved run
	must(t, json.Unmarshal(mustRead(t, e.statePath(r.ID)), &saved))
	if !saved.Steps[0].Detached {
		t.Fatal("detached run step was not persisted")
	}
	queued, err := e.queuePrompts()
	must(t, err)
	copy, err := e.writeRun("detached-copy", time.Now(), queued, nil, nil, "manual")
	must(t, err)
	if len(copy.Steps) != 1 || !copy.Steps[0].Detached {
		t.Fatalf("queued detached step = %+v", copy.Steps)
	}
	config := sourceConfig{ID: "lab", Kind: "memory", Enabled: true, Fields: map[string]any{"outputs": "out"}}
	installSource(e, newMemorySource(config))
	e.queuePublish(copy.Steps[0])
	if copy.Steps[0].Publish != nil {
		t.Fatalf("detached step was queued to a reused source: %+v", copy.Steps[0].Publish)
	}
}

func TestSourcesAPIRemovalDropAndReload(t *testing.T) {
	e, tag := sourceRemovalEngine(t)
	r, err := e.createRun(time.Now(), []prompt{{Name: "running.md", Chain: "a", Source: "lab", Raw: []byte("Running")}}, nil, nil, "manual")
	must(t, err)
	src := newMemorySource(sourceConfig{ID: "lab", Kind: "memory", Enabled: true, Timeout: 30 * time.Second})
	src.prompts["waiting.md"] = []byte("Waiting")
	installSource(e, src)
	id := e.queue.Entries[0].ID
	status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody("drop", e.queue.Revision), tag)
	if status != http.StatusOK {
		t.Fatalf("drop answered %d: %s", status, raw)
	}
	if len(e.queue.Entries) != 0 || !src.HasFiles("waiting.md") && string(src.prompts["waiting.md"]) != "Waiting" {
		t.Fatalf("drop changed queue or waiting original: %+v / %q", e.queue.Entries, src.prompts["waiting.md"])
	}
	if exists(filepath.Join(queueDir(e.s), id)) {
		t.Fatal("drop left the queued prompt copy")
	}
	if !r.Steps[0].Detached {
		t.Fatal("drop did not detach an unfinished run")
	}
	reloaded, err := loadSettings(e.s.file)
	must(t, err)
	if _, ok := reloaded.sourceNamed("lab"); ok {
		t.Fatalf("removed source returned after reload: %+v", reloaded.storedSources)
	}
}

func TestSourcesAPIRemovalSaveFailureIsAtomic(t *testing.T) {
	e, tag := sourceRemovalEngine(t)
	beforeFile := mustRead(t, e.s.file)
	beforeClient := e.currentSources().byID["lab"]
	beforeRevision := e.queue.Revision
	save := writeQueue
	writeQueue = func(*settings, *queueState) error { return errors.New("disk full") }
	t.Cleanup(func() { writeQueue = save })
	status, _, _, _ := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody("keep", beforeRevision), tag)
	if status != http.StatusInternalServerError {
		t.Fatalf("failed removal answered %d", status)
	}
	afterFile, err := os.ReadFile(e.s.file)
	must(t, err)
	if string(afterFile) != string(beforeFile) || e.queue.Revision != beforeRevision || len(e.queue.Entries) != 1 || e.queueEntryDetached(e.queue.Entries[0].ID) || e.currentSources().byID["lab"] != beforeClient {
		t.Fatalf("failed removal changed source or queue state")
	}
}
