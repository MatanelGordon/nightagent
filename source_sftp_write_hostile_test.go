package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSFTPWriteChecksTheSize(t *testing.T) {
	for _, more := range []int64{-1, 1} {
		server, keyFile, hooks := startSFTPWriteServer(t)
		src := sftpWriteSource(t, server, keyFile, nil)
		hooks.file(t, "/prompts/a.md", "old")
		hooks.lies(func(_, name string, info os.FileInfo) os.FileInfo {
			if strings.Contains(name, "/tmp/") {
				return sftpWriteInfo{FileInfo: info, size: info.Size() + more, changed: info.ModTime()}
			}
			return info
		})
		if err := src.Put(context.Background(), "a.md", []byte("new"), true); !errors.Is(err, errSFTPShortWrite) {
			t.Fatalf("error = %v, want errSFTPShortWrite", err)
		}
		hooks.holds(t, "/prompts/a.md", "old")
	}
	t.Run("the local file is shorter", func(t *testing.T) {
		server, keyFile, hooks := startSFTPWriteServer(t)
		src := sftpWriteSource(t, server, keyFile, nil)
		hooks.file(t, "/prompts/a.md", "old")
		err := src.writeFile(context.Background(), sftpWrite{Root: "/prompts", Rel: []string{"a.md"}, Content: strings.NewReader("abc"), Size: 5, Replace: true})
		if err == nil {
			t.Fatal("a file that became shorter was written")
		}
		hooks.holds(t, "/prompts/a.md", "old")
	})
}

// TestSFTPWriteEndsWithItsTime: a server that stops answering holds a put for
// the time of its call and the time to tidy up, and keeps no connection.
func TestSFTPWriteEndsWithItsTime(t *testing.T) {
	for _, stuck := range []string{"Open", "Write", "PosixRename", "Lstat"} {
		t.Run(stuck, func(t *testing.T) {
			server, keyFile, hooks := startSFTPWriteServer(t)
			release := make(chan struct{})
			t.Cleanup(func() { close(release) })
			src := sftpWriteSource(t, server, keyFile, sftpWriteSeconds(1))
			hooks.file(t, "/prompts/a.md", "old")
			hooks.set(func(op, _ string) error {
				if op == stuck {
					<-release
					return errors.New("released")
				}
				return nil
			}, nil)
			err := sftpTestHeld(t, server, src, "a put", func() error {
				return src.Put(context.Background(), "a.md", []byte("new"), true)
			})
			if !sftpTestLate(err) {
				t.Fatalf("error = %v, want the end of the time", err)
			}
			if got := hooks.files(t)["/prompts/a.md"]; got != "old" {
				t.Fatalf("the name holds %q", got)
			}
		})
	}
}

// The end of the caller's time stops a put, and the temp file goes away all the
// same.
func TestSFTPWriteCleansUpAfterACancel(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hooks.set(nil, func(op, _ string) error {
		if op == "Write" {
			cancel()
		}
		return nil
	})
	if err := src.Put(ctx, "a.md", bytes.Repeat([]byte("x"), 200<<10), false); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the cancel", err)
	}
	if files := hooks.files(t); files["/prompts/a.md"] != "" || len(hooks.temps(t)) != 0 {
		t.Fatalf("the server holds %d files, temp files: %v", len(files), hooks.temps(t))
	}
}

func TestSFTPWriteEndsAtClose(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	release, writing := make(chan struct{}), make(chan struct{}, 100)
	t.Cleanup(func() { close(release) })
	warm := sftpWriteSource(t, server, keyFile, nil)
	must(t, warm.Put(context.Background(), "warm.md", []byte("x"), true))
	sftpTestLeft(t, server, warm)
	goroutines := runtime.NumGoroutine()

	src := sftpWriteSource(t, server, keyFile, sftpWriteSeconds(30))
	hooks.set(func(op, _ string) error {
		if op == "Write" {
			writing <- struct{}{}
			<-release
		}
		return nil
	}, nil)
	ended := make(chan error, 1)
	go func() { ended <- src.Put(context.Background(), "a.md", []byte("new"), true) }()
	<-writing
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	must(t, src.Close(ctx))
	select {
	case err := <-ended:
		if !errors.Is(err, errSFTPPoolClosed) {
			t.Fatalf("error = %v, want errSFTPPoolClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the put goes on after Close")
	}
	if _, there := hooks.files(t)["/prompts/a.md"]; there {
		t.Fatal("the put that Close ended left a file under its final name")
	}
	release <- struct{}{} // the one write that waits
	hooks.set(nil, nil)
	sftpTestClosed(t, server)
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > goroutines {
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines before, %d after", goroutines, runtime.NumGoroutine())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSFTPWriteRefusesANewHostKey(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	hooks.file(t, "/prompts/a.md", "old")
	server.NewHostKeyAfter.Store(1)
	hooks.set(func(op, _ string) error {
		if op == "Write" {
			server.Drop()
			return errors.New("cut")
		}
		return nil
	}, nil)
	err := src.Put(context.Background(), "a.md", []byte("new"), true)
	if !errors.Is(err, errSFTPHostKey) {
		t.Fatalf("error = %v, want errSFTPHostKey", err)
	}
	if got := hooks.files(t)["/prompts/a.md"]; got != "old" || server.SignIns.Load() > 2 {
		t.Fatalf("the name holds %q after %d sign ins", got, server.SignIns.Load())
	}
}

func TestSFTPWriteRefusesBadNames(t *testing.T) {
	server, keyFile, _ := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	ctx := context.Background()
	refused := func(what string, err error) {
		t.Helper()
		var wrong wrongInput
		if !errors.As(err, &wrong) {
			t.Fatalf("%s = %v, want wrongInput", what, err)
		}
	}
	for _, name := range []string{"", ".", "..", "../a.md", "a/b.md", "/a.md", `a\b.md`, "a\x00.md", "a\n.md", ".hidden.md", ".nightagent", strings.Repeat("a", 256)} {
		refused(fmt.Sprintf("Put %.20q", name), src.Put(ctx, name, []byte("x"), true))
		refused(fmt.Sprintf("Remove %.20q", name), src.Remove(ctx, name))
		refused(fmt.Sprintf("removeListed %.20q", name), src.removeListed(ctx, "", sourceEntry{Name: name}))
		refused(fmt.Sprintf("renamePrompt from %.20q", name), src.renamePrompt(ctx, "", sourceEntry{Name: name}, "a.md", nil, false))
		refused(fmt.Sprintf("renamePrompt to %.20q", name), src.renamePrompt(ctx, "", sourceEntry{Name: "a.md"}, name, nil, false))
	}
	for _, rel := range [][]string{{"..", "a"}, {"a", "..", "b"}, {"a/b"}, {`a\b`}, {"a", ""}, {"a\x1b"}, {strings.Repeat("a", 256)}, strings.Split(strings.Repeat("abcdefghi/", 450)+"x", "/")} {
		refused(fmt.Sprintf("writeFile %.40q", rel), src.writeFile(ctx, sftpWrite{Root: "/prompts", Rel: rel, Content: strings.NewReader("x"), Size: 1}))
	}
	if err := src.writeFile(ctx, sftpWrite{Root: "/prompts", Content: strings.NewReader("x"), Size: 1}); err == nil {
		t.Fatal("a file without a name was written")
	}
	refused("a prompt that is too large", src.Put(ctx, "a.md", make([]byte, sftpMaxPromptBytes+1), true))
	refused("an answer that is too large", src.writeFile(ctx, sftpWrite{Root: "/prompts", Rel: []string{"a"}, Content: strings.NewReader("x"), Size: sftpMaxOutputBytes + 1}))
	if server.Connects.Load() != 0 {
		t.Fatal("a bad name reached the server")
	}
}

func TestSFTPWriteRefusesPromptFiles(t *testing.T) {
	server, keyFile, _ := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	ctx := context.Background()
	for what, err := range map[string]error{
		"PutFile":     src.PutFile(ctx, "a.md", "b.txt", strings.NewReader("x"), 1),
		"RemoveFiles": src.RemoveFiles(ctx, "a.md", ""),
		"MoveFiles":   src.MoveFiles(ctx, "a.md", "b.md"),
	} {
		var wrong wrongInput
		if !errors.As(err, &wrong) || !errors.Is(err, errSFTPNoFiles) {
			t.Fatalf("%s = %v, want errSFTPNoFiles", what, err)
		}
	}
	if server.Connects.Load() != 0 {
		t.Fatal("a refused file reached the server")
	}
}

func TestSFTPWriteReplacesALinkItself(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	hooks.file(t, "/outside.md", "theirs")
	hooks.link(t, "/prompts/a.md", "/outside.md")
	hooks.link(t, "/prompts/gone.md", "/nothing.md")
	for _, name := range []string{"a.md", "gone.md"} {
		if err := src.Put(context.Background(), name, []byte("new"), false); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("a put on a link = %v, want fs.ErrExist", err)
		}
		must(t, src.Put(context.Background(), name, []byte("new"), true))
		hooks.holds(t, "/prompts/"+name, "new")
	}
	files := hooks.files(t)
	if _, made := files["/nothing.md"]; made || files["/outside.md"] != "theirs" {
		t.Fatalf("the put went through a link: %v", files)
	}
	hooks.link(t, "/prompts/b.md", "/outside.md")
	must(t, src.Remove(context.Background(), "b.md"))
	hooks.holds(t, "/outside.md", "theirs")
}

// No folder on the way may be a link: nothing is written outside the root.
func TestSFTPWriteRefusesLinkedFolders(t *testing.T) {
	for _, linked := range []string{"/prompts/.nightagent", "/prompts/.nightagent/tmp", "/prompts/results", "/prompts/results/r1"} {
		t.Run(linked, func(t *testing.T) {
			server, keyFile, hooks := startSFTPWriteServer(t)
			src := sftpWriteSource(t, server, keyFile, nil)
			hooks.folder(t, "/outside")
			for _, parent := range []string{"/prompts/.nightagent", "/prompts/results"} {
				if strings.HasPrefix(linked, parent+"/") {
					hooks.folder(t, parent)
				}
			}
			hooks.link(t, linked, "/outside")
			err := src.writeFile(context.Background(), sftpWrite{Root: "/prompts", Rel: []string{"results", "r1", "a.md"}, Content: strings.NewReader("new"), Size: 3, Replace: true})
			if !errors.Is(err, errSFTPNotFolder) {
				t.Fatalf("error = %v, want errSFTPNotFolder", err)
			}
			for name, content := range hooks.files(t) {
				if strings.HasPrefix(name, "/outside/") || content == "new" {
					t.Fatalf("%s was written", name)
				}
			}
		})
	}
	t.Run("a folder has the final name", func(t *testing.T) {
		server, keyFile, hooks := startSFTPWriteServer(t)
		src := sftpWriteSource(t, server, keyFile, nil)
		hooks.folder(t, "/prompts/a.md")
		if err := src.Put(context.Background(), "a.md", []byte("new"), true); err == nil {
			t.Fatal("a folder was replaced")
		}
		if err := src.Remove(context.Background(), "a.md"); err == nil || errors.Is(err, errPromptGone) {
			t.Fatalf("the removal of a folder = %v", err)
		}
		hooks.holds(t, "/prompts/a.md", "folder")
	})
}

func TestSFTPWriteReadOnlySendsNothing(t *testing.T) {
	server, keyFile, _ := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, func(config *sourceConfig) { config.ReadOnly = true })
	ctx := context.Background()
	for what, err := range map[string]error{
		"Put":          src.Put(ctx, "a.md", []byte("x"), true),
		"Remove":       src.Remove(ctx, "a.md"),
		"removeListed": src.removeListed(ctx, "", sourceEntry{Name: "a.md"}),
		"renamePrompt": src.renamePrompt(ctx, "", sourceEntry{Name: "a.md"}, "b.md", nil, false),
	} {
		if !errors.Is(err, errSFTPReadOnly) {
			t.Fatalf("%s = %v, want errSFTPReadOnly", what, err)
		}
	}
	if server.Connects.Load() != 0 {
		t.Fatal("a read-only source connected for a write")
	}
}

func TestSFTPWriteHidesThePassword(t *testing.T) {
	server, _, hooks := startSFTPWriteServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	src := sftpWriteSource(t, server, "", func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"] = "password", password
	})
	ctx := context.Background()
	for _, op := range []string{"Mkdir", "Open", "Write", "PosixRename", "Remove"} {
		hooks.set(func(asked, _ string) error {
			if asked == op {
				return fmt.Errorf("disk full, by the way the password is %s\n%s", password, strings.Repeat("x", 2000))
			}
			return nil
		}, nil)
		if op == "Remove" {
			hooks.file(t, "/prompts/a.md", "old")
		}
		err := src.Put(ctx, "a.md", []byte("x"), true)
		if op == "Remove" {
			err = src.Remove(ctx, "a.md")
		}
		if err == nil {
			t.Fatalf("%s: the refusal of the server is lost", op)
		}
		sftpTestShort(t, op, err.Error())
		for _, text := range []string{fmt.Sprintf("%v %+v", err, err), src.PoolState().Write.LastError} {
			if strings.Contains(text, password) || strings.Contains(text, password[:20]) {
				t.Fatalf("%s: the error holds the password", op)
			}
		}
	}
}

func TestSFTPWriteSweepsOldLeftovers(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	now := time.Now()
	sweep := func() (removed int, err error) {
		err = src.withWrite(context.Background(), func(conn *sftpConn) (err error) {
			removed, err = sftpSweepTemp(conn, "/prompts", now)
			return err
		})
		return removed, err
	}
	if removed, err := sweep(); removed != 0 || err != nil {
		t.Fatalf("a sweep without a temp folder = %d, %v", removed, err)
	}
	folder := "/prompts/.nightagent/tmp/"
	hooks.folder(t, "/prompts/.nightagent")
	hooks.folder(t, "/prompts/.nightagent/tmp")
	old, young, future := strings.Repeat("0a", 16), strings.Repeat("0b", 16), strings.Repeat("0c", 16)
	kept := []string{young, future, strings.Repeat("0D", 16), "notes.md", strings.Repeat("0", 31), strings.Repeat("f", 33)}
	for _, name := range append([]string{old}, kept...) {
		hooks.file(t, folder+name, "x")
	}
	hooks.folder(t, folder+strings.Repeat("0e", 16))
	hooks.link(t, folder+strings.Repeat("0f", 16), "/prompts/.nightagent/tmp/notes.md")
	hooks.lies(func(_, name string, info os.FileInfo) os.FileInfo {
		changed := now.Add(-25 * time.Hour)
		if strings.HasSuffix(name, young) {
			changed = now.Add(-23 * time.Hour)
		} else if strings.HasSuffix(name, future) {
			changed = now.Add(100 * time.Hour)
		} else if name+"/" == folder {
			changed = now // the age is counted from here
		}
		return sftpWriteInfo{FileInfo: info, size: info.Size(), changed: changed}
	})
	if removed, err := sweep(); removed != 1 || err != nil {
		t.Fatalf("the sweep = %d, %v, want 1", removed, err)
	}
	files := hooks.files(t)
	if _, there := files[folder+old]; there {
		t.Fatal("the old temp file is still there")
	}
	for _, name := range append(kept, strings.Repeat("0e", 16), strings.Repeat("0f", 16)) {
		if _, there := files[folder+name]; !there {
			t.Fatalf("%s was removed", name)
		}
	}

	// At most sftpSweepMost at a time.
	for i := range sftpSweepMost + 5 {
		hooks.file(t, fmt.Sprintf("%s%032x", folder, i), "x")
	}
	for _, want := range []int{sftpSweepMost, 5, 0} {
		if removed, err := sweep(); removed != want || err != nil {
			t.Fatalf("the sweep = %d, %v, want %d", removed, err, want)
		}
	}
}

func TestSFTPWriteSweepFollowsNoLink(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	name := strings.Repeat("0a", 16)
	hooks.folder(t, "/outside")
	hooks.file(t, "/outside/"+name, "theirs")
	hooks.folder(t, "/prompts/.nightagent")
	hooks.link(t, "/prompts/.nightagent/tmp", "/outside")
	err := src.withWrite(context.Background(), func(conn *sftpConn) error {
		_, err := sftpSweepTemp(conn, "/prompts", time.Now().Add(48*time.Hour))
		return err
	})
	if !errors.Is(err, errSFTPNotFolder) {
		t.Fatalf("error = %v, want errSFTPNotFolder", err)
	}
	if hooks.files(t)["/outside/"+name] != "theirs" {
		t.Fatal("the sweep went through a link")
	}
}
