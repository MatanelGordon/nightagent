package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func wantManifest(t *testing.T, value any, count int, bytes int64) map[string]any {
	t.Helper()
	manifest, ok := value.(map[string]any)
	if !ok || manifest["count"] != float64(count) || manifest["bytes"] != float64(bytes) || len(fmt.Sprint(manifest["digest"])) != 64 {
		t.Fatalf("manifest = %v, want %d files and %d bytes", value, count, bytes)
	}
	return manifest
}

func TestPromptFilesEndToEnd(t *testing.T) {
	cwd, err := os.Getwd()
	must(t, err)
	capture := t.TempDir()
	wrapper := filepath.Join(t.TempDir(), "capture-files")
	script := "#!/bin/sh\nprintf '%s' \"$NIGHTAGENT_FILES_DIR\" > \"$PROMPT_FILES_CAPTURE/files-dir\"\ncat \"$NIGHTAGENT_FILES_DIR/data.csv\" > \"$PROMPT_FILES_CAPTURE/data.csv\"\nexec \"$@\"\n"
	must(t, os.WriteFile(wrapper, []byte(script), 0700))
	t.Setenv("PROMPT_FILES_CAPTURE", capture)
	s := quietSettings(t, func(c config) {
		c["folders"]["schedule_by_name"] = false
		c["harness"]["command"] = []string{wrapper, filepath.Join(cwd, "build", "fake-claude"), "-p", "{prompt}"}
	})
	scheduleFile(t, s, "report.md", "Read {files} and report")
	writeFilesTree(t, filepath.Join(s.folder("inbox"), "report.files"), map[string][]byte{
		"data.csv":  []byte("name,total\nAda,3\n"),
		"img/a.png": {0x89, 'P', 'N', 'G'},
	})
	e := engineFor(t, s)
	t.Cleanup(e.close)

	response, answer := queuePost(t, e, `{"file":"report.md","new_chain":true}`)
	id := queuePostedID(t, response, answer)
	entry := answer["entry"].(map[string]any)
	wantManifest(t, entry["files"], 2, int64(len("name,total\nAda,3\n")+4))
	write(t, filepath.Join(s.folder("inbox"), "report.files", "data.csv"), "changed after scheduling")

	runID := startQueueRun(t, e)
	r := finish(t, e, runID, ended)
	step := r.getStep("report.md")
	if step == nil || step.Status != "done" || step.Entry != id || step.Files == nil || step.Files.Count != 2 || step.Files.Bytes != int64(len("name,total\nAda,3\n")+4) {
		t.Fatalf("run step: %+v", step)
	}
	archive := filepath.Join(s.folder("archive"), runID, ".files", "report.md")
	if got, err := os.ReadFile(filepath.Join(archive, "data.csv")); err != nil || string(got) != "name,total\nAda,3\n" {
		t.Fatalf("archived data = %q: %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(archive, "img", "a.png")); err != nil || string(got) != string([]byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("archived image = %v: %v", got, err)
	}
	// The harness gets a copy of the archived files for the attempt, never
	// the archive, and the copy is gone once the attempt ends.
	copied := filepath.Join(s.folder("results"), runID, ".state", "files", "report.md")
	if got, err := os.ReadFile(filepath.Join(capture, "files-dir")); err != nil || string(got) != copied {
		t.Fatalf("harness files dir = %q: %v, want %q", got, err, copied)
	}
	if got, err := os.ReadFile(filepath.Join(capture, "data.csv")); err != nil || string(got) != "name,total\nAda,3\n" {
		t.Fatalf("harness saw data = %q: %v", got, err)
	}
	if exists(copied) {
		t.Fatal("the copy for the attempt outlived it")
	}
	given, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), filepath.Base(step.Session)))
	must(t, err)
	if !strings.Contains(string(given), copied) || strings.Contains(string(given), archive) || strings.Contains(string(given), "{files}") {
		t.Fatalf("harness prompt did not fill the files path of the attempt: %q", given)
	}
}

func TestPromptFilesHistory(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	s := quietSettings(t, func(c config) {
		c["folders"]["schedule_by_name"] = false
		c["history"]["keep_days"] = 1
	})
	e := idleEngine(t, s)
	runID := historyFilesRun(t, e, s, "1a-past.md", map[string][]byte{"nested/data.txt": []byte("kept")})

	response, answer := queuePost(t, e, fmt.Sprintf(`{"history":{"run":%q,"step":"1a-past.md"},"new_chain":true}`, runID))
	entryID := queuePostedID(t, response, answer)
	wantManifest(t, answer["entry"].(map[string]any)["files"], 1, 4)
	queued, err := os.ReadFile(filepath.Join(queueDir(s), entryID, "files", "nested", "data.txt"))
	if err != nil || string(queued) != "kept" {
		t.Fatalf("scheduled-again files = %q: %v", queued, err)
	}

	putBack, body := historyCall(t, e, http.MethodPost, "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":"1a-past.md"}]}`, runID))
	if putBack.Code != http.StatusOK || len(enqueueItems(t, body)) != 1 {
		t.Fatalf("put back answered %d: %s", putBack.Code, putBack.Body)
	}
	waiting, err := os.ReadFile(filepath.Join(s.folder("inbox"), "1a-past.files", "nested", "data.txt"))
	if err != nil || string(waiting) != "kept" {
		t.Fatalf("put-back files = %q: %v", waiting, err)
	}

	e.mu.Lock()
	r := e.getRun(runID)
	r.Finished = now.Add(-48 * time.Hour)
	must(t, e.persist(r))
	e.mu.Unlock()
	writeHistorySince(t, s, now.Add(-48*time.Hour).Format(time.RFC3339))
	e.removeOldPrompts(now)
	filesAnswer(t, filesRequest(e, http.MethodGet, "/api/history/"+runID+"/1a-past.md/files", nil), http.StatusGone, "prompt_removed")
	if _, err := os.Stat(filepath.Join(s.folder("archive"), runID)); !os.IsNotExist(err) {
		t.Fatalf("history retention left the run files: %v", err)
	}
}
