package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryStorage(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	now := time.Now()
	first := finishedHistoryRun(t, e, now.Add(-2*time.Hour), "manual", historyInboxPrompt(s, "010-a.md", "one"), historyInboxPrompt(s, "020-b.md", "three"))
	finishedHistoryRun(t, e, now.Add(-time.Hour), "manual", historyInboxPrompt(s, "010-a.md", "one"))
	files := filepath.Join(s.folder("archive"), first, ".files", "010-a.md")
	must(t, os.MkdirAll(files, 0700))
	write(t, filepath.Join(files, "data.txt"), "1234")
	must(t, os.MkdirAll(filepath.Join(s.folder("archive"), ".removing-old"), 0700))
	write(t, filepath.Join(s.folder("archive"), ".removing-old", "010-a.md"), "gone")
	response, answer := historyCall(t, e, "GET", "/api/history/storage", "")
	if response.Code != 200 || !same(answer["runs"], 2) || !same(answer["prompts"], 3) || !same(answer["bytes"], len("one")*2+len("three")+4) ||
		answer["path"] != s.folder("archive") || !same(answer["keep_days"], s.integer("history", "keep_days")) || answer["partial"] != nil {
		t.Errorf("storage: %d %s", response.Code, response.Body)
	}
}

// What cannot be read is not left out silently.
func TestHistoryStorageUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	run := filepath.Join(s.folder("archive"), finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "010-a.md", "one")))
	must(t, os.Chmod(run, 0))
	t.Cleanup(func() { _ = os.Chmod(run, 0700) })
	response, answer := historyCall(t, e, "GET", "/api/history/storage", "")
	if response.Code != 200 || answer["partial"] != true {
		t.Errorf("storage: %d %s", response.Code, response.Body)
	}
}
