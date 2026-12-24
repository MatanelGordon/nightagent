package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

func sourceItemIDs(t *testing.T, value any) []string {
	t.Helper()
	items, ok := value.([]any)
	if !ok {
		t.Fatalf("items = %T %v", value, value)
	}
	ids := make([]string, 0, len(items))
	for _, value := range items {
		item, _ := value.(map[string]any)
		ids = append(ids, fmt.Sprint(item["id"]))
	}
	return ids
}

func TestSourcesAPIReorder(t *testing.T) {
	e := sourcesAPIEngine(t, `sources:
  - id: a
    kind: api-memory
    priority: 80
    endpoint: a.example
  - id: b
    kind: api-memory
    priority: 70
    endpoint: b.example
  - id: c
    kind: api-memory
    priority: 60
    endpoint: c.example
`)
	_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	tag := list["etag"].(string)
	status, _, answer, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/reorder", `{"ids":["c","a","b"]}`, tag)
	if status != http.StatusOK || !slices.Equal(sourceItemIDs(t, answer["items"]), []string{"default", "c", "a", "b"}) {
		t.Fatalf("reorder answered %d: %s", status, raw)
	}
	for _, body := range []string{`{"ids":["a","b"]}`, `{"ids":["a","b","b"]}`, `{"ids":["default","a","b","c"]}`} {
		status, _, invalid, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/reorder", body, answer["etag"].(string))
		if status != http.StatusBadRequest || invalid["code"] != "invalid_order" {
			t.Fatalf("invalid order %s = %d, %v", body, status, invalid)
		}
	}
	status, _, stale, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/reorder", `{"ids":["a","b","c"]}`, tag)
	if status != http.StatusPreconditionFailed || stale["code"] != "revision_changed" {
		t.Fatalf("stale reorder = %d, %v", status, stale)
	}
	reloaded, err := loadSettings(e.s.file)
	must(t, err)
	ids := []string{}
	for _, item := range reloaded.storedSources {
		if item["id"] != defaultSourceID {
			ids = append(ids, fmt.Sprint(item["id"]))
		}
	}
	if !slices.Equal(ids, []string{"a", "b", "c"}) {
		t.Fatalf("stored order = %v, want the order of the list unchanged", ids)
	}
	for id, want := range map[string]int{"c": 100, "a": 99, "b": 98} {
		if config, _ := reloaded.sourceNamed(id); config.Priority != want {
			t.Errorf("%s priority = %d, want %d", id, config.Priority, want)
		}
	}
}

// By-name runs follow the list in the settings, not the display order.
func TestSourcesAPIReorderKeepsRunOrder(t *testing.T) {
	sourceAPITestOpen = func(config sourceConfig) (source, error) {
		memory := newMemorySource(config)
		memory.prompts["1a-work.md"] = []byte("Work of " + config.ID)
		return memory, nil
	}
	t.Cleanup(func() { sourceAPITestOpen = nil })
	names := func(reorder bool) []string {
		e := sourcesAPIEngine(t, `sources:
  - id: beta
    kind: api-memory
    priority: 80
    schedule_by_name: true
    endpoint: beta.example
  - id: alpha
    kind: api-memory
    priority: 70
    schedule_by_name: true
    endpoint: alpha.example
`)
		if reorder {
			_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
			status, _, _, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/reorder", `{"ids":["alpha","beta"]}`, list["etag"].(string))
			if status != http.StatusOK {
				t.Fatalf("reorder answered %d: %s", status, raw)
			}
		}
		var steps []string
		for _, step := range startQueuedNight(t, e).Steps {
			steps = append(steps, step.Name)
		}
		return steps
	}
	before := names(false)
	if after := names(true); len(before) != 2 || !slices.Equal(before, after) {
		t.Fatalf("run order = %v, want %v as before the reorder", after, before)
	}
}

func TestSourcesAPINewSourceLast(t *testing.T) {
	e := sourcesAPIEngine(t, `sources:
  - id: first
    kind: api-memory
    priority: 90
    endpoint: first.example
  - id: second
    kind: api-memory
    priority: 80
    endpoint: second.example
`)
	_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	body := testSourceBody(t, e, `{"id":"last","kind":"api-memory","fields":{"endpoint":"last.example"}}`)
	status, _, _, raw := sourceRequest(t, e, http.MethodPost, "/api/sources", body, list["etag"].(string))
	if status != http.StatusCreated {
		t.Fatalf("create answered %d: %s", status, raw)
	}
	_, _, list, _ = sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	if ids := sourceItemIDs(t, list["items"]); !slices.Equal(ids, []string{"default", "first", "second", "last"}) {
		t.Fatalf("source order = %v", ids)
	}
	for id, want := range map[string]float64{"first": 100, "second": 99, "last": 98} {
		if got := sourceItem(t, list, id)["priority"]; got != want {
			t.Errorf("%s priority = %v, want %.0f", id, got, want)
		}
	}
	content := string(mustRead(t, e.s.file))
	first, second, last := strings.Index(content, "id: first"), strings.Index(content, "id: second"), strings.Index(content, "id: last")
	if first >= second || second >= last {
		t.Fatalf("stored source order:\n%s", content)
	}
}

func TestSourcesAPIReorderLimits(t *testing.T) {
	t.Run("environment lock", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_SOURCE_FIRST_PRIORITY", "90")
		e := sourcesAPIEngine(t, `sources:
  - id: first
    kind: api-memory
    endpoint: first.example
  - id: second
    kind: api-memory
    endpoint: second.example
`)
		_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
		status, _, answer, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/reorder", `{"ids":["second","first"]}`, list["etag"].(string))
		if status != http.StatusConflict || answer["code"] != "order_locked" {
			t.Fatalf("locked reorder = %d, %v", status, answer)
		}
	})

	t.Run("too many", func(t *testing.T) {
		var yaml strings.Builder
		yaml.WriteString("sources:\n")
		ids := make([]string, 0, 101)
		for i := 0; i < 101; i++ {
			id := fmt.Sprintf("s%03d", i)
			ids = append(ids, id)
			fmt.Fprintf(&yaml, "  - id: %s\n    kind: api-memory\n    endpoint: %s.example\n", id, id)
		}
		e := sourcesAPIEngine(t, yaml.String())
		_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
		body, err := json.Marshal(map[string]any{"ids": ids})
		must(t, err)
		status, _, answer, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/reorder", string(body), list["etag"].(string))
		if status != http.StatusBadRequest || answer["code"] != "too_many_sources" {
			t.Fatalf("large reorder = %d, %v", status, answer)
		}
	})
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return b
}
