package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// remoteQueueEngine has a source lab with one waiting prompt.
func remoteQueueEngine(t *testing.T) (*engine, *memorySource) {
	t.Helper()
	e := sourcesAPIEngine(t, raceSources)
	config, _ := e.s.sourceNamed("lab")
	src := newMemorySource(config)
	src.prompts["1a-waiting.md"] = []byte("Waiting")
	installSource(e, src)
	return e, src
}

var queueFromLab = map[string][2]string{
	"import":   {"/api/queue/import", `{"source":"lab"}`},
	"schedule": {"/api/queue", `{"source":"lab","file":"1a-waiting.md","new_chain":true}`},
}

// A prompt that is copied while its source goes away must not enter the queue:
// the removal has not seen it, so it would belong to the next source with the ID.
func TestQueueSourceRemovedWhileCopying(t *testing.T) {
	for name, request := range queueFromLab {
		for _, action := range []string{"removed", "moved", "renamed"} {
			t.Run(name+" "+action, func(t *testing.T) {
				e, _ := remoteQueueEngine(t)
				staged := queueFilesStaged
				t.Cleanup(func() { queueFilesStaged = staged })
				queueFilesStaged = func() {
					method, body := http.MethodPut, `{"id":"lab","kind":"api-memory","name":"Renamed","fields":{"endpoint":"lab.example"}}`
					switch action {
					case "removed":
						method, body = http.MethodDelete, `{}`
					case "moved":
						body = testSourceBody(t, e, strings.Replace(body, "lab.example", "moved.example", 1))
					}
					if status, _, _, raw := sourceRequest(t, e, method, "/api/sources/lab", body, sourcesTag(t, e)); status != http.StatusOK {
						t.Errorf("source change answered %d: %s", status, raw)
					}
				}
				answer := send(e, http.MethodPost, request[0], request[1], nil)
				if action == "renamed" {
					if answer.Code >= 300 || len(e.queue.Entries) != 1 {
						t.Fatalf("answered %d with %d queued: %s", answer.Code, len(e.queue.Entries), answer.Body.String())
					}
					return
				}
				if answer.Code != http.StatusConflict || !strings.Contains(answer.Body.String(), "source_gone") || len(e.queue.Entries) != 0 {
					t.Fatalf("answered %d with %d queued: %s", answer.Code, len(e.queue.Entries), answer.Body.String())
				}
			})
		}
	}
}

func TestPrepareQueuePostRejectsDisabledDefaultSource(t *testing.T) {
	for _, endpoint := range []struct {
		name, path, body string
	}{
		{"queue", "/api/queue", `{"source":"","file":"waiting.md","new_chain":true}`},
		{"run", "/api/runs", `{"source":"","file":"waiting.md"}`},
		{"import", "/api/queue/import", `{}`},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			e := sourcesAPIEngine(t, "sources:\n  - id: default\n    enabled: false\n")
			write(t, filepath.Join(e.s.folder("inbox"), "waiting.md"), "Waiting")
			answer := send(e, http.MethodPost, endpoint.path, endpoint.body, nil)
			if answer.Code != http.StatusConflict || !strings.Contains(answer.Body.String(), `"code":"source_gone"`) || len(e.queue.Entries) != 0 || len(e.runs) != 0 {
				t.Fatalf("answered %d with %d queued and %d runs: %s", answer.Code, len(e.queue.Entries), len(e.runs), answer.Body.String())
			}
		})
	}
}

// An import that waits for a source holds no engine lock and ends with its request.
func TestQueueImportEndsWithItsRequest(t *testing.T) {
	e, src := remoteQueueEngine(t)
	reached := make(chan struct{}, 1)
	src.slow, src.reached = make(chan struct{}), reached
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- send(e, http.MethodPost, queueFromLab["import"][0], queueFromLab["import"][1], func(r *http.Request) { *r = *r.WithContext(ctx) })
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("the import did not read the source")
	}
	if !e.mu.TryLock() {
		t.Fatal("the import holds the engine lock while it reads the source")
	}
	e.mu.Unlock()
	cancel()
	select {
	case answer := <-done:
		if answer.Code != http.StatusServiceUnavailable || len(e.queue.Entries) != 0 {
			t.Fatalf("ended import answered %d with %d queued: %s", answer.Code, len(e.queue.Entries), answer.Body.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the import went on after its request had ended")
	}
}

func TestQueueLoadsEarlierFile(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	withQueue(t, e, queuedPrompt(1, "old.md", "a", "upload", "", "Old"), queuedPrompt(2, "kept.md", "b", "upload", "", "Kept"))
	raw := string(mustRead(t, queuePath(e.s)))
	if strings.Contains(raw, "detached") {
		t.Fatalf("a queue without detached prompts names them:\n%s", raw)
	}
	must(t, e.loadQueue()) // the file as every earlier version wrote it
	if len(e.queue.Entries) != 2 || e.queue.Entries[0].Detached {
		t.Fatalf("loaded queue = %+v", e.queue)
	}
	next := cloneQueue(e.queue)
	next.Entries[1].Detached = true
	must(t, writeQueue(e.s, next))
	must(t, e.loadQueue())
	// The mark belongs to the entry: another change of the queue keeps it.
	_, err := e.queueDrop([]string{e.queue.Entries[0].ID})
	must(t, err)
	var disk queueDisk
	must(t, json.Unmarshal(mustRead(t, queuePath(e.s)), &disk))
	if len(disk.Entries) != 1 || !disk.Entries[0].Detached {
		t.Fatalf("saved queue = %+v", disk.Entries)
	}
}

// A step that lost its source stays without it when it is scheduled again.
func TestQueueHistoryKeepsDetached(t *testing.T) {
	for name, body := range map[string]string{
		"one step":      `{"history":{"run":"RUN","step":"running.md"},"new_chain":true}`,
		"several steps": `{"history_steps":{"run":"RUN","steps":["running.md"]},"new_chain":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := remoteQueueEngine(t)
			r := labRun(t, e)
			if status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, sourcesTag(t, e)); status != http.StatusOK {
				t.Fatalf("removal answered %d: %s", status, raw)
			}
			e.mu.Lock()
			r.Steps[0].Status, r.Finished = "succeeded", time.Now()
			e.mu.Unlock()
			answer := send(e, http.MethodPost, "/api/queue", strings.Replace(body, "RUN", r.ID, 1), nil)
			if answer.Code != http.StatusCreated {
				t.Fatalf("schedule answered %d: %s", answer.Code, answer.Body.String())
			}
			if len(e.queue.Entries) != 1 || !e.queue.Entries[0].Detached {
				t.Fatalf("queued again = %+v", e.queue.Entries)
			}
		})
	}
}

// A step of a run that had finished before its source was removed is not marked.
// Scheduled again, it must not belong to the next source with the ID.
func TestQueueHistoryOfRemovedSource(t *testing.T) {
	remove := func(t *testing.T, e *engine) {
		if status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, sourcesTag(t, e)); status != http.StatusOK {
			t.Errorf("removal answered %d: %s", status, raw)
		}
	}
	for _, c := range []struct {
		name     string
		prepare  func(*testing.T, *engine)
		detached bool
	}{
		{"removed before", remove, true},
		{"removed while copying", func(t *testing.T, e *engine) {
			staged := queueFilesStaged
			t.Cleanup(func() { queueFilesStaged = staged })
			queueFilesStaged = func() { remove(t, e) }
		}, true},
		{"switched off", func(t *testing.T, e *engine) {
			body := `{"id":"lab","kind":"api-memory","enabled":false,"fields":{"endpoint":"lab.example"}}`
			if status, _, _, raw := sourceRequest(t, e, http.MethodPut, "/api/sources/lab", body, sourcesTag(t, e)); status != http.StatusOK {
				t.Fatalf("switch answered %d: %s", status, raw)
			}
		}, false},
		{"still there", func(*testing.T, *engine) {}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, _ := remoteQueueEngine(t)
			r := labRun(t, e)
			e.mu.Lock()
			r.Steps[0].Status, r.Finished = "succeeded", time.Now()
			e.mu.Unlock()
			c.prepare(t, e)
			answer := send(e, http.MethodPost, "/api/queue", `{"history":{"run":"`+r.ID+`","step":"running.md"},"new_chain":true}`, nil)
			if answer.Code != http.StatusCreated || len(e.queue.Entries) != 1 {
				t.Fatalf("schedule answered %d: %s", answer.Code, answer.Body.String())
			}
			if e.queue.Entries[0].Detached != c.detached || strings.Contains(answer.Body.String(), `"detached":true`) != c.detached {
				t.Fatalf("detached = %v, want %v: %s", e.queue.Entries[0].Detached, c.detached, answer.Body.String())
			}
		})
	}
}
