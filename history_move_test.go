package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var _ = registerEventLines(
	"folder.created info path",
	"history.copied info from to runs",
	"history.copy_failed warn from to runs",
)

var _ = addEventCases(
	eventCase{event: "folder.created", cause: func(t *testing.T, got *capturedEvents) {
		s := testSettings(t, nil)
		if code, body := makeFolder(idleEngine(t, s), filepath.Join(s.path("share"), "new")); code != 201 {
			t.Fatalf("create: %d %s", code, body)
		}
	}},
	eventCase{event: "history.copied", cause: func(t *testing.T, got *capturedEvents) {
		e, _ := movedHistory(t, 2)
		e.bringHistory()
		if copied := got.named("history.copied"); len(copied) != 1 || !is(copied[0], "runs", 2) || !is(copied[0], "to", e.s.folder("archive")) {
			t.Fatalf("copied: %+v", copied)
		}
	}},
	eventCase{event: "history.copy_failed", cause: func(t *testing.T, got *capturedEvents) {
		e, old := movedHistory(t, 1)
		must(t, os.RemoveAll(old))
		e.bringHistory()
		if failed := got.named("history.copy_failed"); len(failed) != 1 || !is(failed[0], "from", old) || failed[0].Data["err"] == nil {
			t.Fatalf("failed: %+v", failed)
		}
	}},
)

// movedHistory is an engine with this many finished runs whose folders.archive
// changed since, before it copied them, and the old folder.
func movedHistory(t *testing.T, runs int) (*engine, string) {
	t.Helper()
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	for i := range runs {
		finishedHistoryRun(t, e, time.Now().Add(-time.Duration(i+1)*time.Hour), "manual", historyInboxPrompt(s, "010-a.md", "prompt"))
	}
	useArchive(t, e, "history")
	return e, s.folder("archive")
}

// useArchive gives e another folders.archive, as a restart does.
func useArchive(t *testing.T, e *engine, name string) {
	t.Helper()
	values := cloneConfig(e.s.stored)
	values["folders"]["archive"] = name
	next, err := effective(e.s.file, values)
	must(t, err)
	must(t, next.dirs())
	e.s, e.pending = next, next
}

func historyFolders(t *testing.T, e *engine) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.s.folder("results"), historyFolderFile))
	must(t, err)
	return strings.Fields(string(b))
}

func TestHistoryFollowsItsFolder(t *testing.T) {
	e, old := movedHistory(t, 2)
	id := e.runs[0].ID
	files := filepath.Join(old, id, ".files", "010-a.md", "deep")
	must(t, os.MkdirAll(files, 0700))
	write(t, filepath.Join(files, "data.txt"), "data")
	must(t, os.Symlink("/etc/passwd", filepath.Join(old, id, "link")))
	e.bringHistory()
	for _, r := range e.runs {
		if got := string(archiveBytes(t, e.s, r.ID, "010-a.md")); got != "prompt" {
			t.Errorf("run %s in the new folder: %q", r.ID, got)
		}
		if _, err := os.Stat(filepath.Join(old, r.ID, "010-a.md")); err != nil {
			t.Errorf("the old folder changed: %v", err)
		}
	}
	copied := filepath.Join(e.s.folder("archive"), id)
	if b, err := os.ReadFile(filepath.Join(copied, ".files", "010-a.md", "deep", "data.txt")); err != nil || string(b) != "data" {
		t.Errorf("files of the prompt: %q %v", b, err)
	}
	if info, err := os.Stat(filepath.Join(copied, "010-a.md")); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("the copy keeps its mode: %v %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(copied, "link")); err == nil {
		t.Error("a link was copied")
	}
	if got := historyFolders(t, e); len(got) != 1 || got[0] != e.s.folder("archive") {
		t.Errorf("marker: %v", got)
	}
	entries, err := os.ReadDir(e.s.folder("archive"))
	must(t, err)
	if len(entries) != 2 {
		t.Errorf("left behind: %v", entries)
	}
}

// Folders whose copies could not be fetched are tried again at each start,
// also after folders.archive changed once more.
func TestHistoryCopyIsTriedAgain(t *testing.T) {
	e, old := movedHistory(t, 1)
	away := old + "-away"
	must(t, os.Rename(old, away))
	e.bringHistory()
	if got := historyFolders(t, e); len(got) != 2 || got[0] != old {
		t.Fatalf("marker after a failure: %v", got)
	}
	finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(e.s, "020-b.md", "later"))
	useArchive(t, e, "third")
	must(t, os.Rename(away, old))
	e.bringHistory()
	for _, r := range e.runs {
		archiveBytes(t, e.s, r.ID, r.Steps[0].Name)
	}
	if got := historyFolders(t, e); len(got) != 1 || got[0] != e.s.folder("archive") {
		t.Errorf("marker after the retry: %v", got)
	}
}

// A copy that stops halfway leaves no run that looks complete.
func TestHistoryCopyStopsHalfway(t *testing.T) {
	e, _ := movedHistory(t, 1)
	sync := syncRunFolder
	t.Cleanup(func() { syncRunFolder = sync })
	syncRunFolder = func(string) error { return errors.New("disk full") }
	e.bringHistory()
	entries, err := os.ReadDir(e.s.folder("archive"))
	must(t, err)
	if len(entries) != 0 {
		t.Errorf("after a failed copy: %v", entries)
	}
}

// Someone who moved the folder by hand, and a run whose copies retention
// removed, need no copy and give no warning.
func TestHistoryMovedByHand(t *testing.T) {
	e, old := movedHistory(t, 2)
	got := captureEvents(t)
	must(t, os.Remove(e.s.folder("archive")))
	must(t, os.Rename(old, e.s.folder("archive")))
	must(t, os.RemoveAll(filepath.Join(e.s.folder("archive"), e.runs[1].ID)))
	e.runs[1].Archive = &outputState{State: "removed", KeepDays: 7}
	e.bringHistory()
	if copied, failed := got.named("history.copied"), got.named("history.copy_failed"); len(copied)+len(failed) != 0 {
		t.Errorf("events: %+v %+v", copied, failed)
	}
	if got := historyFolders(t, e); len(got) != 1 {
		t.Errorf("marker: %v", got)
	}
}
