package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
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
		if answer["error"] != "Send content, name and project in any combination, or after_steps by itself, or requires_success by itself." {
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

// behindStep is the body that adds a prompt behind a step of a run, with
// requires_success when it is set.
func behindStep(name, run, step string, requires *bool) string {
	body := map[string]any{"name": name, "content": "Work of " + name, "after_steps": []stepRef{{run, step}}}
	if requires != nil {
		body["requires_success"] = *requires
	}
	encoded, _ := json.Marshal(body)
	return string(encoded)
}

// TestChainLinksAfterFailure: a prompt of the chain that waits for a step of a
// run starts after that step failed, unless it requires success. After a
// canceled step it stays either way.
func TestChainLinksAfterFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		requires *bool
		end      string
		starts   bool
		reason   string
		issue    string
	}{
		{"default after a failure", nil, "failed", true, "", ""},
		{"stated false after a failure", boolRef(false), "failed", true, "", ""},
		{"requires success after a failure", boolRef(true), "failed", false, "parent_failed", "first failed"},
		{"default after a canceled step", nil, "canceled", false, "parent_canceled", "first was canceled"},
		{"requires success after a canceled step", boolRef(true), "canceled", false, "parent_canceled", "first was canceled"},
		{"default after a skipped step", nil, "skipped", false, "parent_skipped", "first was skipped"},
		{"default after a step that did not start", nil, "not_started", false, "parent_not_started", "first did not start"},
		{"requires success after a done step", boolRef(true), "done", true, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, s := chainEngine(t, nil)
			addToChain(t, e, 1, "first.md")
			chainTick(e, saturday(s, "00:01:00"))
			wantChainRuns(t, e, 1, "first.md")
			run := newestRun(e)
			entry := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", behindStep("second.md", run, "first.md", tc.requires)), http.StatusCreated, "")["entry"].(map[string]any)
			if want := tc.requires != nil && *tc.requires; entry["requires_success"] != want {
				t.Fatalf("requires_success %v, want %t", entry["requires_success"], want)
			}
			stepEnds(t, e, run, "first.md", tc.end, saturday(s, "00:03:00"))
			for i := range 3 {
				chainTick(e, saturday(s, "00:03:01").Add(time.Duration(i)*time.Second))
			}
			if tc.starts {
				wantChainRuns(t, e, 2, "second.md")
				return
			}
			wantChainRuns(t, e, 1, "first.md")
			when := whenOf(t, e, saturday(s, "00:03:30"))["second.md"]
			step, _ := when["step"].(map[string]any)
			if when["code"] != "blocked" || when["reason"] != tc.reason || when["issue"] != tc.issue || step["step"] != "first.md" {
				t.Fatalf("when = %v", when)
			}
		})
	}
}

// TestChainLinksSwitch: the switch lets a prompt go that a failed step held,
// and a prompt cannot begin to wait for a failed step when it requires success.
func TestChainLinksSwitch(t *testing.T) {
	e, s := chainEngine(t, nil)
	addToChain(t, e, 1, "first.md")
	chainTick(e, saturday(s, "00:01:00"))
	run := newestRun(e)
	stepEnds(t, e, run, "first.md", "failed", saturday(s, "00:02:00"))
	answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", behindStep("second.md", run, "first.md", boolRef(true))), http.StatusConflict, "step_failed")
	if fields, _ := answer["fields"].(map[string]any); fields["after_steps[0]"] != "first failed, so nothing can wait for it." {
		t.Fatalf("a failed step and requires_success: %v", answer)
	}
	entry := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", behindStep("second.md", run, "first.md", nil)), http.StatusCreated, "")["entry"].(map[string]any)
	id := entry["id"].(string)
	if when := entry["when"].(map[string]any); when["code"] == "blocked" {
		t.Fatalf("behind a failed step by default, when = %v", when)
	}
	queueWant(t, queuePutTagged(t, e, id, "", `{"requires_success":true}`), http.StatusOK, "")
	for i := range 3 {
		chainTick(e, saturday(s, "00:03:01").Add(time.Duration(i)*time.Second))
	}
	wantChainRuns(t, e, 1, "first.md")
	if when := whenOf(t, e, saturday(s, "00:03:30"))["second.md"]; when["code"] != "blocked" || when["reason"] != "parent_failed" {
		t.Fatalf("with the switch on, when = %v", when)
	}
	queueWant(t, queuePutTagged(t, e, id, "", `{"requires_success":false}`), http.StatusOK, "")
	chainTick(e, saturday(s, "00:04:00"))
	wantChainRuns(t, e, 2, "second.md")
}

// TestQueueContentChangesRequire: a saved text whose front matter changes
// requires_success says so in queue.changed, and only when the value changed.
func TestQueueContentChangesRequire(t *testing.T) {
	got := captureEvents(t)
	e := idleEngine(t, quietSettings(t, nil))
	parent, parentBody := queuePost(t, e, queueUpload("parent.md", "Parent", `"new_chain":true`))
	parentID := queuePostedID(t, parent, parentBody)
	child, childBody := queuePost(t, e, queueUpload("child.md", "Child", `"after":["`+parentID+`"]`))
	childID := queuePostedID(t, child, childBody)

	for _, content := range []string{`---\nrequires_success: true\n---\nChild`, `---\nrequires_success: true\n---\nChild again`, `Child without the key`, `---\nrequires_success: false\n---\nChild`} {
		queueWant(t, queuePutTagged(t, e, childID, "", `{"content":"`+content+`"}`), http.StatusOK, "")
	}
	if requiresOf(t, e, childID) != false {
		t.Fatal("the last text did not set requires_success to false")
	}
	changed := got.named("queue.changed")
	if len(changed) != 4 {
		t.Fatalf("queue.changed: %+v", changed)
	}
	if !is(changed[0], "requires_success", true) || !is(changed[3], "requires_success", false) {
		t.Fatalf("queue.changed of a text that changed the value: %+v, %+v", changed[0], changed[3])
	}
	for _, same := range changed[1:3] {
		if is(same, "requires_success", true) || is(same, "requires_success", false) {
			t.Fatalf("queue.changed of a text that left the value: %+v", same)
		}
	}
}
