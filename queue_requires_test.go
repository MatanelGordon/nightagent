package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// queuePutTagged sends a PUT for an entry of the chain, with If-Match when tag is set.
func queuePutTagged(t *testing.T, e *engine, id, tag, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPut, "/api/queue/"+id, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if tag != "" {
		request.Header.Set("If-Match", tag)
	}
	response := httptest.NewRecorder()
	e.handler().ServeHTTP(response, request)
	return response
}

// requiresOf reads requires_success of an entry as GET /api/queue shows it.
func requiresOf(t *testing.T, e *engine, id string) any {
	t.Helper()
	for _, item := range queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["entries"].([]any) {
		if entry := item.(map[string]any); entry["id"] == id {
			return entry["requires_success"]
		}
	}
	t.Fatalf("entry %s is not in the chain", id)
	return nil
}

func TestQueueRequireAdd(t *testing.T) {
	for _, tc := range []struct {
		name, content, tail string
		want                bool
	}{
		{"default", "Work", `"new_chain":true`, false},
		{"request", "Work", `"new_chain":true,"requires_success":true`, true},
		{"front matter", "---\nrequires_success: true\n---\nWork", `"new_chain":true`, true},
		{"request over front matter", "---\nrequires_success: true\n---\nWork", `"new_chain":true,"requires_success":false`, false},
		{"dry run", "Work", `"new_chain":true,"requires_success":true,"dry_run":true`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := idleEngine(t, quietSettings(t, nil))
			response, answer := queuePost(t, e, queueUpload("one.md", tc.content, tc.tail))
			entry, _ := answer["entry"].(map[string]any)
			if response.Code >= 300 || entry["requires_success"] != tc.want {
				t.Fatalf("answered %d with requires_success %v, want %t: %s", response.Code, entry["requires_success"], tc.want, response.Body)
			}
		})
	}
	t.Run("history_steps", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"history_steps":{"run":"r","steps":["one.md"]},"new_chain":true,"requires_success":true}`), http.StatusBadRequest, "invalid_request")
		if answer["error"] != "requires_success applies to one prompt." {
			t.Fatalf("message: %v", answer)
		}
	})
}

func TestQueueRequire(t *testing.T) {
	got := captureEvents(t)
	e := idleEngine(t, quietSettings(t, nil))
	parent, parentBody := queuePost(t, e, queueUpload("parent.md", "Parent", `"new_chain":true`))
	parentID := queuePostedID(t, parent, parentBody)
	child, childBody := queuePost(t, e, queueUpload("child.md", "Child", `"after":["`+parentID+`"]`))
	childID, tag := queuePostedID(t, child, childBody), child.Header().Get("ETag")
	if added := got.named("queue.added"); len(added) != 2 || !is(added[1], "requires_success", false) {
		t.Fatalf("queue.added: %+v", added)
	}

	response := queuePutTagged(t, e, childID, tag, `{"requires_success":true}`)
	entry := queueWant(t, response, http.StatusOK, "")
	next := response.Header().Get("ETag")
	if entry["id"] != childID || entry["requires_success"] != true || next == "" || next == tag {
		t.Fatalf("the switch answered %v with ETag %q after %q", entry, next, tag)
	}
	if requiresOf(t, e, childID) != true || requiresOf(t, e, parentID) != false {
		t.Fatal("the switch did not change only its prompt")
	}
	if changed := got.named("queue.changed"); len(changed) != 1 || !is(changed[0], "requires_success", true) || !is(changed[0], "file", "child.md") {
		t.Fatalf("queue.changed: %+v", changed)
	}

	queueWant(t, queuePutTagged(t, e, childID, tag, `{"requires_success":false}`), http.StatusPreconditionFailed, "queue_changed")
	if requiresOf(t, e, childID) != true {
		t.Fatal("a stale switch changed the prompt")
	}
	queueWant(t, queuePutTagged(t, e, "0123456789abcdef", next, `{"requires_success":false}`), http.StatusNotFound, "not_found")
	for _, body := range []string{`{"requires_success":false,"name":"other.md"}`, `{"requires_success":false,"content":"Other"}`, `{"requires_success":false,"after_steps":[]}`, `{}`} {
		answer := queueWant(t, queuePutTagged(t, e, childID, next, body), http.StatusBadRequest, "invalid_request")
		if answer["error"] != "Send content, name, or both, or after_steps by itself, or requires_success by itself." {
			t.Fatalf("%s answered %v", body, answer)
		}
	}
	queueWant(t, queuePutTagged(t, e, childID, "", `{"requires_success":false}`), http.StatusOK, "")
	if requiresOf(t, e, childID) != false {
		t.Fatal("the switch did not turn off")
	}

	// The text of a prompt sets the field again only when it states the key.
	queueWant(t, queuePutTagged(t, e, childID, "", `{"content":"---\nrequires_success: true\n---\nChild"}`), http.StatusOK, "")
	if requiresOf(t, e, childID) != true {
		t.Fatal("a text that states the key did not set the field")
	}
	queueWant(t, queuePutTagged(t, e, childID, "", `{"content":"Child again"}`), http.StatusOK, "")
	queueWant(t, queuePutTagged(t, e, childID, "", `{"name":"renamed.md"}`), http.StatusOK, "")
	if requiresOf(t, e, childID) != true {
		t.Fatal("a text without the key, or a new name, changed the field")
	}
}

// TestQueueStoreVersions: a queue file from before requires_success keeps the
// old rule for its prompts and is written once in the new version.
func TestQueueStoreVersions(t *testing.T) {
	write := func(t *testing.T, version int, change func(entry map[string]any)) (*settings, string) {
		t.Helper()
		s := quietSettings(t, nil)
		e, err := newEngine(s)
		must(t, err)
		response, answer := queuePost(t, e, queueUpload("one.md", "One", `"new_chain":true`))
		id := queuePostedID(t, response, answer)
		e.close()
		raw, err := os.ReadFile(queuePath(s))
		must(t, err)
		var disk map[string]any
		must(t, json.Unmarshal(raw, &disk))
		disk["version"] = version
		for _, entry := range disk["entries"].([]any) {
			change(entry.(map[string]any))
		}
		raw, err = json.Marshal(disk)
		must(t, err)
		must(t, os.WriteFile(queuePath(s), raw, 0600))
		return s, id
	}
	versionOf := func(t *testing.T, s *settings) any {
		t.Helper()
		raw, err := os.ReadFile(queuePath(s))
		must(t, err)
		var disk map[string]any
		must(t, json.Unmarshal(raw, &disk))
		return disk["version"]
	}
	t.Run("version 1", func(t *testing.T) {
		s, id := write(t, 1, func(entry map[string]any) { delete(entry, "requires_success") })
		e := idleEngine(t, s)
		if e.queueFault != nil || requiresOf(t, e, id) != true {
			t.Fatalf("fault %v, requires_success %v", e.queueFault, requiresOf(t, e, id))
		}
		if versionOf(t, s) != float64(2) {
			t.Fatalf("the file stayed at version %v", versionOf(t, s))
		}
		e.close()
		again, err := newEngine(s)
		must(t, err)
		t.Cleanup(again.close)
		if requiresOf(t, again, id) != true {
			t.Fatal("the second start lost the value")
		}
	})
	t.Run("version 1 that cannot be written", func(t *testing.T) {
		s, _ := write(t, 1, func(entry map[string]any) { delete(entry, "requires_success") })
		old := writeQueue
		writeQueue = func(*settings, *queueState) error { return os.ErrPermission }
		t.Cleanup(func() { writeQueue = old })
		if e := idleEngine(t, s); e.queueFault == nil {
			t.Fatal("a version 1 file that could not be rewritten did not fault")
		}
	})
	t.Run("version 2", func(t *testing.T) {
		s, id := write(t, 2, func(map[string]any) {})
		e := idleEngine(t, s)
		if e.queueFault != nil || requiresOf(t, e, id) != false {
			t.Fatalf("fault %v, requires_success %v", e.queueFault, requiresOf(t, e, id))
		}
	})
	t.Run("version 3", func(t *testing.T) {
		s, _ := write(t, 3, func(map[string]any) {})
		if e := idleEngine(t, s); e.queueFault == nil || !strings.Contains(e.queueFault.Error(), "unsupported queue version 3") {
			t.Fatalf("fault: %v", e.queueFault)
		}
	})
}
