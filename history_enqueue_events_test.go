package main

import (
	"net/http"
	"os"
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
