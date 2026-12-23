package main

import (
	"encoding/json"
	"io/fs"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	stdatomic "sync/atomic"
	"testing"
	"time"
)

// Shared helpers of the history tests. The work packages of history use them
// and do not change them.

// historyInboxPrompt is a prompt of the inbox as scanPrompts reads it, without the file.
func historyInboxPrompt(s *settings, name, text string) prompt {
	return parsePrompt(regexp.MustCompile(s.str("chains", "pattern")), name, []byte(text))
}

// finishedHistoryRun makes a run of these prompts, started by by, that ended
// at finished with every step done after one attempt, and returns its ID. Its
// archive holds the copies. The engine's loop may run: the run has ended
// before the lock is given back.
func finishedHistoryRun(t *testing.T, e *engine, finished time.Time, by string, items ...prompt) string {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	start := finished.Add(-time.Hour)
	r, err := e.createRun(start, items, nil, nil, by)
	must(t, err)
	for _, p := range r.Steps {
		p.Status, p.Attempts, p.Started, p.Finished = "done", 1, start, finished
	}
	r.Finished = finished
	must(t, e.persist(r))
	return r.ID
}

// historyCall sends a request through the handler, as a browser would with
// Content-Type: application/json, and decodes a JSON answer.
func historyCall(t *testing.T, e *engine, method, target, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	response := send(e, method, target, body, nil)
	var answer map[string]any
	if strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
			t.Fatalf("%s %s answered %d with no JSON: %v\n%s", method, target, response.Code, err, response.Body)
		}
	}
	return response, answer
}

// archiveBytes reads the copy of a step from the archive.
func archiveBytes(t *testing.T, s *settings, runID, stepName string) []byte {
	t.Helper()
	b, err := os.ReadFile(archivedPath(s, runID, stepName))
	must(t, err)
	return b
}

// countArchiveOpens counts the copies that the history code opens, also those
// that are missing, until the test ends.
func countArchiveOpens(t *testing.T) *stdatomic.Int64 {
	t.Helper()
	opens := &stdatomic.Int64{}
	open := openArchived
	openArchived = func(s *settings, runID, stepName string) (*os.File, fs.FileInfo, error) {
		opens.Add(1)
		return open(s, runID, stepName)
	}
	t.Cleanup(func() { openArchived = open })
	return opens
}
