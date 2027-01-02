package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

const sftpPublishStep = "/answers/results/run/step"

// startSFTPPublishHooks is a source with the answers folder /answers on a server
// where a test can step in, with the folder of the step made already.
func startSFTPPublishHooks(t *testing.T, change func(*sourceConfig)) (*sftpTestServer, *sftpSource, *sftpWriteHooks) {
	t.Helper()
	server, keyFile, hooks := startSFTPWriteServer(t)
	for _, folder := range []string{"/outside", "/answers", "/answers/results", "/answers/results/run", sftpPublishStep} {
		hooks.folder(t, folder)
	}
	return server, sftpWriteSource(t, server, keyFile, func(config *sourceConfig) {
		config.Fields["outputs"] = "/answers"
		if change != nil {
			change(config)
		}
	}), hooks
}

// sftpPublishOld makes the local files of a step an hour old.
func sftpPublishOld(t *testing.T, out outputSet) outputSet {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	for _, file := range out.Files {
		must(t, os.Chtimes(file.Path, old, old))
	}
	return out
}

// Another account swaps a folder for a link while a copy looks for old files:
// nothing is deleted where the link leads.
func TestSFTPPublishStaleFollowsNoSwappedFolder(t *testing.T) {
	for what, listed := range map[string]string{
		"between the look and the removal": sftpPublishStep + "/x",
		"between two listings":             sftpPublishStep,
	} {
		t.Run(what, func(t *testing.T) {
			_, src, hooks := startSFTPPublishHooks(t, nil)
			hooks.folder(t, sftpPublishStep+"/x")
			hooks.file(t, sftpPublishStep+"/x/authorized_keys", "old")
			hooks.file(t, "/outside/authorized_keys", "theirs")
			// The server of the tests lists its files as they are later, and a
			// real one as they were: so the names are fixed here.
			hooks.lies(func(_, _ string, info os.FileInfo) os.FileInfo {
				return sftpPublishNamed{FileInfo: info, name: info.Name()}
			})
			swapped := false
			hooks.set(nil, func(op, name string) error {
				if op == "List" && name == listed && !swapped {
					swapped = true
					hooks.swap(t, sftpPublishStep+"/x", "/outside")
				}
				return nil
			})
			err := src.Publish(context.Background(), outputSet{Folder: "results/run/step/"})
			if !swapped {
				t.Fatal("the folder was never listed")
			}
			if got := hooks.files(t)["/outside/authorized_keys"]; got != "theirs" {
				t.Fatalf("the file outside holds %q: the removal went through the link", got)
			}
			if err == nil || !strings.Contains(err.Error(), errSFTPNotFolder.Error()) {
				t.Fatalf("error = %v, want the link named", err)
			}
			// The next copy finds the link and removes it, not what it leads to.
			hooks.set(nil, nil)
			must(t, src.Publish(context.Background(), outputSet{Folder: "results/run/step/"}))
			files := hooks.files(t)
			if _, there := files[sftpPublishStep+"/x"]; there || files["/outside/authorized_keys"] != "theirs" {
				t.Fatalf("after the next copy the server holds %v", files)
			}
		})
	}
}

// The server knows the password of the sign-in. It is in no error of a copy,
// neither from the text of a refusal nor from the name of a listed file.
func TestSFTPPublishHidesThePassword(t *testing.T) {
	password := sftpTestPassword(t)
	server, src, hooks := startSFTPPublishHooks(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
	})
	server.SetPassword(password)
	hooks.file(t, sftpPublishStep+"/"+password, "old")
	hooks.folder(t, sftpPublishStep+"/sub-"+password)
	hooks.file(t, sftpPublishStep+"/sub-"+password+"/old.md", "old")
	out := sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A"}, "results/run/step/")
	for _, test := range []struct {
		op   string
		text string
		want string
	}{
		{"Remove", "permission denied", "an entry cannot be removed"},
		{"Remove", "no, " + password, "an entry cannot be removed"},
		{"PosixRename", "no, " + password, "cannot be moved"},
		{"List", "permission denied", "cannot be listed"},
	} {
		hooks.set(func(op, _ string) error {
			if op == test.op {
				return errors.New(test.text)
			}
			return nil
		}, nil)
		err := src.Publish(context.Background(), out)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: the refusal is not in the error, so this proves nothing", test.op)
		}
		if strings.Contains(fmt.Sprintf("%v %+v", err, err), password) || strings.Contains(err.Error(), password[:20]) {
			t.Fatalf("%s: the error holds the password", test.op)
		}
	}
	// A folder with that name is listed and refused.
	hooks.set(nil, nil)
	hooks.folder(t, sftpPublishStep+"/sub-"+password)
	hooks.set(func(op, name string) error {
		if op == "List" && strings.Contains(name, password) {
			return errors.New("permission denied")
		}
		return nil
	}, nil)
	err := src.Publish(context.Background(), out)
	if err == nil || strings.Contains(err.Error(), password) {
		t.Fatal("the error is missing or holds the password")
	}
}

func TestSFTPPublishKeepsFewProblems(t *testing.T) {
	_, src, hooks := startSFTPPublishHooks(t, nil)
	for i := range 60 {
		hooks.file(t, fmt.Sprintf("%s/old%02d", sftpPublishStep, i), "old")
	}
	hooks.set(func(op, _ string) error {
		if op == "Remove" {
			return errors.New(strings.Repeat("no ", 20<<10))
		}
		return nil
	}, nil)
	err := src.Publish(context.Background(), outputSet{Folder: "results/run/step/"})
	if err == nil || !strings.Contains(err.Error(), "and 40 more") {
		t.Fatalf("error = %.400v, want the number of the problems that are left out", err)
	}
	if hooks.count("Remove") != 60 {
		t.Fatalf("%d files were tried, want all 60", hooks.count("Remove"))
	}
	kept := 0
	var size func(err error)
	size = func(err error) {
		kept += len(err.Error())
		switch inner := err.(type) {
		case interface{ Unwrap() []error }:
			for _, one := range inner.Unwrap() {
				size(one)
			}
		case interface{ Unwrap() error }:
			if one := inner.Unwrap(); one != nil {
				size(one)
			}
		}
	}
	size(err)
	if kept > 64<<10 {
		t.Fatalf("the error keeps %d bytes of text", kept)
	}
}

// A file that NightAgent would never write stays, and the copy is complete.
func TestSFTPPublishLeavesForeignNames(t *testing.T) {
	_, src, hooks := startSFTPPublishHooks(t, nil)
	hooks.file(t, sftpPublishStep+"/Icon\r", "mac")
	hooks.file(t, sftpPublishStep+`/a\b`, "windows")
	hooks.file(t, sftpPublishStep+"/old.md", "old")
	out := sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A"}, "results/run/step/")
	must(t, src.Publish(context.Background(), out))
	files := hooks.files(t)
	if files[sftpPublishStep+"/Icon\r"] != "mac" || files[sftpPublishStep+`/a\b`] != "windows" || files[sftpPublishStep+"/a.md"] != "A" {
		t.Fatalf("the server holds %q", files)
	}
	if _, there := files[sftpPublishStep+"/old.md"]; there {
		t.Fatal("the old file is still there")
	}
}

type sftpPublishNamed struct {
	os.FileInfo
	name string
}

func (n sftpPublishNamed) Name() string { return n.name }

// A server that stores "out." as "out" lists no file with the name that was
// copied. What it lists is the new file, so nothing is deleted there.
func TestSFTPPublishDeletesNothingWhereItsOwnFileIsMissing(t *testing.T) {
	_, src, hooks := startSFTPPublishHooks(t, nil)
	hooks.file(t, sftpPublishStep+"/old.md", "old")
	hooks.folder(t, sftpPublishStep+"/sub")
	hooks.file(t, sftpPublishStep+"/sub/old.md", "old")
	hooks.lies(func(op, name string, info os.FileInfo) os.FileInfo {
		if op == "List" && strings.HasSuffix(name, ".") {
			return sftpPublishNamed{FileInfo: info, name: strings.TrimSuffix(info.Name(), ".")}
		}
		return info
	})
	out := sftpPublishLocal(t, map[string]string{"results/run/step/out.": "new"}, "results/run/step/")
	err := src.Publish(context.Background(), out)
	if err == nil || !strings.Contains(err.Error(), "does not list out.") {
		t.Fatalf("error = %v, want the missing file named", err)
	}
	if hooks.count("Remove") != 0 || hooks.files(t)[sftpPublishStep+"/old.md"] != "old" {
		t.Fatal("something was deleted")
	}
}

// What a broken copy left in the temp folder of the answers goes after a day.
func TestSFTPPublishSweepsItsTempFolder(t *testing.T) {
	_, src, hooks := startSFTPPublishHooks(t, nil)
	temp := "/answers/.nightagent/tmp/" + strings.Repeat("0a", 16)
	hooks.folder(t, "/answers/.nightagent")
	hooks.folder(t, "/answers/.nightagent/tmp")
	hooks.file(t, temp, "half a file")
	hooks.lies(func(_, name string, info os.FileInfo) os.FileInfo {
		if name == temp {
			return sftpWriteInfo{FileInfo: info, size: info.Size(), changed: time.Now().Add(-25 * time.Hour)}
		}
		return info
	})
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "")
	// A sweep that fails does not fail the copy.
	hooks.set(func(op, _ string) error {
		if op == "Remove" {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	}, nil)
	must(t, src.Publish(context.Background(), out))
	hooks.set(nil, nil)
	must(t, src.Publish(context.Background(), out))
	hooks.holds(t, "/answers/results/run/a.md", "A")
}

type sftpPublishRealPath struct {
	*sftpWriteHooks
	real func(string) (string, error)
}

func (r sftpPublishRealPath) RealPath(name string) (string, error) { return r.real(path.Clean(name)) }

// A server need not resolve a name that is missing. The answers folder is then
// not made where a link leads into the prompts folder.
func TestSFTPPublishMakesNoAnswersFolderBelowThePrompts(t *testing.T) {
	server, src, hooks := startSFTPPublishHooks(t, func(config *sourceConfig) { config.Fields["outputs"] = "/alias/new" })
	hooks.link(t, "/alias", "/prompts")
	server.handlers.FileList = sftpPublishRealPath{hooks, func(name string) (string, error) {
		switch name {
		case "/alias/new":
			return "", sftp.ErrSSHFxNoSuchFile
		case "/alias":
			return "/prompts", nil
		}
		return name, nil
	}}
	out := sftpPublishLocal(t, map[string]string{"results/run/a.md": "A"}, "")
	err := src.Publish(context.Background(), out)
	if err == nil || !strings.Contains(err.Error(), "same place") {
		t.Fatalf("error = %v, want the folder refused", err)
	}
	if _, made := hooks.files(t)["/prompts/new"]; made {
		t.Fatal("the answers folder was made below the prompts")
	}
}

// A connection that is lost in the middle of a copy: no part of a file has its
// name, and the next copy sends every file again.
func TestSFTPPublishCutDuringTheCopy(t *testing.T) {
	server, src, hooks := startSFTPPublishHooks(t, nil)
	out := sftpPublishOld(t, sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A"}, "results/run/step/"))
	out.Files = append(out.Files, sftpPublishOld(t, sftpPublishLocal(t, map[string]string{"results/run/step/b.md": "B"}, "")).Files...)
	hooks.file(t, sftpPublishStep+"/old.md", "old")
	hooks.set(func(op, _ string) error {
		if op == "Write" && hooks.count("Write") > 1 {
			server.Drop()
			return errors.New("cut")
		}
		return nil
	}, nil)
	if err := src.Publish(context.Background(), out); err == nil {
		t.Fatal("a copy without its second file succeeded")
	}
	files := hooks.files(t)
	if _, there := files[sftpPublishStep+"/b.md"]; there || files[sftpPublishStep+"/a.md"] != "A" || files[sftpPublishStep+"/old.md"] != "old" {
		t.Fatalf("after the cut the server holds %v", files)
	}
	hooks.set(nil, nil)
	before := hooks.count("Write")
	must(t, src.Publish(context.Background(), out))
	hooks.holds(t, sftpPublishStep+"/a.md", "A")
	hooks.holds(t, sftpPublishStep+"/b.md", "B")
	if sent := hooks.count("Write") - before; sent != 2 {
		t.Fatalf("the second copy wrote %d files, want both", sent)
	}
	if _, there := hooks.files(t)[sftpPublishStep+"/old.md"]; there {
		t.Fatal("the old file is still there")
	}
}

func TestSFTPPublishCutDuringTheStaleRemoval(t *testing.T) {
	server, src, hooks := startSFTPPublishHooks(t, nil)
	out := sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "A"}, "results/run/step/")
	for i := range 3 {
		hooks.file(t, fmt.Sprintf("%s/old%d", sftpPublishStep, i), "old")
	}
	hooks.set(func(op, _ string) error {
		if op == "Remove" && hooks.count("Remove") > 1 {
			server.Drop()
			return errors.New("cut")
		}
		return nil
	}, nil)
	if err := src.Publish(context.Background(), out); err == nil {
		t.Fatal("a copy whose clean up was cut succeeded")
	}
	if hooks.count("Remove") != 2 {
		t.Fatalf("%d removals were tried, want none after the cut", hooks.count("Remove"))
	}
	hooks.holds(t, sftpPublishStep+"/a.md", "A")
	hooks.set(nil, nil)
	must(t, src.Publish(context.Background(), out))
	hooks.holds(t, sftpPublishStep+"/a.md", "A")
	for name := range hooks.files(t) {
		if strings.Contains(name, "/old") {
			t.Fatalf("%s is still there", name)
		}
	}
}

// A file that changed is copied again, also when the one on the server has the
// same size and a later time: the clock of the server can be ahead, and a file
// can be rewritten with an old time.
func TestSFTPPublishSendsAChangedFileOfTheSameSize(t *testing.T) {
	_, src, hooks := startSFTPPublishHooks(t, nil)
	out := sftpPublishOld(t, sftpPublishLocal(t, map[string]string{"results/run/step/a.md": "yes"}, "results/run/step/"))
	must(t, src.Publish(context.Background(), out))
	must(t, os.WriteFile(out.Files[0].Path, []byte("no!"), 0600))
	must(t, src.Publish(context.Background(), sftpPublishOld(t, out)))
	hooks.holds(t, sftpPublishStep+"/a.md", "no!")
}

// More folders than one call lists are looked at and removed, deepest first.
func TestSFTPPublishRemovesManyFolders(t *testing.T) {
	_, src, hooks := startSFTPPublishHooks(t, nil)
	for i := range 25 {
		folder := fmt.Sprintf("%s/f%02d", sftpPublishStep, i)
		hooks.folder(t, folder)
		hooks.folder(t, folder+"/deep")
		hooks.file(t, folder+"/deep/old.md", "old")
	}
	out := sftpPublishLocal(t, map[string]string{"results/run/step/f03/a.md": "A"}, "results/run/step/")
	must(t, src.Publish(context.Background(), out))
	for name := range hooks.files(t) {
		if strings.HasPrefix(name, sftpPublishStep+"/") && name != sftpPublishStep+"/f03" && name != sftpPublishStep+"/f03/a.md" {
			t.Fatalf("%s is still there", name)
		}
	}
	hooks.holds(t, sftpPublishStep+"/f03/a.md", "A")
}

// Folders and the files of the step do not use up the limit of old files.
func TestSFTPPublishCountsOldFilesAlone(t *testing.T) {
	_, src, hooks := startSFTPPublishHooks(t, nil)
	present := map[string]bool{}
	for i := range 3 {
		hooks.folder(t, fmt.Sprintf("%s/f%d", sftpPublishStep, i))
		hooks.file(t, fmt.Sprintf("%s/new%d", sftpPublishStep, i), "new")
		present[fmt.Sprintf("results/run/step/new%d", i)] = true
	}
	look := func() error {
		stale := newSFTPStaleLook("/answers", []string{"results", "run", "step"}, present, nil)
		stale.strange = sftpMaxOutputFiles - 1 // found so far
		return src.withWrite(context.Background(), func(conn *sftpConn) error { return stale.next(conn, &sftpProblems{}) })
	}
	hooks.file(t, sftpPublishStep+"/old1", "old")
	must(t, look())
	hooks.file(t, sftpPublishStep+"/old2", "old")
	if err := look(); err == nil || !strings.Contains(err.Error(), "more than 10000 files") {
		t.Fatalf("error = %v, want the limit", err)
	}
}
