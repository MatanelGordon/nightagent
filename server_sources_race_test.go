package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// These tests change the queue, a run or the settings while a source change is
// prepared (its clients open outside e.mu) and while it is saved.

const raceSources = `budget:
  max_retries: 3
sources:
  - id: lab
    kind: api-memory
    endpoint: lab.example
  - id: other
    kind: api-memory
    endpoint: other.example
`

// duringPreparation calls act once, when the change opens its first client.
func duringPreparation(t *testing.T, act func()) {
	t.Helper()
	called := false
	sourceAPITestOpen = func(config sourceConfig) (source, error) {
		if !called {
			called = true
			act()
		}
		return newMemorySource(config), nil
	}
	t.Cleanup(func() {
		sourceAPITestOpen = nil
		if !called {
			t.Error("the change opened no client")
		}
	})
}

// whileSaving makes act run while the settings file is written: at once when
// the engine lock is free, else as soon as the change gives it back. The
// function it returns waits for act.
func whileSaving(t *testing.T, e *engine, act func()) func() {
	t.Helper()
	save, done, called := writeSourceSettings, make(chan struct{}), false
	writeSourceSettings = func(path string, stored config, items []map[string]any) error {
		if !called {
			called = true
			if e.mu.TryLock() {
				e.mu.Unlock()
				act()
				close(done)
			} else {
				go func() {
					defer close(done)
					act()
				}()
			}
		}
		return save(path, stored, items)
	}
	t.Cleanup(func() { writeSourceSettings = save })
	return func() {
		t.Helper()
		if !called {
			t.Fatal("the change saved nothing")
		}
		<-done
	}
}

// requestTo sends a request to a handler that was made before the change began, as
// the service makes its handler once at the start.
func requestTo(server http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	answer := httptest.NewRecorder()
	server.ServeHTTP(answer, req)
	return answer
}

func uploadPrompt(t *testing.T, server http.Handler) {
	t.Helper()
	answer := requestTo(server, http.MethodPost, "/api/queue", `{"name":"late.md","content":"Late","new_chain":true}`)
	if answer.Code != http.StatusCreated {
		t.Errorf("upload answered %d: %s", answer.Code, answer.Body.String())
	}
}

func saveRetries(t *testing.T, server http.Handler) {
	t.Helper()
	answer := requestTo(server, http.MethodPut, "/api/settings", `{"budget":{"max_retries":7}}`)
	if answer.Code != http.StatusOK {
		t.Errorf("settings answered %d: %s", answer.Code, answer.Body.String())
	}
}

func sourcesTag(t *testing.T, e *engine) string {
	t.Helper()
	_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	return list["etag"].(string)
}

func queueNamesOnDisk(t *testing.T, e *engine) string {
	t.Helper()
	var disk queueDisk
	must(t, json.Unmarshal(mustRead(t, queuePath(e.s)), &disk))
	var names []string
	for _, entry := range disk.Entries {
		names = append(names, entry.Name)
	}
	return strings.Join(names, " ")
}

func labRun(t *testing.T, e *engine) *run {
	t.Helper()
	r, err := e.createRun(time.Now(), []prompt{{Name: "running.md", Chain: "a", Source: "lab", Raw: []byte("Running")}}, nil, nil, "manual")
	must(t, err)
	return r
}

func TestSourcesAPIRemovalKeepsConcurrentChanges(t *testing.T) {
	check := func(t *testing.T, e *engine, r *run, status int, raw string) {
		t.Helper()
		if status != http.StatusOK {
			t.Fatalf("removal answered %d: %s", status, raw)
		}
		if len(e.queue.Entries) != 1 || e.queue.Entries[0].Name != "late.md" || queueNamesOnDisk(t, e) != "late.md" {
			t.Errorf("the queue lost a prompt: %+v in memory, %q on disk", e.queue.Entries, queueNamesOnDisk(t, e))
		}
		var saved run
		must(t, json.Unmarshal(mustRead(t, e.statePath(r.ID)), &saved))
		if saved.Steps[0].Status != "running" || !saved.Steps[0].Detached || r.Steps[0].Status != "running" || !r.Steps[0].Detached {
			t.Errorf("the run lost a change: %s, detached %v on disk; %s, detached %v in memory", saved.Steps[0].Status, saved.Steps[0].Detached, r.Steps[0].Status, r.Steps[0].Detached)
		}
	}
	change := func(t *testing.T, e *engine, r *run) func() {
		server := e.handler()
		return func() {
			uploadPrompt(t, server)
			e.mu.Lock()
			defer e.mu.Unlock()
			r.Steps[0].Status = "running"
			if err := e.persist(r); err != nil {
				t.Error(err)
			}
		}
	}
	t.Run("while it is prepared", func(t *testing.T) {
		e := sourcesAPIEngine(t, raceSources)
		r := labRun(t, e)
		tag := sourcesTag(t, e)
		duringPreparation(t, change(t, e, r))
		status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, tag)
		check(t, e, r, status, raw)
	})
	t.Run("while it is saved", func(t *testing.T) {
		e := sourcesAPIEngine(t, raceSources)
		r := labRun(t, e)
		tag := sourcesTag(t, e)
		wait := whileSaving(t, e, change(t, e, r))
		status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, tag)
		wait()
		check(t, e, r, status, raw)
	})
}

func TestSourcesAPIRemovalChecksTheQueueAgain(t *testing.T) {
	addLab := func(t *testing.T, e *engine) {
		item := queuedPrompt(91, "queued.md", "a", "source", "waiting.md", "Queued")
		item.entry.Source = "lab"
		e.mu.Lock()
		defer e.mu.Unlock()
		withQueue(t, e, item)
	}
	for _, c := range []struct {
		name, code string
		status     int
		before     bool // a prompt of the source is queued before the request
	}{
		{"a first prompt of the source is queued meanwhile", "queued_prompts", http.StatusConflict, false},
		{"the queue of the choice changes meanwhile", "queue_changed", http.StatusPreconditionFailed, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := sourcesAPIEngine(t, raceSources)
			body, during := `{}`, func() { addLab(t, e) }
			if c.before {
				addLab(t, e)
				body, during = removalBody("drop", e.queue.Revision), func() { uploadPrompt(t, e.handler()) }
			}
			tag, file := sourcesTag(t, e), string(mustRead(t, e.s.file))
			duringPreparation(t, during)
			status, _, answer, _ := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", body, tag)
			if status != c.status || answer["code"] != c.code {
				t.Errorf("removal = %d, %v, want %d %s", status, answer, c.status, c.code)
			}
			if _, ok := e.s.sourceNamed("lab"); !ok || string(mustRead(t, e.s.file)) != file {
				t.Error("the refused removal changed the sources")
			}
			if _, ok := queueFind(e.queue, queuedPrompt(91, "", "", "", "", "").entry.ID); !ok {
				t.Error("the refused removal changed the queue")
			}
		})
	}
}

// The last step, opening the clients of the new settings, fails after every
// file was written.
func TestSourcesAPIRemovalUndoesEveryFile(t *testing.T) {
	for _, choice := range []string{"keep", "drop"} {
		t.Run(choice, func(t *testing.T) {
			e := sourcesAPIEngine(t, raceSources)
			item := queuedPrompt(91, "queued.md", "a", "source", "waiting.md", "Queued")
			item.entry.Source = "lab"
			withQueue(t, e, item)
			r := labRun(t, e)
			tag, queue := sourcesTag(t, e), e.queue
			files := map[string]string{}
			for _, path := range []string{e.s.file, queuePath(e.s), e.statePath(r.ID)} {
				files[path] = string(mustRead(t, path))
			}
			opened := 0
			sourceAPITestOpen = func(config sourceConfig) (source, error) {
				if opened++; opened > 1 {
					return nil, errors.New("open failed")
				}
				return newMemorySource(config), nil
			}
			t.Cleanup(func() { sourceAPITestOpen = nil })
			status, _, _, _ := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody(choice, queue.Revision), tag)
			if status != http.StatusInternalServerError || opened != 2 {
				t.Fatalf("removal answered %d after %d opens", status, opened)
			}
			for path, before := range files {
				if after := string(mustRead(t, path)); after != before {
					t.Errorf("%s changed:\n%s", path, after)
				}
			}
			if e.queue.Revision != queue.Revision || e.queueEntryDetached(item.entry.ID) || r.Steps[0].Detached || e.queueFault != nil {
				t.Errorf("the failed removal changed the queue or the run: %+v, detached %v, fault %v", e.queue, r.Steps[0].Detached, e.queueFault)
			}
			if _, ok := e.sourceNamed("lab"); !ok || !queueCopyMatches(queueDir(e.s)+"/"+item.entry.ID, item.entry) {
				t.Error("the failed removal lost the source or the queued copy")
			}
		})
	}
}

func TestSourcesAPIChangeKeepsConcurrentSettings(t *testing.T) {
	rename := `{"id":"lab","kind":"api-memory","name":"Renamed","fields":{"endpoint":"lab.example"}}`
	wantBoth := func(t *testing.T, e *engine, name string) {
		t.Helper()
		reloaded, err := loadSettings(e.s.file)
		must(t, err)
		for where, s := range map[string]*settings{"active": e.s, "pending": e.pending, "file": reloaded} {
			lab, _ := s.sourceNamed("lab")
			if lab.Name != name || s.integer("budget", "max_retries") != 7 {
				t.Errorf("%s: name %q and max_retries %d, want %q and 7", where, lab.Name, s.integer("budget", "max_retries"), name)
			}
		}
	}
	t.Run("settings are saved while the change is saved", func(t *testing.T) {
		e := sourcesAPIEngine(t, raceSources)
		tag := sourcesTag(t, e)
		server := e.handler()
		wait := whileSaving(t, e, func() { saveRetries(t, server) })
		status, _, _, raw := sourceRequest(t, e, http.MethodPut, "/api/sources/lab", rename, tag)
		wait()
		if status != http.StatusOK {
			t.Fatalf("change answered %d: %s", status, raw)
		}
		wantBoth(t, e, "Renamed")
	})
	t.Run("settings are saved while the change is prepared", func(t *testing.T) {
		e := sourcesAPIEngine(t, raceSources)
		tag := sourcesTag(t, e)
		duringPreparation(t, func() { saveRetries(t, e.handler()) })
		status, _, answer, _ := sourceRequest(t, e, http.MethodPut, "/api/sources/lab", rename, tag)
		if status != http.StatusPreconditionFailed || answer["code"] != "revision_changed" {
			t.Fatalf("change = %d, %v", status, answer)
		}
		wantBoth(t, e, "lab")
	})
	t.Run("another source change is saved while the change is prepared", func(t *testing.T) {
		e := sourcesAPIEngine(t, raceSources)
		tag := sourcesTag(t, e)
		saveRetries(t, e.handler())
		duringPreparation(t, func() {
			other := make(chan int, 1)
			go func() {
				other <- send(e, http.MethodPut, "/api/sources/lab", rename, func(r *http.Request) { r.Header.Set("If-Match", tag) }).Code
			}()
			select {
			case code := <-other:
				if code != http.StatusOK {
					t.Errorf("the other change answered %d", code)
				}
			case <-time.After(5 * time.Second):
				t.Error("a source change waits for the preparation of another")
			}
		})
		status, _, answer, _ := sourceRequest(t, e, http.MethodPut, "/api/sources/lab", strings.Replace(rename, "Renamed", "Late", 1), tag)
		if status != http.StatusPreconditionFailed || answer["code"] != "revision_changed" {
			t.Fatalf("late change = %d, %v", status, answer)
		}
		wantBoth(t, e, "Renamed")
	})
}

// Saving other settings opens the sources again. When that fails, the settings
// in the file are still the ones in use.
func TestSettingsUndoneWhenSourcesDoNotOpen(t *testing.T) {
	e := sourcesAPIEngine(t, raceSources)
	file, active, pending := string(mustRead(t, e.s.file)), e.s, e.pending
	sourceAPITestOpen = func(sourceConfig) (source, error) { return nil, errors.New("open failed") }
	t.Cleanup(func() { sourceAPITestOpen = nil })
	answer := requestTo(e.handler(), http.MethodPut, "/api/settings", `{"budget":{"max_retries":7}}`)
	if answer.Code != http.StatusInternalServerError || !strings.Contains(answer.Body.String(), "open failed") {
		t.Fatalf("settings answered %d: %s", answer.Code, answer.Body.String())
	}
	if after := string(mustRead(t, e.s.file)); after != file || e.s != active || e.pending != pending {
		t.Fatalf("the failed save changed the settings:\n%s", after)
	}
}
