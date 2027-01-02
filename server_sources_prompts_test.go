package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type promptFilesFaultSource struct {
	source
	removeErr error
	moveErr   error
}

func (s promptFilesFaultSource) RemoveFiles(ctx context.Context, name, path string) error {
	if s.removeErr != nil {
		return s.removeErr
	}
	return s.source.RemoveFiles(ctx, name, path)
}

func (s promptFilesFaultSource) MoveFiles(ctx context.Context, from, to string) error {
	if s.moveErr != nil {
		return s.moveErr
	}
	return s.source.MoveFiles(ctx, from, to)
}

type listedMemorySource struct {
	*memorySource
	countMu sync.Mutex
	lists   int
}

func (m *listedMemorySource) List(ctx context.Context) ([]sourceEntry, error) {
	m.countMu.Lock()
	m.lists++
	m.countMu.Unlock()
	return m.memorySource.List(ctx)
}

func (m *listedMemorySource) listCount() int {
	m.countMu.Lock()
	defer m.countMu.Unlock()
	return m.lists
}

func installSource(e *engine, src source) {
	current := e.currentSources()
	next := &sourceSet{list: append([]source(nil), current.list...), byID: map[string]source{}}
	for id, item := range current.byID {
		next.byID[id] = item
	}
	for i, item := range next.list {
		if item.Config().ID == src.Config().ID {
			next.list[i] = src
		}
	}
	next.byID[src.Config().ID] = src
	e.sources.Store(next)
}

func sourcePromptList(t *testing.T, e *engine, target string) ([]map[string]any, string) {
	t.Helper()
	response := send(e, http.MethodGet, target, "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("%s answered %d: %s", target, response.Code, response.Body.String())
	}
	var items []map[string]any
	must(t, json.Unmarshal(response.Body.Bytes(), &items))
	return items, response.Body.String()
}

func promptNamed(items []map[string]any, name string) map[string]any {
	for _, item := range items {
		if item["name"] == name {
			return item
		}
	}
	return nil
}

func TestSourcesAPIPrompts(t *testing.T) {
	e := sourcesAPIEngine(t, `sources:
  - id: remote
    kind: api-memory
    endpoint: remote.example
    refresh_interval: 1h
`)
	config, _ := e.s.sourceNamed("remote")
	memory := &listedMemorySource{memorySource: newMemorySource(config)}
	memory.prompts["1a-one.md"] = []byte("One")
	memory.prompts["2a-two.md"] = []byte("Two")
	memory.held["1a-one.md"] = true
	memory.files["2a-two.md"] = map[string][]byte{"notes/input.txt": []byte("input")}
	installSource(e, memory)

	items, raw := sourcePromptList(t, e, "/api/sources/remote/prompts")
	if one, two := promptNamed(items, "1a-one.md"), promptNamed(items, "2a-two.md"); one["held"] != true || two["has_files"] != true || memory.listCount() != 1 {
		t.Fatalf("prompt list or metadata = %s, lists %d", raw, memory.listCount())
	}
	memory.mu.Lock()
	memory.prompts["3a-external.md"] = []byte("External")
	memory.mu.Unlock()
	items, _ = sourcePromptList(t, e, "/api/sources/remote/prompts")
	if promptNamed(items, "3a-external.md") != nil || memory.listCount() != 1 {
		t.Fatalf("a cached listing was refreshed: %v, lists %d", items, memory.listCount())
	}

	get := send(e, http.MethodGet, "/api/sources/remote/prompts/1a-one.md", "", nil)
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), `"content":"One"`) {
		t.Fatalf("read answered %d: %s", get.Code, get.Body.String())
	}
	put := func(name, body string) *httptest.ResponseRecorder {
		return send(e, http.MethodPut, "/api/sources/remote/prompts/"+name, body, nil)
	}
	if response := put("1a-one.md", `{"content":"Edited","original":"1a-one.md"}`); response.Code != http.StatusOK {
		t.Fatalf("edit answered %d: %s", response.Code, response.Body.String())
	}
	if response := put("4a-new.md", `{"content":"New","original":""}`); response.Code != http.StatusOK {
		t.Fatalf("create answered %d: %s", response.Code, response.Body.String())
	}
	if response := put("2b-renamed.md", `{"content":"Renamed","original":"2a-two.md"}`); response.Code != http.StatusOK {
		t.Fatalf("rename answered %d: %s", response.Code, response.Body.String())
	}
	if memoryFileText(memory.memorySource, "2b-renamed.md", "notes/input.txt") != "input" {
		t.Fatal("rename did not carry the prompt files")
	}
	deleted := send(e, http.MethodDelete, "/api/sources/remote/prompts/2b-renamed.md", `{}`, nil)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete answered %d: %s", deleted.Code, deleted.Body.String())
	}
	items, _ = sourcePromptList(t, e, "/api/sources/remote/prompts")
	if promptNamed(items, "3a-external.md") == nil || promptNamed(items, "4a-new.md") == nil || promptNamed(items, "2b-renamed.md") != nil || memory.listCount() < 2 {
		t.Fatalf("mutations did not invalidate the listing: %v, lists %d", items, memory.listCount())
	}
	if response := send(e, http.MethodPost, "/api/sources/remote/prompts/reorder", `{"first":"1a-one.md","second":"3a-external.md"}`, nil); response.Code != http.StatusConflict {
		t.Fatalf("remote reorder answered %d: %s", response.Code, response.Body.String())
	}

	write(t, filepath.Join(e.s.folder("inbox"), "1a-default.md"), "Default")
	defaultList := send(e, http.MethodGet, "/api/prompts", "", nil)
	throughSource := send(e, http.MethodGet, "/api/sources/default/prompts", "", nil)
	if defaultList.Code != http.StatusOK || throughSource.Code != http.StatusOK || defaultList.Body.String() != throughSource.Body.String() {
		t.Fatalf("default prompt routes differ: %d %s / %d %s", defaultList.Code, defaultList.Body.String(), throughSource.Code, throughSource.Body.String())
	}

	memory.config.ReadOnly = true
	if response := put("5a-refused.md", `{"content":"No","original":""}`); response.Code != http.StatusConflict {
		t.Fatalf("read-only save answered %d: %s", response.Code, response.Body.String())
	}
}

func TestSourcesAPIInvalidPromptKeepsBucket(t *testing.T) {
	fake, e, _ := renameBucket(t)
	before := fake.all("team/inbox/")
	const body = `{"original":"1a-old.md","content":"---\ntimeout: abc\n---\nWork"}`
	response := send(e, http.MethodPut, "/api/sources/bucket/prompts/1b-new.md", body, nil)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rename answered %d: %s", response.Code, response.Body.String())
	}
	if after := fake.all("team/inbox/"); !same(before, after) {
		t.Errorf("bucket changed: %q, wanted %q", after, before)
	}
}

func TestSourcesAPIInvalidPromptKeepsFolder(t *testing.T) {
	e, folder := renameFolder(t)
	const body = `{"original":"1a-old.md","content":"---\nmax_retries: -5\n---\nWork"}`
	response := send(e, http.MethodPut, "/api/sources/bucket/prompts/1b-new.md", body, nil)
	if response.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rename answered %d: %s", response.Code, response.Body.String())
	}
	if got := string(mustRead(t, filepath.Join(folder.inbox, "1a-old.md"))); got != "Old text" {
		t.Errorf("prompt changed: %q", got)
	}
	if got := string(mustRead(t, filepath.Join(folder.inbox, "1a-old.files", "a.txt"))); got != "a" {
		t.Errorf("prompt attachment changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(folder.inbox, "1b-new.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("rename changed the folder: %v", err)
	}
}

func TestSourcesAPIPromptFilesFailureKeepsPrompt(t *testing.T) {
	for _, action := range []string{"delete", "rename"} {
		t.Run(action, func(t *testing.T) {
			e := sourcesAPIEngine(t, `sources:
  - id: remote
    kind: api-memory
    endpoint: remote.example
`)
			config, _ := e.s.sourceNamed("remote")
			memory := newMemorySource(config)
			memory.prompts["1a-original.md"] = []byte("Original")
			memory.files["1a-original.md"] = map[string][]byte{"data.txt": []byte("data")}
			fault := errors.New("files failed")
			wrapped := promptFilesFaultSource{source: memory}
			method, target, body := http.MethodDelete, "/api/sources/remote/prompts/1a-original.md", `{}`
			wrapped.removeErr = fault
			if action == "rename" {
				method, target, body = http.MethodPut, "/api/sources/remote/prompts/1a-renamed.md", `{"original":"1a-original.md","content":"Renamed"}`
				wrapped.removeErr, wrapped.moveErr = nil, fault
			}
			installSource(e, wrapped)
			response := send(e, method, target, body, nil)
			if response.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s answered %d: %s", action, response.Code, response.Body.String())
			}
			if string(memory.prompts["1a-original.md"]) != "Original" || memory.prompts["1a-renamed.md"] != nil {
				t.Fatalf("%s lost or duplicated the prompt: %v", action, memory.prompts)
			}
		})
	}
}

// renameFaultSource fails to remove the original of a rename, and ends the
// request at that moment, as a timeout does.
type renameFaultSource struct {
	*memorySource
	cancel  context.CancelFunc
	removes bool // the original is gone all the same, as when an answer is lost
}

func (s renameFaultSource) Remove(ctx context.Context, name string) error {
	if name != "1a-original.md" {
		return s.memorySource.Remove(ctx, name)
	}
	if s.removes {
		if err := s.memorySource.Remove(ctx, name); err != nil {
			return err
		}
	}
	s.cancel()
	return context.DeadlineExceeded
}

func TestSourcesAPIPromptRenameTimeout(t *testing.T) {
	for _, removes := range []bool{false, true} {
		t.Run(fmt.Sprintf("original removed %v", removes), func(t *testing.T) {
			e, memory := remoteQueueEngine(t)
			memory.prompts = map[string][]byte{"1a-original.md": []byte("Original")}
			memory.files["1a-original.md"] = map[string][]byte{"data.txt": []byte("data")}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			installSource(e, renameFaultSource{memorySource: memory, cancel: cancel, removes: removes})
			response := send(e, http.MethodPut, "/api/sources/lab/prompts/1a-renamed.md", `{"original":"1a-original.md","content":"Renamed"}`, func(r *http.Request) { *r = *r.WithContext(ctx) })
			want, code := "1a-original.md", http.StatusServiceUnavailable
			if removes {
				want, code = "1a-renamed.md", http.StatusOK
			}
			if response.Code != code || len(memory.prompts) != 1 || memory.prompts[want] == nil || string(memory.files[want]["data.txt"]) != "data" {
				t.Fatalf("rename answered %d and left %v with files %v, want only %s", response.Code, memory.prompts, memory.files, want)
			}
		})
	}
}

func TestSourcesAPIPromptFilesShared(t *testing.T) {
	root := t.TempDir()
	team := filepath.Join(root, "team", "inbox")
	must(t, os.MkdirAll(team, 0750))
	write(t, filepath.Join(team, "report.md"), "Report")
	write(t, filepath.Join(team, "report.txt"), "Notes")
	files := filepath.Join(team, "report.files")
	must(t, os.Mkdir(files, 0750))
	write(t, filepath.Join(files, "data.txt"), "data")
	settingsFile := filepath.Join(root, "nightagent.yaml")
	write(t, settingsFile, "sources:\n  - id: team\n    kind: folder\n    path: team\n")
	s, err := loadSettings(settingsFile)
	must(t, err)
	must(t, s.dirs())
	e := idleEngine(t, s)

	response := send(e, http.MethodPut, "/api/sources/team/prompts/notes.txt", `{"original":"report.txt","content":"Notes"}`, nil)
	if response.Code != http.StatusOK || !exists(filepath.Join(team, "notes.txt")) || exists(filepath.Join(team, "report.txt")) {
		t.Fatalf("shared rename answered %d: %s", response.Code, response.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(files, "data.txt")); err != nil || string(got) != "data" || exists(filepath.Join(team, "notes.files")) {
		t.Fatalf("shared rename moved the folder: %q, %v", got, err)
	}
	response = send(e, http.MethodDelete, "/api/sources/team/prompts/notes.txt", `{}`, nil)
	if response.Code != http.StatusOK || exists(filepath.Join(team, "notes.txt")) {
		t.Fatalf("shared delete answered %d: %s", response.Code, response.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(files, "data.txt")); err != nil || string(got) != "data" {
		t.Fatalf("shared delete removed the folder: %q, %v", got, err)
	}
}
