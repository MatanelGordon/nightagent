package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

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
