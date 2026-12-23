package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type queuedTestPrompt struct {
	entry queueEntry
	raw   []byte
}

func queuedPrompt(n int, name, chain, from, file, body string, after ...string) queuedTestPrompt {
	raw := []byte(body)
	entry := addedQueueEntry(n, name, chain, raw, after...)
	entry.From, entry.File = from, file
	return queuedTestPrompt{entry: entry, raw: raw}
}

func withQueue(t *testing.T, e *engine, items ...queuedTestPrompt) {
	t.Helper()
	next := cloneQueueForTest(e.queue)
	staged := map[string]string{}
	for _, item := range items {
		var err error
		next, err = queueWith(next, item.entry)
		must(t, err)
		staged[item.entry.ID], err = queueStage(e.s, item.raw)
		must(t, err)
	}
	must(t, e.queueCommit(next, staged))
}

func scheduleFile(t *testing.T, s *settings, name, body string) {
	t.Helper()
	write(t, filepath.Join(s.folder("inbox"), name), body)
}

func queueCall(t *testing.T, e *engine, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if method != "GET" {
		req.Header.Set("Content-Type", "application/json")
	}
	answer := httptest.NewRecorder()
	e.handler().ServeHTTP(answer, req)
	return answer
}

func startQueuedNight(t *testing.T, e *engine) *run {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.trigger("manual", time.Now())
	must(t, err)
	return r
}

func readQueueFile(t *testing.T, s *settings) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(queueDir(s), "queue.json"))
	must(t, err)
	var value map[string]any
	must(t, json.Unmarshal(b, &value))
	return value
}
