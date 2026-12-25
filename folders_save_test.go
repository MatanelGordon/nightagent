package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
