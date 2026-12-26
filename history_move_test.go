package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var _ = registerEventLines(
	"history.copied info from to runs",
	"history.copy_failed warn from to runs",
)

var _ = addEventCases(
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

// A run that was copied in part, by hand or by a start that was cut short, is
// completed.
func TestHistoryCopyIsCompleted(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	id := finishedHistoryRun(t, e, time.Now(), "manual", historyInboxPrompt(s, "010-a.md", "one"), historyInboxPrompt(s, "020-b.md", "two"))
	useArchive(t, e, "history")
	must(t, os.MkdirAll(filepath.Join(e.s.folder("archive"), id), 0750))
	write(t, filepath.Join(e.s.folder("archive"), id, "010-a.md"), "one")
	e.bringHistory()
	if a, b := string(archiveBytes(t, e.s, id, "010-a.md")), string(archiveBytes(t, e.s, id, "020-b.md")); a != "one" || b != "two" {
		t.Errorf("copies: %q %q", a, b)
	}
	if got := historyFolders(t, e); len(got) != 1 {
		t.Errorf("marker: %v", got)
	}
}

// Whatever stands in the way of a copy, the old folder stays in the marker and
// the next start tries again.
func TestHistoryKeepsItsSource(t *testing.T) {
	for name, c := range map[string]struct {
		hinder, clear func(t *testing.T, now, old, id string)
	}{
		"the new folder cannot be read": {
			hinder: func(t *testing.T, now, _, _ string) {
				must(t, os.Remove(now))
				must(t, os.Symlink(now, now))
			},
			clear: func(t *testing.T, now, _, _ string) { must(t, os.Remove(now)); must(t, os.Mkdir(now, 0750)) },
		},
		"a file has the name of the run": {
			hinder: func(t *testing.T, now, _, id string) { write(t, filepath.Join(now, id), "x") },
			clear:  func(t *testing.T, now, _, id string) { must(t, os.Remove(filepath.Join(now, id))) },
		},
		"a prompt was copied in part": {
			hinder: func(t *testing.T, now, _, id string) {
				must(t, os.Mkdir(filepath.Join(now, id), 0750))
				write(t, filepath.Join(now, id, "010-a.md"), "pro")
			},
			clear: func(t *testing.T, now, _, id string) { must(t, os.Remove(filepath.Join(now, id, "010-a.md"))) },
		},
		"the new folder has another prompt of the same size": {
			hinder: func(t *testing.T, now, _, id string) {
				must(t, os.Mkdir(filepath.Join(now, id), 0750))
				write(t, filepath.Join(now, id, "010-a.md"), "PROMPT")
			},
			clear: func(t *testing.T, now, _, id string) { must(t, os.Remove(filepath.Join(now, id, "010-a.md"))) },
		},
		"the disk of the old folder is away": {
			hinder: func(t *testing.T, _, old, _ string) {
				must(t, os.Rename(old, old+"-away"))
				must(t, os.Mkdir(old, 0750))
			},
			clear: func(t *testing.T, _, old, _ string) { must(t, os.Remove(old)); must(t, os.Rename(old+"-away", old)) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, old := movedHistory(t, 1)
			now, id := e.s.folder("archive"), e.runs[0].ID
			got := captureEvents(t)
			c.hinder(t, now, old, id)
			e.bringHistory()
			if failed := got.named("history.copy_failed"); len(failed) != 1 || !is(failed[0], "from", old) {
				t.Errorf("failed: %+v", failed)
			}
			if got := historyFolders(t, e); len(got) != 2 || got[0] != old {
				t.Fatalf("marker after the problem: %v", got)
			}
			c.clear(t, now, old, id)
			e.bringHistory()
			if got := string(archiveBytes(t, e.s, id, "010-a.md")); got != "prompt" {
				t.Errorf("copy: %q", got)
			}
			if got := historyFolders(t, e); len(got) != 1 || got[0] != now {
				t.Errorf("marker at the end: %v", got)
			}
		})
	}
}

// One run that is away keeps the old folder in the marker, also when the others
// are there. So do missing files of a prompt that is there.
func TestHistoryWaitsForEveryRun(t *testing.T) {
	for name, away := range map[string]string{"a run": "", "the files of a prompt": ".files"} {
		t.Run(name, func(t *testing.T) {
			e, old := movedHistory(t, 2)
			r := e.runs[1]
			files := filepath.Join(old, r.ID, ".files", "010-a.md")
			must(t, os.MkdirAll(files, 0750))
			write(t, filepath.Join(files, "data.txt"), "data")
			manifest, err := filesManifestAt(files, filesLimits{})
			must(t, err)
			r.Steps[0].Files = manifest
			path := filepath.Join(old, r.ID, away)
			must(t, os.Rename(path, old+"-away"))
			e.bringHistory()
			archiveBytes(t, e.s, e.runs[0].ID, "010-a.md")
			if got := historyFolders(t, e); len(got) != 2 || got[0] != old {
				t.Fatalf("marker while it is away: %v", got)
			}
			must(t, os.Rename(old+"-away", path))
			e.bringHistory()
			if b, err := os.ReadFile(filepath.Join(e.s.folder("archive"), r.ID, ".files", "010-a.md", "data.txt")); err != nil || string(b) != "data" {
				t.Errorf("files: %q %v", b, err)
			}
			if got := historyFolders(t, e); len(got) != 1 {
				t.Errorf("marker at the end: %v", got)
			}
		})
	}
}

// A copy counts only once its folders are on the disk, and the next start syncs
// them again.
func TestHistoryCopyIsSynced(t *testing.T) {
	e, old := movedHistory(t, 1)
	now, real := e.s.folder("archive"), syncRunFolder
	t.Cleanup(func() { syncRunFolder = real })
	failing := true
	var synced []string
	syncRunFolder = func(path string) error {
		if failing && path == now {
			return errors.New("input/output error")
		}
		synced = append(synced, path)
		return real(path)
	}
	e.bringHistory()
	if got := historyFolders(t, e); len(got) != 2 || got[0] != old {
		t.Fatalf("marker after a failed sync: %v", got)
	}
	failing, synced = false, nil
	e.bringHistory()
	if !slices.Contains(synced, now) || !slices.Contains(synced, filepath.Join(now, e.runs[0].ID)) {
		t.Errorf("synced: %v", synced)
	}
	if got := historyFolders(t, e); len(got) != 1 {
		t.Errorf("marker: %v", got)
	}
}

// A new folder inside the old one would copy itself.
func TestHistoryInsideItself(t *testing.T) {
	e, old := movedHistory(t, 1)
	id := e.runs[0].ID
	useArchive(t, e, filepath.Join("archive", id))
	got := captureEvents(t)
	e.bringHistory()
	if failed := got.named("history.copy_failed"); len(failed) != 1 || !strings.Contains(fmt.Sprint(failed[0].Data["err"]), "is inside it") {
		t.Errorf("failed: %+v", failed)
	}
	entries, err := os.ReadDir(filepath.Join(old, id))
	must(t, err)
	if len(entries) != 1 {
		t.Errorf("the old folder changed: %v", entries)
	}
	if got := historyFolders(t, e); len(got) != 2 || got[0] != old {
		t.Errorf("marker: %v", got)
	}
}

// No run writes its copies to a folder that the marker does not name, or a later
// change of folders.archive would not find them.
func TestHistoryFolderIsRecordedBeforeARun(t *testing.T) {
	e, old := movedHistory(t, 1)
	marker := filepath.Join(e.s.folder("results"), historyFolderFile)
	must(t, os.Remove(marker))
	must(t, os.Mkdir(marker, 0700))
	e.bringHistory()
	start := func() error {
		_, err := e.writeRunWithToken("new", time.Now(), []prompt{historyInboxPrompt(e.s, "010-a.md", "new")}, nil, nil, "manual", "")
		return err
	}
	if err := start(); err == nil {
		t.Fatal("a run started")
	}
	if _, err := os.Stat(filepath.Join(e.s.folder("archive"), "new")); err == nil {
		t.Error("the refused run left its copies")
	}
	must(t, os.Remove(marker))
	write(t, marker, old+"\n")
	must(t, start())
	if got := historyFolders(t, e); len(got) != 2 || got[0] != old || got[1] != e.s.folder("archive") {
		t.Errorf("marker: %v", got)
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
