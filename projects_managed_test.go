package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

const testRootID = "0123456789abcdef0123456789abcdef"

// exactTree is everything at and below path, with its mode, its time and what
// it holds. A link is not followed, and a pipe is not opened.
func exactTree(t *testing.T, path string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	must(t, filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		holds := ""
		switch {
		case info.Mode().IsRegular():
			holds = string(mustRead(t, name))
		case info.Mode()&fs.ModeSymlink != 0:
			holds, err = os.Readlink(name)
		}
		tree[name] = fmt.Sprintf("%v %v %q", info.Mode(), info.ModTime(), holds)
		return err
	}))
	return tree
}

// wantRootRefused fails unless err is the answer that the projects folder
// cannot be used, with its path and part in the message, and no system text.
func wantRootRefused(t *testing.T, s *settings, root *os.Root, err error, part string) {
	t.Helper()
	var issue *scheduleError
	if root != nil || !errors.As(err, &issue) || issue.Code != "root_unavailable" || issue.Status != http.StatusServiceUnavailable {
		t.Fatalf("root %v, error %v, want root_unavailable", root, err)
	}
	for _, text := range []string{s.folder("projects"), part, "NightAgent makes and deletes nothing there."} {
		if !strings.Contains(issue.Message, text) {
			t.Errorf("the message %q does not have %q", issue.Message, text)
		}
	}
	if strings.Contains(issue.Message, "no such file") || strings.Contains(issue.Message, "openat") {
		t.Errorf("the message has the text of the system: %q", issue.Message)
	}
}

// soon fails when do waits for something, as the open of a pipe does.
func soon(t *testing.T, do func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); do() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the look at the projects folder does not end")
	}
}

func TestManagedRoot(t *testing.T) {
	empty := projectsDisk{Version: projectsVersion, Projects: []project{}}
	mark := func(s *settings) string { return filepath.Join(s.folder("projects"), projectsMark) }

	t.Run("first use", func(t *testing.T) {
		s := quietSettings(t, nil)
		before := projectsDisk{Version: projectsVersion, Projects: []project{newProject("shop", "Shop", "/srv/shop", time.Now())}}
		root, disk, err := managedRoot(s, nil, before)
		must(t, err)
		defer func() { _ = root.Close() }()
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(disk.RootID) || len(disk.Projects) != 1 || disk.Version != projectsVersion || before.RootID != "" {
			t.Fatalf("the list is %+v", disk)
		}
		info, err := os.Lstat(mark(s))
		must(t, err)
		if info.Mode() != 0600 || string(mustRead(t, mark(s))) != disk.RootID+"\n" {
			t.Errorf("the mark has the mode %v and holds %q", info.Mode(), mustRead(t, mark(s)))
		}
		if _, err := root.Lstat(projectsMark); err != nil {
			t.Errorf("the root is not the projects folder: %v", err)
		}
		if info, err := os.Stat(s.folder("projects")); err != nil || info.Mode().Perm()&^0750 != 0 {
			t.Errorf("the folder: %v, %v", info, err)
		}
		tree := exactTree(t, s.path("share"))
		if len(folderTexts(t, s.folder("projects"))) != 2 {
			t.Errorf("more than the mark is in the folder: %v", folderTexts(t, s.folder("projects")))
		}
		again, err := openManagedRoot(s, disk)
		must(t, err)
		must(t, again.Close())
		again, same, err := managedRoot(s, nil, disk)
		must(t, err)
		must(t, again.Close())
		if same.RootID != disk.RootID {
			t.Errorf("the id changed to %s", same.RootID)
		}
		if after := exactTree(t, s.path("share")); !maps.Equal(tree, after) {
			t.Errorf("a later call changed %v to %v", tree, after)
		}
		_, other, err := managedRoot(quietSettings(t, nil), nil, empty)
		if err != nil || other.RootID == disk.RootID {
			t.Errorf("another folder has the id %q, %v", other.RootID, err)
		}
	})

	for name, c := range map[string]struct {
		files map[string]string
		id    string // "" is a new one
	}{
		"an empty folder":             {nil, ""},
		"only a mark":                 {map[string]string{projectsMark: testRootID + "\n"}, testRootID},
		"a mark that was not done":    {map[string]string{projectsMarkNew: "0123"}, ""},
		"a mark and one not done":     {map[string]string{projectsMark: testRootID + "\n", projectsMarkNew: "0123"}, testRootID},
		"a whole mark under .new too": {map[string]string{projectsMarkNew: testRootID + "\n"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			must(t, os.Mkdir(s.folder("projects"), 0750))
			for file, text := range c.files {
				write(t, filepath.Join(s.folder("projects"), file), text)
			}
			root, disk, err := managedRoot(s, nil, empty)
			must(t, err)
			must(t, root.Close())
			if c.id != "" && disk.RootID != c.id || c.id == "" && disk.RootID == testRootID {
				t.Errorf("the id is %s, want %q", disk.RootID, c.id)
			}
			if got := string(mustRead(t, mark(s))); got != disk.RootID+"\n" {
				t.Errorf("the mark holds %q, the list %s", got, disk.RootID)
			}
		})
	}

	t.Run("a link under .new is not followed", func(t *testing.T) {
		s := quietSettings(t, nil)
		outside := filepath.Join(t.TempDir(), "outside")
		write(t, outside, "mine")
		must(t, os.Mkdir(s.folder("projects"), 0750))
		must(t, os.Symlink(outside, filepath.Join(s.folder("projects"), projectsMarkNew)))
		root, _, err := managedRoot(s, nil, empty)
		must(t, err)
		must(t, root.Close())
		if info, err := os.Lstat(mark(s)); err != nil || !info.Mode().IsRegular() || string(mustRead(t, outside)) != "mine" {
			t.Errorf("the mark is %v, %v, and the other file holds %q", info, err, mustRead(t, outside))
		}
	})

	for name, c := range map[string]struct {
		prepare func(t *testing.T, folder string)
		part    string
	}{
		"not empty":                {func(t *testing.T, folder string) { write(t, filepath.Join(folder, "mine.txt"), "mine") }, "not empty"},
		"a hidden file":            {func(t *testing.T, folder string) { write(t, filepath.Join(folder, ".mine"), "mine") }, "not empty"},
		"a mark with other files":  {func(t *testing.T, folder string) { markAnd(t, folder, 1) }, "another NightAgent"},
		"a mark with many folders": {func(t *testing.T, folder string) { markAnd(t, folder, 50) }, "another NightAgent"},
		"a damaged mark alone":     {func(t *testing.T, folder string) { write(t, filepath.Join(folder, projectsMark), "no") }, "damaged"},
		"a file in its place": {func(t *testing.T, folder string) {
			must(t, os.Remove(folder))
			write(t, folder, "mine")
		}, "is a file"},
		"a pipe in its place": {func(t *testing.T, folder string) {
			must(t, os.Remove(folder))
			must(t, syscall.Mkfifo(folder, 0600))
		}, "is a file"},
		"a link to nothing": {func(t *testing.T, folder string) {
			must(t, os.Remove(folder))
			must(t, os.Symlink(folder+"-gone", folder))
		}, "link to nothing"},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			must(t, os.Mkdir(s.folder("projects"), 0750))
			c.prepare(t, s.folder("projects"))
			before := exactTree(t, s.path("share"))
			var root *os.Root
			var disk projectsDisk
			var err error
			soon(t, func() { root, disk, err = managedRoot(s, nil, empty) })
			wantRootRefused(t, s, root, err, c.part)
			if disk.RootID != "" {
				t.Errorf("a refused folder gave the id %s", disk.RootID)
			}
			if after := exactTree(t, s.path("share")); !maps.Equal(before, after) {
				t.Errorf("a refused call changed %v to %v", before, after)
			}
		})
	}

	for name, mode := range map[string]os.FileMode{"closed": 0, "read-only": 0500} {
		t.Run(name, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root opens everything")
			}
			s := quietSettings(t, nil)
			must(t, os.Mkdir(s.folder("projects"), mode))
			t.Cleanup(func() { _ = os.Chmod(s.folder("projects"), 0700) })
			root, _, err := managedRoot(s, nil, empty)
			wantRootRefused(t, s, root, err, "NightAgent runs as "+serviceAccount())
		})
	}
}

// A mark that appears between the look and the write can be in a list already,
// so it stays, on a file system with second names and on one without.
func TestManagedRootFirstMark(t *testing.T) {
	empty := projectsDisk{Version: projectsVersion}
	link := linkMark
	t.Cleanup(func() { linkMark = link })
	for name, c := range map[string]struct {
		fail    error // of the link
		appears bool
	}{
		"another mark appears":               {nil, true},
		"another mark appears without links": {syscall.EPERM, true},
		"a file system without links":        {syscall.EPERM, false},
		"a file system that knows no links":  {syscall.ENOTSUP, false},
		"a file system with links":           {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			linkMark = func(root *os.Root) error {
				if c.appears {
					write(t, filepath.Join(s.folder("projects"), projectsMark), testRootID+"\n")
				}
				if c.fail != nil {
					return &os.LinkError{Op: "link", Err: c.fail}
				}
				return link(root)
			}
			root, disk, err := managedRoot(s, nil, empty)
			must(t, err)
			must(t, root.Close())
			if (disk.RootID == testRootID) != c.appears {
				t.Errorf("the id is %s", disk.RootID)
			}
			if got := folderTexts(t, s.folder("projects"))[projectsMark]; got != disk.RootID+"\n" {
				t.Errorf("the mark holds %q, the list %s", got, disk.RootID)
			}
		})
	}
	t.Run("a full disk", func(t *testing.T) {
		s := quietSettings(t, nil)
		linkMark = func(*os.Root) error { return &os.LinkError{Op: "link", Err: syscall.ENOSPC} }
		root, _, err := managedRoot(s, nil, empty)
		wantRootRefused(t, s, root, err, "no space left")
	})
	t.Run("a mark that fails leaves nothing", func(t *testing.T) {
		s := quietSettings(t, nil)
		linkMark = func(*os.Root) error { return &os.LinkError{Op: "link", Err: syscall.ENOSPC} }
		if _, _, err := managedRoot(s, nil, empty); err == nil {
			t.Fatal("the full disk was not seen")
		}
		if files, err := os.ReadDir(s.folder("projects")); err != nil || len(files) != 0 {
			t.Errorf("the folder has %v, %v", files, err)
		}
	})
	t.Run("many first calls", func(t *testing.T) {
		linkMark = link
		s := quietSettings(t, nil)
		ids := make(chan string, 8)
		for range cap(ids) {
			go func() {
				root, disk, err := managedRoot(s, nil, empty)
				if err == nil {
					err = root.Close()
				}
				if err != nil {
					t.Error(err)
				}
				ids <- disk.RootID
			}()
		}
		first := <-ids
		for range cap(ids) - 1 {
			if id := <-ids; id != first || id == "" {
				t.Errorf("two first calls gave the ids %q and %q", first, id)
			}
		}
	})
}

// The folder is compared with the folders of projects that NightAgent did not
// make, and every link counts, also one that answers late.
func TestManagedRootApart(t *testing.T) {
	mine := func(path, state string, managed bool) projectsDisk {
		p := newProject("shop", "Shop", path, time.Now())
		p.State, p.Managed = state, managed
		return projectsDisk{Version: projectsVersion, Projects: []project{p}}
	}
	for name, c := range map[string]struct {
		place, state string // of the project, from the projects folder
		managed      bool
		refused      bool
	}{
		"the folder of a project":         {".", projectActive, false, true},
		"inside the folder of a project":  {"..", projectActive, false, true},
		"around the folder of a project":  {"in", projectActive, false, true},
		"beside the folder of a project":  {"../shop", projectActive, false, false},
		"the folder of a removed project": {".", projectStateRemoved, false, false},
		"a project that NightAgent made":  {"shop/work", projectActive, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, func(c config) {
				c["folders"]["projects"] = filepath.Join(resolvedFolder(t.TempDir()), "code", "managed")
			})
			folder := s.folder("projects")
			must(t, os.MkdirAll(folder, 0750))
			disk := mine(filepath.Join(folder, c.place), c.state, c.managed)
			root, _, err := managedRoot(s, nil, disk)
			if !c.refused {
				must(t, err)
				must(t, root.Close())
				return
			}
			wantRootRefused(t, s, root, err, "the folder of the project Shop")
			write(t, filepath.Join(folder, projectsMark), testRootID+"\n")
			disk.RootID = testRootID
			root, err = openManagedRoot(s, disk)
			wantRootRefused(t, s, root, err, "the folder of the project Shop")
		})
	}
	t.Run("a link that the settings could not follow", func(t *testing.T) {
		base := resolvedFolder(t.TempDir())
		inbox, alias := filepath.Join(base, "drop"), filepath.Join(base, "code")
		must(t, os.MkdirAll(filepath.Join(inbox, "code"), 0750))
		must(t, os.Symlink(filepath.Join(inbox, "code"), alias))
		release := make(chan struct{})
		defer close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_ = folderWork.answer(ctx, "resolve "+alias, func() error { <-release; return nil })
		s := quietSettings(t, func(c config) { c["folders"]["projects"], c["folders"]["inbox"] = alias, inbox })
		root, _, err := managedRoot(s, nil, projectsDisk{Version: projectsVersion})
		wantRootRefused(t, s, root, err, "must be separate from folders.inbox")
		if files, err := os.ReadDir(filepath.Join(inbox, "code")); err != nil || len(files) != 0 {
			t.Errorf("the inbox got %v, %v", files, err)
		}
	})
	t.Run("a path that changed after the check", func(t *testing.T) {
		base := resolvedFolder(t.TempDir())
		must(t, os.Mkdir(filepath.Join(base, "one"), 0750))
		must(t, os.Mkdir(filepath.Join(base, "two"), 0750))
		must(t, os.Symlink(filepath.Join(base, "two"), filepath.Join(base, "code")))
		if root, err := openRootFolder(filepath.Join(base, "code"), filepath.Join(base, "one")); root != nil || !errors.Is(err, errRootMoved) {
			t.Errorf("root %v, error %v", root, err)
		}
	})
}

// The id is never replaced, so the first use must not mark a folder that the
// next restart leaves.
func TestManagedRootPending(t *testing.T) {
	s := quietSettings(t, nil)
	with := func(folders map[string]any) *settings {
		stored := cloneConfig(s.stored)
		for key, value := range folders {
			stored["folders"][key] = value
		}
		next, err := effective(s.file, stored)
		must(t, err)
		return next
	}
	empty := projectsDisk{Version: projectsVersion}
	for part, folders := range map[string]map[string]any{
		"Restart NightAgent first":            {"projects": filepath.Join(t.TempDir(), "code")},
		"must be separate from folders.inbox": {"inbox": "projects/in"},
	} {
		root, disk, err := managedRoot(s, with(folders), empty)
		wantRootRefused(t, s, root, err, part)
		if _, err := os.Lstat(s.folder("projects")); disk.RootID != "" || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the id %q, the folder %v", part, disk.RootID, err)
		}
	}
	root, disk, err := managedRoot(s, with(map[string]any{"run_id_format": "20060102"}), empty)
	must(t, err)
	must(t, root.Close())
	// With an id the folder in use stays usable until the restart.
	root, _, err = managedRoot(s, with(map[string]any{"projects": filepath.Join(t.TempDir(), "code")}), disk)
	must(t, err)
	must(t, root.Close())
}

// A source cannot be put in the default folder once NightAgent uses it.
func TestProjectsFolderMarkedSource(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, "sources:\n  - id: team\n    kind: folder\n    path: share\n    inbox: projects/web-shop/work\n")
	if _, err := loadSettings(file); err != nil {
		t.Fatalf("a default folder that is not in use refuses a source: %v", err)
	}
	folder := filepath.Join(filepath.Dir(file), "share", "projects")
	must(t, os.MkdirAll(folder, 0750))
	write(t, filepath.Join(folder, projectsMark), testRootID+"\n")
	if _, err := loadSettings(file); err == nil || !strings.HasPrefix(err.Error(), "sources.team.inbox must be separate from folders.projects") {
		t.Errorf("error = %v", err)
	}
}

// markAnd makes a good mark and folders beside it.
func markAnd(t *testing.T, folder string, folders int) {
	t.Helper()
	write(t, filepath.Join(folder, projectsMark), testRootID+"\n")
	for i := range folders {
		must(t, os.Mkdir(filepath.Join(folder, fmt.Sprintf("shop-%d", i)), 0750))
	}
}

// With an id in the list only the folder with that mark is opened, and nothing
// is made, changed or deleted in another one.
func TestManagedRootMark(t *testing.T) {
	holds := func(text string) func(*testing.T, string) {
		return func(t *testing.T, mark string) { write(t, mark, text) }
	}
	for name, c := range map[string]struct {
		prepare func(t *testing.T, mark string) // the folder is there, and has a project
		part    string
	}{
		"missing":            {func(*testing.T, string) {}, "no hidden file"},
		"only one not done":  {func(t *testing.T, mark string) { write(t, mark+".new", testRootID+"\n") }, "no hidden file"},
		"another id":         {holds(strings.Repeat("a", 32) + "\n"), "another ID"},
		"empty":              {holds(""), "damaged"},
		"short":              {holds(testRootID[1:] + "\n"), "damaged"},
		"too long":           {holds(testRootID + "0\n"), "damaged"},
		"much too long":      {holds(testRootID + "\n" + strings.Repeat("x", 100)), "damaged"},
		"capitals":           {holds(strings.ToUpper(testRootID) + "\n"), "damaged"},
		"no newline":         {holds(testRootID), "damaged"},
		"two newlines":       {holds(testRootID + "\n\n"), "damaged"},
		"a Windows line end": {holds(testRootID + "\r\n"), "damaged"},
		"a folder":           {func(t *testing.T, mark string) { must(t, os.Mkdir(mark, 0700)) }, "damaged"},
		"a pipe":             {func(t *testing.T, mark string) { must(t, syscall.Mkfifo(mark, 0600)) }, "damaged"},
		"a link to a good one": {func(t *testing.T, mark string) {
			write(t, mark+"-real", testRootID+"\n")
			must(t, os.Symlink(filepath.Base(mark)+"-real", mark))
		}, "damaged"},
		"the folder is gone": {func(t *testing.T, mark string) { must(t, os.RemoveAll(filepath.Dir(mark))) }, "does not exist"},
		"an empty folder, as below a disk that is not mounted": {func(t *testing.T, mark string) {
			must(t, os.RemoveAll(filepath.Dir(mark)))
			must(t, os.Mkdir(filepath.Dir(mark), 0750))
		}, "no hidden file"},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			folder := s.folder("projects")
			must(t, os.MkdirAll(filepath.Join(folder, "shop", "work"), 0750))
			c.prepare(t, filepath.Join(folder, projectsMark))
			before := exactTree(t, s.path("share"))
			var root *os.Root
			var disk projectsDisk
			var err error
			soon(t, func() { root, err = openManagedRoot(s, projectsDisk{Version: projectsVersion, RootID: testRootID}) })
			wantRootRefused(t, s, root, err, c.part)
			wantRootRefused(t, s, root, err, "Check that the disk is mounted")
			soon(t, func() {
				root, disk, err = managedRoot(s, nil, projectsDisk{Version: projectsVersion, RootID: testRootID, Projects: []project{}})
			})
			wantRootRefused(t, s, root, err, c.part)
			if disk.RootID != testRootID {
				t.Errorf("the id of the list became %q", disk.RootID)
			}
			if after := exactTree(t, s.path("share")); !maps.Equal(before, after) {
				t.Errorf("a refused call changed %v to %v", before, after)
			}
		})
	}
	t.Run("no id in the list", func(t *testing.T) {
		empty := projectsDisk{Version: projectsVersion}
		s := quietSettings(t, nil)
		must(t, os.Mkdir(s.folder("projects"), 0750))
		write(t, filepath.Join(s.folder("projects"), projectsMark), testRootID+"\n")
		root, err := openManagedRoot(s, empty)
		wantRootRefused(t, s, root, err, "another ID")
	})
}

func TestProjectsFolderApart(t *testing.T) {
	base := resolvedFolder(t.TempDir())
	for _, dir := range []string{"conf/share/inbox", "disk/data/inbox", "vault/keys", "else"} {
		must(t, os.MkdirAll(filepath.Join(base, dir), 0750))
	}
	must(t, os.Symlink(filepath.Join(base, "conf/share/inbox"), filepath.Join(base, "conf/share/alias")))
	must(t, os.Symlink(filepath.Join(base, "conf/share/store/deep"), filepath.Join(base, "conf/share/results-link")))
	must(t, os.MkdirAll(filepath.Join(base, "conf/share/store/deep"), 0750))
	t.Setenv("NIGHTAGENT_SSH_IDENTITY", filepath.Join(base, "vault/keys/id"))
	file := filepath.Join(base, "conf", "nightagent.yaml")
	try := func(folders map[string]string) error {
		c := defaults()
		for key, value := range folders {
			c["folders"][key] = value
		}
		_, err := effective(file, c)
		return err
	}

	type row struct {
		name    string
		folders map[string]string
		want    string // "" is allowed
	}
	rows := []row{
		{"inside, through a link", map[string]string{"projects": "alias/work"}, "must be separate from folders.inbox"},
		{"around, through a link", map[string]string{"projects": "store", "results": "results-link"}, "must be separate from folders.results"},
		{"other capitals", map[string]string{"projects": "INBOX/work"}, "must be separate from folders.inbox"},
		{"the Data folder", map[string]string{"projects": "."}, "must be a folder of its own, not folders.share"},
		{"around the Data folder", map[string]string{"share": filepath.Join(base, "disk/data"), "projects": filepath.Join(base, "disk")}, "must be a folder of its own, not folders.share"},
		{"the configuration folder", map[string]string{"share": filepath.Join(base, "disk/data"), "projects": filepath.Join(base, "conf")}, "must not be the folder of the configuration file"},
		{"empty", map[string]string{"projects": ""}, "must name a folder"},
		{"a folder with keys", map[string]string{"projects": filepath.Join(base, "vault/keys")}, "must be separate from the folder that holds keys"},
		{"inside a folder with keys", map[string]string{"projects": filepath.Join(base, "vault/keys/work")}, "must be separate from the folder that holds keys"},
		{"around a folder with keys", map[string]string{"projects": filepath.Join(base, "vault")}, "must be separate from the folder that holds keys"},
		{"in the Data folder", map[string]string{"projects": "work"}, ""},
		{"deeper in the Data folder", map[string]string{"projects": "a/b"}, ""},
		{"a name that only starts as another", map[string]string{"projects": "inbox-projects"}, ""},
		{"in the configuration folder", map[string]string{"projects": filepath.Join(base, "conf/work")}, ""},
		{"elsewhere", map[string]string{"projects": filepath.Join(base, "else")}, ""},
		{"without a context folder", map[string]string{"projects": "context", "context": ""}, ""},
	}
	for _, key := range checkedFolders {
		if key == "share" || key == "projects" {
			continue
		}
		want := "must be separate from folders." + key
		rows = append(rows,
			row{"equal to " + key, map[string]string{"projects": key}, want},
			row{"inside " + key, map[string]string{"projects": key + "/work"}, want},
			row{"around " + key, map[string]string{"projects": "box", key: "box/in"}, want})
	}
	for _, c := range rows {
		t.Run(c.name, func(t *testing.T) {
			switch err := try(c.folders); {
			case c.want == "" && err != nil:
				t.Errorf("refused: %v", err)
			case c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), "folders.projects "+c.want)):
				t.Errorf("%v, want folders.projects %s", err, c.want)
			}
		})
	}

	t.Run("the variable with the default value", func(t *testing.T) {
		t.Setenv("NIGHTAGENT_FOLDERS_PROJECTS", "projects")
		if err := try(map[string]string{"inbox": "projects"}); err == nil || !strings.HasPrefix(err.Error(), "folders.projects must be separate from folders.inbox") {
			t.Errorf("the folder was set, and not compared: %v", err)
		}
	})
	t.Run("the full path", func(t *testing.T) {
		c := defaults()
		c["folders"]["projects"] = "work"
		s, err := effective(file, c)
		must(t, err)
		if path, err := checkedProjectsFolder(s); err != nil || path != filepath.Join(base, "conf/share/work") {
			t.Errorf("the path is %s, %v", path, err)
		}
	})
	t.Run("a source", func(t *testing.T) {
		for _, c := range []struct{ name, path, inbox string }{
			{"equal", "team", "work"}, {"inside", "team", "work/in"}, {"around", ".", "team"},
		} {
			other := filepath.Join(t.TempDir(), "nightagent.yaml")
			write(t, other, fmt.Sprintf("folders:\n  projects: %s\nsources:\n  - id: team\n    kind: folder\n    path: %s\n    inbox: %s\n",
				filepath.Join(base, "team/work"), filepath.Join(base, c.path), c.inbox))
			if _, err := loadSettings(other); err == nil || !strings.HasPrefix(err.Error(), "sources.team.inbox must be separate from folders.projects") {
				t.Errorf("a source inbox %s: %v", c.name, err)
			}
		}
	})
	t.Run("a folder that does not answer", func(t *testing.T) {
		inbox := filepath.Join(base, "conf/share/inbox")
		release := make(chan struct{})
		defer close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_ = folderWork.answer(ctx, "resolve "+inbox, func() error { <-release; return nil })
		soon(t, func() {
			if err := try(map[string]string{"projects": "work"}); err != nil {
				t.Errorf("a share that does not answer stops the start: %v", err)
			}
			if err := try(map[string]string{"projects": "inbox/work"}); err == nil {
				t.Error("the folders are not compared as written")
			}
		})
	})
}

// A settings file of an earlier release loads whatever it has at the default
// place of the projects folder, and a start writes nothing there.
func TestProjectsFolderOldSettings(t *testing.T) {
	for name, c := range map[string]struct{ yaml, apart string }{
		"nothing there":               {"budget:\n  max_retries: 2\n", ""},
		"the inbox":                   {"folders:\n  inbox: projects\n", "folders.inbox"},
		"the inbox in it":             {"folders:\n  inbox: projects/in\n", "folders.inbox"},
		"the schedules":               {"folders:\n  scheduled: projects\n", "folders.scheduled"},
		"the shared context":          {"folders:\n  context: projects\n", "folders.context"},
		"the shared context in it":    {"folders:\n  context: projects/context\n", "folders.context"},
		"the reports":                 {"folders:\n  responses: projects/reports\n", "folders.responses"},
		"the inbox of a source":       {"sources:\n  - id: team\n    kind: folder\n    path: share\n    inbox: projects\n", "sources.team.inbox"},
		"the inbox of a source in it": {"sources:\n  - id: team\n    kind: folder\n    path: share/projects\n    inbox: in\n", "sources.team.inbox"},
		"the outputs of a source":     {"sources:\n  - id: team\n    kind: folder\n    path: share\n    inbox: team\n    outputs: projects\n", "sources.team.outputs"},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "nightagent.yaml")
			write(t, file, c.yaml)
			folder := filepath.Join(filepath.Dir(file), "share", "projects")
			there := map[string]string{}
			if c.apart != "" {
				must(t, os.MkdirAll(filepath.Join(folder, "in"), 0750))
				must(t, os.MkdirAll(filepath.Join(folder, "context"), 0750))
				must(t, os.MkdirAll(filepath.Join(folder, "reports"), 0750))
				write(t, filepath.Join(folder, "mine.txt"), "mine")
				there = folderTexts(t, folder)
			}
			s, err := loadSettings(file)
			must(t, err)
			idleEngine(t, s)
			if _, err := os.Lstat(folder); c.apart == "" && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("a start made the projects folder: %v", err)
			}
			if c.apart != "" && !maps.Equal(folderTexts(t, folder), there) {
				t.Errorf("a start changed the folder to %v", folderTexts(t, folder))
			}
			if got := string(mustRead(t, file)); got != c.yaml {
				t.Errorf("the settings file became %s", got)
			}
			if c.apart == "" {
				return
			}
			root, _, err := managedRoot(s, nil, projectsDisk{Version: projectsVersion, Projects: []project{}})
			wantRootRefused(t, s, root, err, "must be separate from "+c.apart)
			if !maps.Equal(folderTexts(t, folder), there) {
				t.Errorf("a refused folder changed to %v", folderTexts(t, folder))
			}
		})
	}

	// These two were never allowed in the Data folder, so no file has them at
	// the default place, and the reason stays the one of before.
	for name, yaml := range map[string]string{
		"new files of prompts": "harness:\n  output_dir: share/projects/out\n",
		"a key file":           sftpAuthTestYAML(t, "key_file: KEY"),
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "nightagent.yaml")
			write(t, file, strings.Replace(yaml, "KEY", filepath.Join(filepath.Dir(file), "share/projects/key"), 1))
			if _, err := loadSettings(file); err == nil || !strings.Contains(err.Error(), "folders.share") {
				t.Errorf("error = %v, want the rule about folders.share", err)
			}
		})
	}
	t.Run("a chosen folder", func(t *testing.T) {
		chosen := t.TempDir()
		for want, yaml := range map[string]string{
			"harness.output_dir must not be folders.projects":        "harness:\n  output_dir: " + chosen + "/out\n",
			"sources.vault.key_file must not be in folders.projects": sftpAuthTestYAML(t, "key_file: "+chosen+"/key"),
		} {
			file := filepath.Join(t.TempDir(), "nightagent.yaml")
			write(t, file, "folders:\n  projects: "+chosen+"\n"+yaml)
			if _, err := loadSettings(file); err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("error = %v, want %s", err, want)
			}
		}
	})
}
