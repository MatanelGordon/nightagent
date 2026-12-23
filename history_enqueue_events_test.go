package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

var _ = registerEventLines(
	"prompt.enqueued info file source? renamed edited",
	"prompt.enqueue_failed error file source?",
)

var _ = addEventCases(
	eventCase{event: "prompt.enqueued", cause: enqueueEventSuccess},
	eventCase{event: "prompt.enqueue_failed", cause: enqueueEventFailure},
)

func enqueueEventSuccess(t *testing.T, got *capturedEvents) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	p := historyInboxPrompt(s, "1a-waiting.md", "Waiting")
	run := enqueueRun(t, e, s, p)
	response, _ := enqueueOne(t, e, run, p.Name, "")
	if response.Code != http.StatusOK {
		t.Fatalf("answered %d %s", response.Code, response.Body)
	}
	record := one(t, got, "prompt.enqueued")
	if record.Run != run || record.Step != p.Name || record.Message != "1a-waiting.md was put back as a waiting file" || !is(record, "file", p.Name) || !is(record, "renamed", false) || !is(record, "edited", false) || !lacks(record, "source") {
		t.Fatalf("enqueued: %+v", record)
	}
}

func enqueueEventFailure(t *testing.T, got *capturedEvents) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	p := historyInboxPrompt(s, "1a-failed.md", "Failed")
	run := enqueueRun(t, e, s, p)
	must(t, os.RemoveAll(s.folder("inbox")))
	write(t, s.folder("inbox"), "not a folder")
	response, _ := enqueueOne(t, e, run, p.Name, "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("answered %d %s", response.Code, response.Body)
	}
	record := one(t, got, "prompt.enqueue_failed")
	if record.Run != run || record.Step != p.Name || !is(record, "file", p.Name) || lacks(record, "err") {
		t.Fatalf("enqueue failed: %+v", record)
	}
}

// TestHistoryEnqueueRecords: a put back records prompt.enqueue_failed once,
// when it ends without a waiting file, and not for each name that rename
// tries. A copy that cannot be read is in the log as request.failed.
func TestHistoryEnqueueRecords(t *testing.T) {
	putBack := func(t *testing.T, onConflict string, taken map[string]string) (*capturedEvents, *httptest.ResponseRecorder, map[string]any) {
		got := captureEvents(t)
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		run := enqueueRun(t, e, s, historyInboxPrompt(s, "1a-again.md", "Again"))
		prompts(t, s, taken)
		body := fmt.Sprintf(`{"items":[{"run":%q,"step":"1a-again.md"}],"on_conflict":%q}`, run, onConflict)
		response, answer := historyCall(t, e, "POST", "/api/history/enqueue", body)
		return got, response, answer
	}
	t.Run("taken", func(t *testing.T) {
		got, response, answer := putBack(t, "fail", map[string]string{"1a-again.md": "Taken"})
		if response.Code != http.StatusConflict || answer["code"] != "name_taken" {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if record := one(t, got, "prompt.enqueue_failed"); !is(record, "file", "1a-again.md") {
			t.Errorf("enqueue failed: %+v", record)
		}
	})
	t.Run("rename", func(t *testing.T) {
		got, response, _ := putBack(t, "rename", map[string]string{"1a-again.md": "Taken", "1b-again.md": "Taken"})
		if response.Code != http.StatusOK {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if failed := got.named("prompt.enqueue_failed"); len(failed) != 0 {
			t.Errorf("a rename that found a free name recorded failures: %+v", failed)
		}
		if record := one(t, got, "prompt.enqueued"); !is(record, "file", "1c-again.md") || !is(record, "renamed", true) {
			t.Errorf("enqueued: %+v", record)
		}
	})
	t.Run("no free name", func(t *testing.T) {
		taken := map[string]string{}
		for chain := 'a'; chain <= 'z'; chain++ {
			taken[fmt.Sprintf("1%c-again.md", chain)] = "Taken"
		}
		for order := 2; order <= 21; order++ {
			taken[fmt.Sprintf("%da-again.md", order)] = "Taken"
		}
		got, response, answer := putBack(t, "rename", taken)
		if response.Code != http.StatusConflict || answer["code"] != "no_free_name" {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		if record := one(t, got, "prompt.enqueue_failed"); !is(record, "file", "21a-again.md") {
			t.Errorf("enqueue failed: %+v", record)
		}
	})
	t.Run("copy unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file permissions")
		}
		got := captureEvents(t)
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		run := enqueueRun(t, e, s, historyInboxPrompt(s, "1a-locked.md", "Locked"))
		must(t, os.Chmod(archivedPath(s, run, "1a-locked.md"), 0))
		response, answer := enqueueOne(t, e, run, "1a-locked.md", "")
		if response.Code != http.StatusInternalServerError || answer["code"] != "internal_error" {
			t.Fatalf("answered %d %s", response.Code, response.Body)
		}
		failed := got.named("request.failed")
		wantRequestFailed(t, failed, "POST", "/api/history/enqueue", http.StatusInternalServerError)
		if len(failed) != 1 || !strings.Contains(fieldText(failed[0].Data["err"]), "1a-locked.md") {
			t.Errorf("request.failed: %+v", failed)
		}
	})
}
