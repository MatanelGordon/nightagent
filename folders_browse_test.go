package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func browse(t *testing.T, e *engine, path string) browseView {
	t.Helper()
	response := send(e, "GET", "/api/fs/dirs?path="+url.QueryEscape(path), "", nil)
	if response.Code != 200 {
		t.Fatalf("browse %s: %d %s", path, response.Code, response.Body)
	}
	var view browseView
	must(t, json.Unmarshal(response.Body.Bytes(), &view))
	return view
}

func folderList(view browseView) []string {
	names := []string{}
	for _, folder := range view.Folders {
		names = append(names, folder.Name)
	}
	return names
}

func makeFolder(e *engine, path string) (int, string) {
	b, _ := json.Marshal(map[string]string{"path": path})
	response := send(e, "POST", "/api/fs/dirs", string(b), nil)
	return response.Code, response.Body.String()
}

// outsideFolder is a folder that the picker does not open. t.TempDir is none when TMPDIR is below the home folder, as
// in the development archive.
func outsideFolder(t *testing.T) string {
	t.Helper()
	folder, err := os.MkdirTemp("/tmp", "nightagent-outside-")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	return folder
}

func TestBrowseFolders(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	share, outside := s.path("share"), outsideFolder(t)
	root := filepath.Join(share, "tree")
	for _, name := range []string{"b", "a", ".hidden"} {
		must(t, os.MkdirAll(filepath.Join(root, name), 0700))
	}
	write(t, filepath.Join(root, "secret.txt"), "x")
	must(t, os.Symlink(outside, filepath.Join(root, "out")))
	must(t, os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "in")))

	view := browse(t, e, root)
	if got := folderList(view); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("folders: %v", got)
	}
	if !view.Writable || view.Place != share || view.Path != root || view.Folders[0].Path != filepath.Join(root, "a") {
		t.Errorf("view: %+v", view)
	}
	if got := browse(t, e, ""); got.Path != share || got.Places[0].Name != "Data folder" {
		t.Errorf("no path is the Data folder: %+v", got)
	}
	if got := browse(t, e, filepath.Join(root, "a", "not", "yet")); got.Path != filepath.Join(root, "a") {
		t.Errorf("the nearest folder: %+v", got)
	}
	if got := browse(t, e, filepath.Join(root, "in")); got.Path != filepath.Join(root, "a") {
		t.Errorf("a link inside a place opens the real folder: %+v", got)
	}
	for name, path := range map[string]string{
		"a link that leads out": filepath.Join(root, "out"),
		"a hidden folder":       filepath.Join(root, ".hidden"),
		"a system folder":       "/etc",
		"the root":              "/",
		"out with dots":         share + strings.Repeat("/..", 40) + "/etc",
		"a relative path":       "tree",
		"a zero byte":           share + "\x00",
	} {
		response := send(e, "GET", "/api/fs/dirs?path="+url.QueryEscape(path), "", nil)
		if response.Code != 403 && response.Code != 400 || strings.Contains(response.Body.String(), "passwd") {
			t.Errorf("%s: %d %s", name, response.Code, response.Body)
		}
	}
	if response := send(e, "GET", "/api/fs/dirs?path="+url.QueryEscape(filepath.Join(root, "secret.txt")), "", nil); response.Code != 409 {
		t.Errorf("a file: %d %s", response.Code, response.Body)
	}
}

func TestBrowseManyFolders(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	root := filepath.Join(s.path("share"), "many")
	for i := range browseShown + 1 {
		must(t, os.MkdirAll(filepath.Join(root, "f"+strconv.Itoa(i)), 0700))
	}
	if view := browse(t, e, root); len(view.Folders) != browseShown || !view.More {
		t.Errorf("%d folders, more %v", len(view.Folders), view.More)
	}
}

func TestCreateFolder(t *testing.T) {
	s := testSettings(t, nil)
	e := idleEngine(t, s)
	share, outside := s.path("share"), outsideFolder(t)
	must(t, os.Symlink(outside, filepath.Join(share, "out")))
	write(t, filepath.Join(share, "file"), "x")
	path := filepath.Join(share, "new", "deeper")
	if code, body := makeFolder(e, path); code != 201 || !strings.Contains(body, path) {
		t.Fatalf("create: %d %s", code, body)
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Errorf("created: %v", err)
	}
	for name, c := range map[string]struct {
		path string
		code int
	}{
		"it exists":             {path, 409},
		"a file is there":       {filepath.Join(share, "file"), 409},
		"below a file":          {filepath.Join(share, "file", "x"), 409},
		"through a link out":    {filepath.Join(share, "out", "x"), 403},
		"a hidden name":         {filepath.Join(share, ".x"), 403},
		"a system folder":       {"/usr/nightagent-test", 403},
		"outside with dots":     {share + strings.Repeat("/..", 40) + "/etc/nightagent-test", 403},
		"a relative path":       {"x", 400},
		"a control character":   {share + "/a\nb", 403},
		"no path":               {"", 400},
		"inside a hidden place": {filepath.Join(share, ".x", "y"), 403},
	} {
		if code, body := makeFolder(e, c.path); code != c.code {
			t.Errorf("%s: %d %s, want %d", name, code, body, c.code)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("the folder outside: %v %v", entries, err)
	}
}

func TestFoldersRoutes(t *testing.T) {
	e := idleEngine(t, testSettings(t, func(c config) { c["server"]["username"], c["server"]["password"] = "night", "browse-password" }))
	for _, target := range []string{"/api/folders", "/api/fs/dirs", "/api/history/storage"} {
		if response := send(e, "GET", target, "", nil); response.Code != 401 {
			t.Errorf("%s without a login: %d", target, response.Code)
		}
	}
	open := idleEngine(t, testSettings(t, nil))
	for _, c := range [][2]string{{"DELETE", "/api/fs/dirs"}, {"GET", "/api/fs"}, {"GET", "/api/fs/files"}, {"PUT", "/api/folders"}, {"GET", "/api/folders/check"}} {
		if response := send(open, c[0], c[1], "{}", nil); response.Code != 404 {
			t.Errorf("%s %s: %d", c[0], c[1], response.Code)
		}
	}
}
