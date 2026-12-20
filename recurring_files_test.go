package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func writeSchedule(t *testing.T, root, id string, files scheduleFiles) {
	t.Helper()
	dir := filepath.Join(root, id)
	must(t, os.MkdirAll(dir, 0750))
	for _, file := range files.byName() {
		if file.content != nil {
			write(t, filepath.Join(dir, file.name), string(file.content))
		}
	}
}

func readBack(t *testing.T, root, id string) definition {
	t.Helper()
	d, err := readDefinition(root, id)
	must(t, err)
	return d
}

func TestRecurringFilesScan(t *testing.T) {
	root := t.TempDir()
	valid := filesFor(settingsJSON("Review", true, dailyRule), "Work")
	if found, issues, err := scanSchedules(root); err != nil || len(found) != 0 || len(issues) != 0 {
		t.Fatalf("empty root: %v %v %v", found, issues, err)
	}
	for _, id := range []string{"good", "extra", "nested", "linked-file", "missing", ".staging", "Upper", "con", "new", "has space", "tab\there", "fifo", "huge"} {
		writeSchedule(t, root, id, valid)
	}
	write(t, filepath.Join(root, "extra", "notes.txt"), "Keep me")
	must(t, os.Mkdir(filepath.Join(root, "nested", "inner"), 0750))
	must(t, os.Remove(filepath.Join(root, "missing", scheduleSettingsFile)))
	must(t, os.Remove(filepath.Join(root, "linked-file", schedulePromptFile)))
	secret := filepath.Join(t.TempDir(), "secret")
	write(t, secret, "Outside")
	must(t, os.Symlink(secret, filepath.Join(root, "linked-file", schedulePromptFile)))
	must(t, os.Symlink(filepath.Join(root, "good"), filepath.Join(root, "linked-folder")))
	must(t, os.Remove(filepath.Join(root, "fifo", schedulePromptFile)))
	must(t, syscall.Mkfifo(filepath.Join(root, "fifo", schedulePromptFile), 0600))
	write(t, filepath.Join(root, "huge", schedulePromptFile), strings.Repeat("x", 1<<20))
	write(t, filepath.Join(root, "plain"), "A file")
	write(t, filepath.Join(root, "README.md"), "A file")

	found, issues, err := scanSchedules(root)
	must(t, err)
	for id, code := range map[string]string{
		"good": "", "extra": "", "nested": "", "missing": "invalid_schedule", "linked-file": "unsafe_definition",
		"linked-folder": "unsafe_definition", "fifo": "unsafe_definition", "plain": "unsafe_definition", "huge": "too_large",
	} {
		d, ok := found[id]
		if !ok || code == "" && d.Issue != nil || code != "" && (d.Issue == nil || d.Issue.Code != code) {
			t.Errorf("%s: expected %q, got %+v", id, code, d.Issue)
		}
		if strings.Contains(string(d.Files.Prompt), "Outside") {
			t.Errorf("%s read a file outside its folder", id)
		}
		delete(found, id)
	}
	if len(found) != 0 {
		t.Fatalf("unexpected schedules: %v", found)
	}
	reported := map[string]bool{}
	for _, issue := range issues {
		reported[issue.Entry] = true
	}
	for _, entry := range []string{"Upper", "con", "new", "has space", `tab\there`, "README.md", "extra", "nested"} {
		if !reported[entry] {
			t.Errorf("%q was not reported in %v", entry, reported)
		}
	}
	if reported[".staging"] {
		t.Error("a hidden entry was reported")
	}
	if _, _, err = scanSchedules(filepath.Join(root, "absent")); err == nil {
		t.Error("a missing root looks like an empty one")
	}
}

func TestRecurringFilesPublish(t *testing.T) {
	root := t.TempDir()
	first := filesFor(settingsJSON("First", true, dailyRule), "Line one\r\nLine two")
	must(t, publishDefinition(root, "review", first, ""))
	created := readBack(t, root, "review")
	if string(created.Files.Prompt) != string(first.Prompt) || created.Revision != scheduleRevision("review", first) {
		t.Fatalf("created: %+v", created)
	}
	must(t, os.Chmod(filepath.Join(root, "review"), 0770|os.ModeSetgid))
	must(t, os.Chmod(filepath.Join(root, "review", schedulePromptFile), 0660))
	second := scheduleFiles{Settings: []byte(settingsJSON("Second", true, `{"type":"script"}`)), Prompt: []byte("Work"), Script: []byte("console.log('')")}
	must(t, publishDefinition(root, "review", second, created.Revision))
	replaced := readBack(t, root, "review")
	if replaced.Settings.Name != "Second" || string(replaced.Files.Script) != "console.log('')" {
		t.Fatalf("replaced: %+v", replaced)
	}
	for path, want := range map[string]os.FileMode{"review": os.ModeDir | os.ModeSetgid | 0770, "review/" + schedulePromptFile: 0660, "review/" + scheduleScriptFile: 0640} {
		if info, err := os.Stat(filepath.Join(root, path)); err != nil || info.Mode() != want {
			t.Fatalf("%s has mode %v, want %v (%v)", path, info.Mode(), want, err)
		}
	}
	must(t, publishDefinition(root, "review", first, replaced.Revision))
	if readBack(t, root, "review").Files.Script != nil {
		t.Fatal("the old script survived a change of rule")
	}
	assertNoTransactions(t, root)
}

func assertNoTransactions(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, transactionsFolder))
	if err != nil && !errors.Is(err, fs.ErrNotExist) || len(entries) != 0 {
		t.Fatalf("leftover transactions: %v %v", entries, err)
	}
}

func TestRecurringFilesPublishKeepsOutsideEdits(t *testing.T) {
	root := t.TempDir()
	original := filesFor(settingsJSON("Review", true, dailyRule), "Original")
	writeSchedule(t, root, "review", original)
	stale := scheduleRevision("review", original)
	write(t, filepath.Join(root, "review", schedulePromptFile), "Edited by hand")
	wantCode(t, publishDefinition(root, "review", original, stale), "revision_changed")
	current := readBack(t, root, "review")
	if string(current.Files.Prompt) != "Edited by hand" {
		t.Fatalf("a stale save replaced an outside edit: %s", current.Files.Prompt)
	}
	// A file that appeared after the check must survive as well.
	write(t, filepath.Join(root, "review", "notes.txt"), "Keep me")
	wantCode(t, publishDefinition(root, "review", original, current.Revision), "revision_changed")
	if b, err := os.ReadFile(filepath.Join(root, "review", "notes.txt")); err != nil || string(b) != "Keep me" {
		t.Fatalf("an extra file was lost: %v", err)
	}
	assertNoTransactions(t, root)
}

// TestRecurringFilesRecovery stops a save at each rename and starts again twice.
func TestRecurringFilesRecovery(t *testing.T) {
	before := filesFor(settingsJSON("Before", true, dailyRule), "Before")
	after := filesFor(settingsJSON("After", true, dailyRule), "After")
	for name, test := range map[string]struct {
		live, staged, replaced *scheduleFiles
		want                   string
	}{
		"while staging an edit":      {live: &before, staged: &after, want: "Before"},
		"after moving the old one":   {staged: &after, replaced: &before, want: "Before"},
		"after publishing":           {live: &after, replaced: &before, want: "After"},
		"while staging a new folder": {staged: &after},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			transactions := filepath.Join(root, transactionsFolder)
			for path, files := range map[string]*scheduleFiles{
				filepath.Join(root, "review"): test.live, filepath.Join(transactions, "review"+stagedSuffix): test.staged, filepath.Join(transactions, "review"+replacedSuffix): test.replaced,
			} {
				if files != nil {
					writeSchedule(t, filepath.Dir(path), filepath.Base(path), *files)
				}
			}
			must(t, recoverTransactions(root))
			must(t, recoverTransactions(root))
			assertNoTransactions(t, root)
			d, err := readDefinition(root, "review")
			if test.want == "" {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("an unfinished create was published: %v", err)
				}
				return
			}
			must(t, err)
			if d.Settings.Name != test.want || string(d.Files.Prompt) != test.want {
				t.Fatalf("recovered a torn or wrong definition: %+v", d)
			}
		})
	}
}

// Hidden files are not part of a definition, but they belong to the user.
func TestRecurringFilesKeepHiddenFiles(t *testing.T) {
	root := t.TempDir()
	files := filesFor(settingsJSON("Review", true, dailyRule), "Work")
	writeSchedule(t, root, "review", files)
	notes := filepath.Join(root, "review", ".notes")
	write(t, notes, "mine")
	before := readBack(t, root, "review")
	files.Prompt = []byte("New work")
	must(t, publishDefinition(root, "review", files, before.Revision))
	if b, err := os.ReadFile(notes); err != nil || string(b) != "mine" {
		t.Fatalf("a save removed a hidden file: %v", err)
	}
	// The same save, interrupted after the new folder was published.
	replaced := filepath.Join(root, transactionsFolder, "review"+replacedSuffix)
	must(t, os.MkdirAll(replaced, 0750))
	must(t, os.Rename(notes, filepath.Join(replaced, ".notes")))
	must(t, recoverTransactions(root))
	if b, err := os.ReadFile(notes); err != nil || string(b) != "mine" {
		t.Fatalf("recovery removed a hidden file: %v", err)
	}
}

// Moving a folder needs write access to the folder itself, which another person's
// .git or .vscode may not give.
func TestRecurringFilesHiddenFolderBlocksSave(t *testing.T) {
	root := t.TempDir()
	files := filesFor(settingsJSON("Review", true, dailyRule), "Work")
	writeSchedule(t, root, "review", files)
	must(t, os.Mkdir(filepath.Join(root, "review", ".vscode"), 0550))
	d := readBack(t, root, "review")
	if d.Issue != nil || !strings.Contains(d.Protected, ".vscode") {
		t.Fatalf("the schedule must run and refuse saves: %+v", d)
	}
	wantCode(t, publishDefinition(root, "review", files, d.Revision), "revision_changed")
	if _, err := os.Stat(filepath.Join(root, "review", ".vscode")); err != nil {
		t.Fatal(err)
	}
	assertNoTransactions(t, root)
}

func TestRecurringFilesStuckTransactionIsIsolated(t *testing.T) {
	root := t.TempDir()
	files := filesFor(settingsJSON("Review", true, dailyRule), "Work")
	writeSchedule(t, root, "stuck", files)
	write(t, filepath.Join(root, "stuck", ".notes"), "new")
	// A folder cannot replace the file of the same name.
	must(t, os.MkdirAll(filepath.Join(root, transactionsFolder, "stuck"+replacedSuffix, ".notes", "old"), 0750))
	must(t, recoverTransactions(root))
	must(t, publishDefinition(root, "other", files, ""))
	if publishDefinition(root, "stuck", files, scheduleRevision("stuck", files)) == nil {
		t.Fatal("a save discarded an unfinished transaction")
	}
	if b, err := os.ReadFile(filepath.Join(root, "stuck", ".notes")); err != nil || string(b) != "new" {
		t.Fatalf("the live folder changed: %v", err)
	}
}

// Someone saw that the folder was gone and wrote it again before the next start.
// The interrupted save then holds the only copy of the previous text.
func TestRecurringFilesRewrittenBeforeRecovery(t *testing.T) {
	root := t.TempDir()
	transactions := filepath.Join(root, transactionsFolder)
	current := filesFor(settingsJSON("Current", true, dailyRule), "Written by hand")
	writeSchedule(t, root, "review", current)
	writeSchedule(t, transactions, "review"+replacedSuffix, filesFor(settingsJSON("Before", true, dailyRule), "Before"))
	writeSchedule(t, transactions, "review"+stagedSuffix, filesFor(settingsJSON("After", true, dailyRule), "After"))
	must(t, recoverTransactions(root))
	wantCode(t, publishDefinition(root, "review", current, scheduleRevision("review", current)), "unsafe_definition")
	must(t, recoverTransactions(root))
	for path, want := range map[string]string{
		filepath.Join(root, "review"):                        "Written by hand",
		filepath.Join(transactions, "review"+replacedSuffix): "Before",
		filepath.Join(transactions, "review"+stagedSuffix):   "After",
	} {
		if b, err := os.ReadFile(filepath.Join(path, schedulePromptFile)); err != nil || string(b) != want {
			t.Errorf("%s holds %q (%v), want %q", path, b, err, want)
		}
	}
}

// Another program, such as a sync tool, creates the folder again while a save is
// swapping it. The save fails, and the version it was replacing must survive.
func TestRecurringFilesRecreatedDuringSave(t *testing.T) {
	const rounds = 500 // The other program has a window of about a millisecond.
	before := filesFor(settingsJSON("Before", true, dailyRule), "Before")
	after := filesFor(settingsJSON("After", true, dailyRule), "After")
	for i := 0; i < rounds; i++ {
		root, other := t.TempDir(), t.TempDir()
		writeSchedule(t, root, "review", before)
		writeSchedule(t, other, "review", filesFor(settingsJSON("Other", true, dailyRule), "Other"))
		saved, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for os.Rename(filepath.Join(other, "review"), filepath.Join(root, "review")) != nil {
				select {
				case <-saved:
					return
				default:
				}
			}
		}()
		err := publishDefinition(root, "review", after, scheduleRevision("review", before))
		close(saved)
		<-stopped
		if err == nil {
			continue // The save was faster.
		}
		must(t, recoverTransactions(root))
		b, err := os.ReadFile(filepath.Join(root, transactionsFolder, "review"+replacedSuffix, schedulePromptFile))
		if err != nil || string(b) != "Before" {
			t.Fatalf("the replaced version is gone: %q %v", b, err)
		}
		if d := readBack(t, root, "review"); d.Settings.Name != "Other" {
			t.Fatalf("the other program's folder changed: %+v", d)
		}
		return
	}
	t.Fatalf("the folder was never recreated in time in %d rounds", rounds)
}

func TestRecurringFilesNewFolderKeepsInheritedGroup(t *testing.T) {
	root := t.TempDir()
	must(t, os.Chmod(root, 0770|os.ModeSetgid))
	must(t, os.Mkdir(filepath.Join(root, "plain"), 0750)) // What this system does by itself.
	must(t, publishDefinition(root, "review", filesFor(settingsJSON("Review", true, dailyRule), "Work"), ""))
	plain, err := os.Stat(filepath.Join(root, "plain"))
	must(t, err)
	created, err := os.Stat(filepath.Join(root, "review"))
	must(t, err)
	if created.Mode() != plain.Mode() {
		t.Fatalf("a new schedule has mode %v, want %v", created.Mode(), plain.Mode())
	}
}

func TestRecurringFilesRestoresAfterFailedSave(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	root := t.TempDir()
	files := filesFor(settingsJSON("Review", true, dailyRule), "Work")
	writeSchedule(t, root, "review", files)
	must(t, os.Mkdir(filepath.Join(root, transactionsFolder), 0750))
	// Without read permission a rename works and the sync after it fails.
	must(t, os.Chmod(root, 0300))
	err := publishDefinition(root, "review", filesFor(settingsJSON("New", true, dailyRule), "New"), scheduleRevision("review", files))
	must(t, os.Chmod(root, 0750))
	if err == nil {
		t.Fatal("the save should have failed")
	}
	if d := readBack(t, root, "review"); d.Settings.Name != "Review" {
		t.Fatalf("the schedule was not restored: %+v", d)
	}
}
