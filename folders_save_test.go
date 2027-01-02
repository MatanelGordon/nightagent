package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func saveFolders(t *testing.T, e *engine, folders map[string]any) (int, string) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"folders": folders})
	must(t, err)
	response := send(e, "PUT", "/api/settings", string(b), nil)
	return response.Code, response.Body.String()
}

func TestSaveFolders(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	share := s.path("share")
	write(t, filepath.Join(share, "file"), "x")

	for name, c := range map[string]struct{ key, value, text string }{
		"a file":                {"inbox", "file", "is a file"},
		"the folder of another": {"archive", "results", "Results uses this folder too"},
		"a system folder":       {"inbox", "/usr/nightagent-test", "cannot create it"},
	} {
		code, body := saveFolders(t, e, map[string]any{c.key: c.value})
		if code != 400 || !strings.Contains(body, "folders."+c.key+": ") || !strings.Contains(body, c.text) {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if _, err := os.Stat(s.file); err == nil {
		t.Error("a refused save wrote the settings file")
	}

	if code, body := saveFolders(t, e, map[string]any{"inbox": "todo", "results": "out/results"}); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	for _, name := range []string{"todo", "out/results"} {
		if info, err := os.Stat(filepath.Join(share, name)); err != nil || !info.IsDir() {
			t.Errorf("%s was not created: %v", name, err)
		}
	}
	inbox := folderNamed(t, foldersCall(t, e, "GET", "/api/folders", ""), "inbox")
	if inbox.Path != filepath.Join(share, "todo") || inbox.InUse != filepath.Join(share, "inbox") {
		t.Errorf("until the restart the old folder is in use: %+v", inbox)
	}
	next, err := loadSettings(s.file)
	must(t, err)
	if next.folder("inbox") != filepath.Join(share, "todo") {
		t.Errorf("after the restart: %s", next.folder("inbox"))
	}
}

// A new Data folder and everything in it is made by one save.
func TestSaveDataFolder(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	data := filepath.Join(filepath.Dir(s.file), "disk", "nightagent")
	if code, body := saveFolders(t, e, map[string]any{"share": data}); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	for _, key := range []string{"inbox", "results", "responses", "archive", "scheduled", "logs"} {
		if _, err := os.Stat(filepath.Join(data, s.str("folders", key))); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
}

// A save names the projects folder and does not make it.
func TestSaveProjectsFolder(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	code, body := saveFolders(t, e, map[string]any{"projects": "a/work"})
	if code != 200 || !strings.Contains(body, `"restart_required":true`) {
		t.Fatalf("save: %d %s", code, body)
	}
	for _, name := range []string{"a", "projects"} {
		if _, err := os.Lstat(filepath.Join(s.path("share"), name)); !os.IsNotExist(err) {
			t.Errorf("the save made %s: %v", name, err)
		}
	}
	report := folderNamed(t, foldersCall(t, e, "GET", "/api/folders", ""), "projects")
	if report.Path != filepath.Join(s.path("share"), "a", "work") || report.InUse != filepath.Join(s.path("share"), "projects") {
		t.Errorf("until the restart the old folder is in use: %+v", report)
	}
	next, err := loadSettings(s.file)
	must(t, err)
	if next.str("folders", "projects") != "a/work" {
		t.Errorf("after the restart: %s", next.str("folders", "projects"))
	}
}

// The projects folder follows the Data folder, but a save never makes it, and
// says that it moves only when there is one.
func TestMoveDataFolderWithProjects(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	data := filepath.Join(filepath.Dir(s.file), "disk")
	isProjects := func(change folderChange) bool { return change.Key == "projects" }
	if changes := checkDraft(t, e, map[string]string{"share": data}).Changes; slices.ContainsFunc(changes, isProjects) {
		t.Errorf("a projects folder that is not there moves: %+v", changes)
	}
	must(t, os.MkdirAll(filepath.Join(s.folder("projects"), "shop"), 0750))
	changes := checkDraft(t, e, map[string]string{"share": data}).Changes
	want := folderChange{Key: "projects", From: s.folder("projects"), To: filepath.Join(data, "projects"), Follows: true, Stays: 1}
	if i := slices.IndexFunc(changes, isProjects); i < 0 || changes[i] != want {
		t.Errorf("the changes are %+v, want %+v", changes, want)
	}
	if code, body := saveFolders(t, e, map[string]any{"share": data}); code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	if _, err := os.Lstat(filepath.Join(data, "projects")); !os.IsNotExist(err) {
		t.Errorf("the save made the projects folder: %v", err)
	}
}

// A folder that was already wrong does not stop a save of something else, and
// a save that is refused for another reason creates nothing.
func TestSaveOtherSettingsWithBadFolder(t *testing.T) {
	s := testSettings(t, func(c config) { c["folders"]["logs"] = "results/logs" })
	e := idleEngine(t, s)
	must(t, os.RemoveAll(s.folder("scheduled")))
	write(t, s.folder("scheduled"), "a file")
	if response := send(e, "PUT", "/api/settings", `{"budget":{"max_retries":4},"folders":{"scheduled":"scheduled","snapshot":"move"}}`, nil); response.Code != 200 {
		t.Errorf("save something else: %d %s", response.Code, response.Body)
	}
	if response := send(e, "PUT", "/api/settings", `{"folders":{"inbox":"never"},"schedule":{"timezone":"Nowhere/Land"}}`, nil); response.Code != 400 {
		t.Errorf("a wrong time zone: %d %s", response.Code, response.Body)
	}
	if _, err := os.Stat(filepath.Join(s.path("share"), "never")); err == nil {
		t.Error("a refused save created a folder")
	}
}

// A request that is refused for another reason creates no folder.
func TestRefusedSaveCreatesNothing(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	for name, body := range map[string]string{
		"a locked setting": `{"folders":{"inbox":"todo"},"recurring":{"scripts_enabled":` + strconv.FormatBool(!s.flag("recurring", "scripts_enabled")) + `}}`,
		"an old name":      `{"folders":{"inbox":"todo"},"claude":{"model":"a"},"harness":{"model":"b"}}`,
		"a folder in use":  `{"folders":{"inbox":"todo","context":"inbox"}}`,
		"a wrong value":    `{"folders":{"inbox":"todo"},"history":{"keep_days":-1}}`,
	} {
		if response := send(e, "PUT", "/api/settings", body, nil); response.Code != 400 {
			t.Errorf("%s: %d %s", name, response.Code, response.Body)
		}
		if _, err := os.Stat(filepath.Join(s.path("share"), "todo")); err == nil {
			t.Fatalf("%s: the folder was created", name)
		}
	}
}

// Two saves that are fine by themselves could give two folders the same path, so
// each checks and saves while no other can.
func TestSaveFoldersOneAtATime(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	points, checks := mountPoints, 0
	t.Cleanup(func() { mountPoints = points })
	mountPoints = func() []mountPoint {
		checks++
		if e.folderSaves.TryLock() {
			e.folderSaves.Unlock()
			t.Error("another save could begin during the check")
		}
		return points()
	}
	if code, body := saveFolders(t, e, map[string]any{"inbox": "todo"}); code != 200 || checks == 0 {
		t.Errorf("save: %d %s, %d checks", code, body, checks)
	}
	for _, body := range []string{`{"folders":{"archive":"todo"}}`, `{"folders":1}`, `{"history":{"keep_days":3}}`} {
		mountPoints = points
		send(e, "PUT", "/api/settings", body, nil)
		if !e.folderSaves.TryLock() {
			t.Fatalf("%s: the next save would wait for ever", body)
		}
		e.folderSaves.Unlock()
	}
}

// The page names a rule by the names that it shows.
func TestFolderRuleInUse(t *testing.T) {
	s := testSettings(t, nil)
	view := checkDraft(t, idleEngine(t, s), map[string]string{"inbox": "todo", "context": "inbox"})
	if view.Problem != "Shared context must be separate from Inbox, with the values that are in use until the restart" {
		t.Errorf("problem: %q", view.Problem)
	}
}

// In a container whose Data folder is not on a volume, a save does not choose
// one more folder that is lost with the container.
func TestSaveFolderOutsideVolume(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	volume := t.TempDir()
	inContainer(t, mountPoint{Path: volume, Root: "/", Type: "ext4"})
	volumesInTemp(t)
	if code, body := saveFolders(t, e, map[string]any{"inbox": "todo"}); code != 400 || !strings.Contains(body, "not on a volume") {
		t.Errorf("a folder outside: %d %s", code, body)
	}
	if code, body := saveFolders(t, e, map[string]any{"inbox": filepath.Join(volume, "inbox")}); code != 200 {
		t.Errorf("a folder on the volume: %d %s", code, body)
	}
}

// A save from a stale tab, or one that would leave the chain without a weekday,
// is refused before a folder is made.
func TestSaveWithTagCreatesNothingWhenRefused(t *testing.T) {
	s := testSettings(t, func(c config) { c["schedule"]["days"] = []string{"Monday"} })
	e := idleEngine(t, s)
	todo := filepath.Join(s.path("share"), "todo")
	tag := settingsTag(t, e)
	put := func(tag, body string) (int, string) {
		response := send(e, http.MethodPut, "/api/settings", body, func(r *http.Request) { r.Header.Set("If-Match", tag) })
		return response.Code, response.Body.String()
	}
	if code, body := put(tag, `{"budget":{"max_retries":4}}`); code != http.StatusOK {
		t.Fatalf("the first tab: %d %s", code, body)
	}
	if code, body := put(tag, `{"folders":{"inbox":"todo"}}`); code != http.StatusPreconditionFailed || !strings.Contains(body, "settings_changed") {
		t.Errorf("the stale tab: %d %s", code, body)
	}
	e.mu.Lock()
	e.queue.Entries = []queueEntry{{ID: "q1", Name: "plan.md", Chain: "1"}}
	e.mu.Unlock()
	if code, body := put(settingsTag(t, e), `{"folders":{"inbox":"todo"},"schedule":{"days":[]}}`); code != http.StatusConflict || !strings.Contains(body, "queue_waiting") {
		t.Errorf("without a weekday: %d %s", code, body)
	}
	if _, err := os.Stat(todo); err == nil {
		t.Error("a refused save created the folder")
	}
}
