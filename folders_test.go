package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The tests decide themselves whether NightAgent is in a container, because
// they run in one themselves on some machines.
var realContainerRuntime = containerRuntime

func init() { containerRuntime = func() string { return "" } }

func inContainer(t *testing.T, mounts ...mountPoint) {
	t.Helper()
	runtime, points := containerRuntime, mountPoints
	t.Cleanup(func() { containerRuntime, mountPoints = runtime, points })
	containerRuntime = func() string { return "Docker" }
	mountPoints = func() []mountPoint { return mounts }
}

// foldersCall asks the folders API and decodes its answer.
func foldersCall(t *testing.T, e *engine, method, target, body string) foldersView {
	t.Helper()
	response := send(e, method, target, body, nil)
	if response.Code != 200 {
		t.Fatalf("%s %s: %d %s", method, target, response.Code, response.Body)
	}
	var view foldersView
	must(t, json.Unmarshal(response.Body.Bytes(), &view))
	return view
}

func checkDraft(t *testing.T, e *engine, folders map[string]string) foldersView {
	t.Helper()
	b, err := json.Marshal(map[string]any{"folders": folders})
	must(t, err)
	return foldersCall(t, e, "POST", "/api/folders/check", string(b))
}

func folderNamed(t *testing.T, view foldersView, key string) folderReport {
	t.Helper()
	i := slices.IndexFunc(view.Folders, func(r folderReport) bool { return r.Key == key })
	if i < 0 {
		t.Fatalf("no folder %s in %+v", key, view.Folders)
	}
	return view.Folders[i]
}

func issueTexts(r folderReport, level string) string {
	var texts []string
	for _, issue := range r.Issues {
		if issue.Level == level {
			texts = append(texts, issue.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func TestFoldersReport(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	share := s.path("share")
	write(t, filepath.Join(share, "inbox", "010-a.md"), "a")
	view := foldersCall(t, e, "GET", "/api/folders", "")
	if view.Container != nil || view.Account == "" || len(view.Changes) != 0 || len(view.Folders) != len(checkedFolders) {
		t.Fatalf("view: %+v", view)
	}
	data := folderNamed(t, view, "share")
	if data.Path != share || data.Value != "share" || data.State != folderReady || data.FreeBytes == 0 {
		t.Errorf("Data folder: %+v", data)
	}
	inbox := folderNamed(t, view, "inbox")
	if inbox.Path != filepath.Join(share, "inbox") || inbox.Value != "inbox" || inbox.Entries != 1 || inbox.OtherDisk || len(inbox.Issues) != 0 {
		t.Errorf("Inbox: %+v", inbox)
	}
	projects := folderNamed(t, view, "projects")
	if view.Folders[len(view.Folders)-1].Key != "projects" || projects.Path != filepath.Join(share, "projects") || projects.State != folderMissing || projects.CanCreate || len(projects.Issues) != 0 {
		t.Errorf("the projects folder before its first use: %+v", projects)
	}
	if logs := folderNamed(t, view, "logs"); logs.Path != filepath.Join(share, "logs") {
		t.Errorf("logs: %+v", logs)
	}
}

func TestFoldersDraft(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	share, outside := s.path("share"), t.TempDir()
	write(t, filepath.Join(share, "file"), "x")
	write(t, filepath.Join(share, "inbox", "010-a.md"), "a")
	must(t, os.Symlink(filepath.Join(share, "results"), filepath.Join(share, "link")))
	must(t, os.Symlink(filepath.Join(share, "nowhere"), filepath.Join(share, "dangling")))
	for _, c := range []struct {
		name, key, value, state, level, text string
		create                               bool
	}{
		{"a new name", "inbox", "todo", folderMissing, "error", "", true},
		{"a new path of several folders", "inbox", "a/b/c", folderMissing, "error", "", true},
		{"a file", "inbox", "file", folderNotFolder, "error", "is a file", false},
		{"below a file", "inbox", "file/in", folderNotFolder, "error", "is a file", false},
		{"a link to nothing", "inbox", "dangling", folderMissing, "error", "cannot create it", false},
		{"the folder of another", "inbox", "results", folderReady, "error", "Results uses this folder too", false},
		{"the same through a link", "inbox", "link", folderReady, "error", "Results uses this folder too", false},
		{"inside another", "logs", "results/logs", folderMissing, "warning", "inside the folder of Results", true},
		{"the Data folder", "inbox", ".", folderReady, "error", "the Data folder itself", false},
		{"an empty value", "inbox", "", folderReady, "error", "the Data folder itself", false},
		{"somewhere else", "results", outside, folderReady, "error", "", false},
		{"a system folder", "results", "/usr/nightagent-test", folderMissing, "error", "cannot create it", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			view := checkDraft(t, e, map[string]string{c.key: c.value})
			report := folderNamed(t, view, c.key)
			got := issueTexts(report, c.level)
			if report.State != c.state || report.CanCreate != c.create || c.text == "" && got != "" || !strings.Contains(got, c.text) {
				t.Errorf("%s = %q: %+v", c.key, c.value, report)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(share, "todo")); err == nil {
		t.Error("the check created a folder")
	}

	change := checkDraft(t, e, map[string]string{"inbox": "todo"}).Changes
	if len(change) != 1 || change[0] != (folderChange{Key: "inbox", From: filepath.Join(share, "inbox"), To: filepath.Join(share, "todo"), Creates: true, Stays: 1}) {
		t.Errorf("changes: %+v", change)
	}
	moved := checkDraft(t, e, map[string]string{"share": outside}).Changes
	// The projects folder is not there yet, so it does not move.
	if len(moved) != len(checkedFolders)-1 || moved[0].Follows || !moved[1].Follows || moved[1].To != filepath.Join(outside, "inbox") || !moved[1].Creates {
		t.Errorf("a new Data folder moves the others: %+v", moved)
	}
	if off := folderNamed(t, checkDraft(t, e, map[string]string{"context": ""}), "context"); off.State != folderOff || len(off.Issues) != 0 {
		t.Errorf("context off: %+v", off)
	}
	if response := send(e, "POST", "/api/folders/check", `{"folders":{"snapshot":"move"}}`, nil); response.Code != 400 {
		t.Errorf("a setting that is no folder: %d %s", response.Code, response.Body)
	}
}

func TestFoldersEnvironment(t *testing.T) {
	t.Setenv("NIGHTAGENT_FOLDERS_INBOX", "fixed")
	s := testSettings(t, nil)
	inbox := folderNamed(t, checkDraft(t, idleEngine(t, s), map[string]string{"inbox": "other"}), "inbox")
	if inbox.Environment != "NIGHTAGENT_FOLDERS_INBOX" || inbox.Path != filepath.Join(s.path("share"), "fixed") {
		t.Errorf("the environment wins: %+v", inbox)
	}
}

func TestFoldersReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	for name, mode := range map[string]os.FileMode{"readonly": 0500, "closed": 0} {
		path := filepath.Join(s.path("share"), name)
		must(t, os.Mkdir(path, 0700))
		must(t, os.Chmod(path, mode))
		t.Cleanup(func() { _ = os.Chmod(path, 0700) })
	}
	if r := folderNamed(t, checkDraft(t, e, map[string]string{"inbox": "readonly"}), "inbox"); r.State != folderReadOnly || !strings.Contains(r.problem(), "may not write") {
		t.Errorf("inbox: %+v", r)
	}
	if r := folderNamed(t, checkDraft(t, e, map[string]string{"context": "readonly"}), "context"); r.State != folderReadOnly || len(r.Issues) != 0 {
		t.Errorf("the context is only read: %+v", r)
	}
	if r := folderNamed(t, checkDraft(t, e, map[string]string{"scheduled": "readonly"}), "scheduled"); r.problem() != "" || issueTexts(r, "warning") == "" {
		t.Errorf("recurring prompts can be read: %+v", r)
	}
	if r := folderNamed(t, checkDraft(t, e, map[string]string{"inbox": "closed"}), "inbox"); r.State != folderDenied || !strings.Contains(r.problem(), "may not open") {
		t.Errorf("closed: %+v", r)
	}
	if r := folderNamed(t, checkDraft(t, e, map[string]string{"inbox": "readonly/new"}), "inbox"); r.CanCreate || !strings.Contains(r.problem(), "cannot create it") {
		t.Errorf("a new folder in a read-only one: %+v", r)
	}
}

// A share that does not answer gives its state in time, and holds up no other folder.
func TestFoldersNoAnswer(t *testing.T) {
	limit := folderCheckTime
	t.Cleanup(func() { folderCheckTime = limit })
	folderCheckTime = 50 * time.Millisecond
	stuck, healthy := t.TempDir(), t.TempDir()
	release, blocked := make(chan struct{}), make(chan struct{})
	defer close(release)
	go func() {
		_ = folderChecks.answer(context.Background(), "check "+stuck, func() error { close(blocked); <-release; return nil })
	}()
	<-blocked
	found := make(chan map[string]folderFacts, 1)
	go func() { found <- lookAtFolders(context.Background(), []string{stuck, healthy}) }()
	select {
	case facts := <-found:
		if facts[stuck].state != folderNoAnswer || facts[healthy].state != folderReady {
			t.Errorf("facts: %+v", facts)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the check waits for a share that does not answer")
	}
}

// The rules of the settings resolve links, so they have a time limit too.
func TestFolderRulesNoAnswer(t *testing.T) {
	s := testSettings(t, nil)
	release := make(chan struct{})
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := inRulesTime(ctx, s, func() error { <-release; return nil })
	var issue *scheduleError
	if !errors.As(err, &issue) || issue.Code != "no_answer" {
		t.Errorf("rules that wait for a share: %v", err)
	}
}

// An error stands at the folder that the draft changes, also when the cause is
// a folder that stays, because only changed folders stop a save.
func TestFoldersBlameTheChange(t *testing.T) {
	outside := t.TempDir()
	s := testSettings(t, func(c config) {
		c["folders"]["context"], c["folders"]["inbox"], c["recurring"]["enabled"] = "shared", outside, true
	})
	e := idleEngine(t, s)
	share := s.path("share")
	must(t, os.Symlink(filepath.Join(share, "elsewhere"), filepath.Join(share, "link")))
	must(t, os.Mkdir(filepath.Join(share, "elsewhere"), 0750))
	must(t, os.Symlink(filepath.Join(share, "results"), filepath.Join(share, "alias")))
	for _, c := range []struct{ name, key, value, text string }{
		{"below the shared context", "results", "shared/out", "inside the folder of Shared context"},
		{"recurring prompts below the results, through a link", "scheduled", "alias/jobs", "inside the folder of Results"},
		{"the shared context around another", "context", ".", "itself"},
		{"the Data folder on the inbox", "share", outside, "Inbox uses this folder itself"},
		{"history inside the history in use", "archive", "archive/old", "inside the History folder in use"},
		{"history through a link", "archive", "link", "is a link"},
		{"the shared context through a link", "context", "link", "is a link"},
	} {
		t.Run(c.name, func(t *testing.T) {
			report := folderNamed(t, checkDraft(t, e, map[string]string{c.key: c.value}), c.key)
			if !strings.Contains(report.problem(), c.text) {
				t.Errorf("%s = %q: %+v", c.key, c.value, report)
			}
			if code, body := saveFolders(t, e, map[string]any{c.key: c.value}); code != 400 {
				t.Errorf("the save went through: %d %s", code, body)
			}
		})
	}
}

func TestFoldersSecret(t *testing.T) {
	s := testSettings(t, nil)
	keys := filepath.Join(filepath.Dir(s.file), "keys")
	must(t, os.Mkdir(keys, 0700))
	write(t, filepath.Join(keys, "id"), "x")
	t.Setenv("NIGHTAGENT_SSH_IDENTITY", filepath.Join(keys, "id"))
	e := idleEngine(t, s)
	if r := folderNamed(t, checkDraft(t, e, map[string]string{"inbox": keys}), "inbox"); r.Entries != 0 || !strings.Contains(r.problem(), "holds keys") {
		t.Errorf("a folder with keys: %+v", r)
	}
	if response := send(e, "GET", "/api/fs/dirs?path="+keys, "", nil); response.Code != 403 {
		t.Errorf("browse a folder with keys: %d %s", response.Code, response.Body)
	}
	if view := browse(t, e, filepath.Dir(s.file)); slices.Contains(folderList(view), "keys") {
		t.Errorf("the picker shows the folder with keys: %+v", view)
	}
}

// Until the projects folder is chosen or has the mark, whatever is at its
// default place is not its business, and no other folder hears of it.
func TestFoldersProjectsNotInUse(t *testing.T) {
	s := testSettings(t, func(c config) { c["folders"]["inbox"], c["folders"]["scheduled"] = "projects/in", "projects" })
	e := idleEngine(t, s)
	view := foldersCall(t, e, "GET", "/api/folders", "")
	for _, key := range []string{"share", "inbox", "projects"} {
		if report := folderNamed(t, view, key); strings.Contains(strings.ToLower(fmt.Sprint(report.Issues)), "projects folder") || key == "projects" && (len(report.Issues) != 0 || report.State != folderReady) {
			t.Errorf("%s: %+v", key, report)
		}
	}
	plain := testSettings(t, nil)
	write(t, plain.folder("projects"), "a file")
	if report := folderNamed(t, foldersCall(t, idleEngine(t, plain), "GET", "/api/folders", ""), "projects"); report.State != folderNotFolder || len(report.Issues) != 0 {
		t.Errorf("a file at the default place: %+v", report)
	}
}

func TestFoldersProjectsChosen(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	share, outside := s.path("share"), t.TempDir()
	for _, c := range []struct{ name, projects, other, own, others string }{
		{"inside another", "logs/work", "logs", "inside the folder of NightAgent’s logs", "The projects folder"},
		{"around another", "box", "logs", "The folder of NightAgent’s logs", "inside the projects folder"},
		{"the same", "logs", "logs", "logs uses this folder too", "Projects folder uses this folder too"},
		{"the Data folder", ".", "", "the Data folder itself", ""},
		{"around the Data folder", filepath.Dir(share), "share", "The Data folder", "inside the projects folder"},
	} {
		t.Run(c.name, func(t *testing.T) {
			draft := map[string]string{"projects": c.projects}
			if c.projects == "box" {
				draft["logs"] = "box/logs"
			}
			view := checkDraft(t, e, draft)
			if got := issueTexts(folderNamed(t, view, "projects"), "error"); !strings.Contains(got, c.own) {
				t.Errorf("projects: %q, want %q", got, c.own)
			}
			if c.other != "" {
				if got := issueTexts(folderNamed(t, view, c.other), "error"); !strings.Contains(got, c.others) {
					t.Errorf("%s: %q, want %q", c.other, got, c.others)
				}
			}
			if code, body := saveFolders(t, e, map[string]any{"projects": c.projects, "logs": cmp.Or(draft["logs"], "logs")}); code != 400 {
				t.Errorf("the save went through: %d %s", code, body)
			}
		})
	}
	// What the gate refuses later is refused here already.
	full := t.TempDir()
	write(t, filepath.Join(full, "mine.txt"), "mine")
	if got := issueTexts(folderNamed(t, checkDraft(t, e, map[string]string{"projects": full}), "projects"), "error"); !strings.Contains(got, "is not empty") {
		t.Errorf("a folder with files: %q", got)
	}
	if code, body := saveFolders(t, e, map[string]any{"projects": full}); code != 400 {
		t.Errorf("a folder with files was saved: %d %s", code, body)
	}
	unfinished := t.TempDir()
	write(t, filepath.Join(unfinished, projectsMarkNew), "0123")
	if got := folderNamed(t, checkDraft(t, e, map[string]string{"projects": unfinished}), "projects"); len(got.Issues) != 0 {
		t.Errorf("a folder with only a mark that was not done: %+v", got.Issues)
	}
	write(t, filepath.Join(full, projectsMark), strings.Repeat("a", 32)+"\n")
	if got := folderNamed(t, checkDraft(t, e, map[string]string{"projects": full}), "projects"); len(got.Issues) != 0 {
		t.Errorf("a folder with files and a mark: %+v", got.Issues)
	}
	view := checkDraft(t, e, map[string]string{"projects": outside})
	if report := folderNamed(t, view, "projects"); len(report.Issues) != 0 || report.State != folderReady || view.Problem != "" {
		t.Errorf("a folder elsewhere: %+v, %q", report, view.Problem)
	}
	view = checkDraft(t, e, map[string]string{"projects": "work"})
	want := folderChange{Key: "projects", From: filepath.Join(share, "projects"), To: filepath.Join(share, "work")}
	if report := folderNamed(t, view, "projects"); len(report.Issues) != 0 || report.State != folderMissing || report.CanCreate || len(view.Changes) != 1 || view.Changes[0] != want {
		t.Errorf("a folder that is not there: %+v, changes %+v", report, view.Changes)
	}
	if report := folderNamed(t, checkDraft(t, e, map[string]string{"projects": "/usr/nightagent-test"}), "projects"); !strings.Contains(report.problem(), "cannot create it") {
		t.Errorf("a system folder: %+v", report)
	}
}

// The mark says that the default folder is in use, so nothing may move into it.
func TestFoldersProjectsMarked(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	must(t, os.Mkdir(s.folder("projects"), 0750))
	write(t, filepath.Join(s.folder("projects"), projectsMark), testRootID+"\n")
	if report := folderNamed(t, foldersCall(t, e, "GET", "/api/folders", ""), "projects"); len(report.Issues) != 0 || report.State != folderReady {
		t.Errorf("a marked folder apart from the others: %+v", report)
	}
	for _, value := range []string{"projects/in", "PROJECTS/in"} {
		view := checkDraft(t, e, map[string]string{"inbox": value})
		if inbox, projects := folderNamed(t, view, "inbox"), folderNamed(t, view, "projects"); inbox.problem() == "" || projects.problem() == "" {
			t.Errorf("the inbox at %s: %+v and %+v", value, inbox, projects)
		}
		if code, body := saveFolders(t, e, map[string]any{"inbox": value}); code != 400 || !strings.Contains(body, "inside the projects folder") {
			t.Errorf("the inbox at %s was saved: %d %s", value, code, body)
		}
	}
	if texts := folderTexts(t, s.folder("projects")); len(texts) != 2 {
		t.Errorf("a refused save made something: %v", texts)
	}
	must(t, os.Remove(filepath.Join(s.folder("projects"), projectsMark)))
	must(t, os.Mkdir(filepath.Join(s.folder("projects"), projectsMark), 0700))
	if inbox := folderNamed(t, checkDraft(t, e, map[string]string{"inbox": "projects/in"}), "inbox"); inbox.problem() != "" {
		t.Errorf("a folder with the name of the mark is no mark: %+v", inbox)
	}
}
