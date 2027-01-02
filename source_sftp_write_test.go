package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func sftpWriteSeconds(seconds int) func(*sourceConfig) {
	return func(config *sourceConfig) { config.Timeout = time.Duration(seconds) * time.Second }
}

func TestSFTPWritePutAndRemove(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	ctx := context.Background()
	for _, text := range []string{"first", "", "a longer second text"} {
		must(t, src.Put(ctx, "a.md", []byte(text), true))
		hooks.holds(t, "/prompts/a.md", text)
	}
	if hooks.count("PosixRename") != 3 || hooks.count("Rename") != 0 {
		t.Fatalf("a replacing put must be one posix-rename: %v", hooks.counts())
	}
	must(t, src.Remove(ctx, "a.md"))
	if _, there := hooks.files(t)["/prompts/a.md"]; there {
		t.Fatal("the removed prompt is still there")
	}
	if err := src.Remove(ctx, "a.md"); !errors.Is(err, errPromptGone) {
		t.Fatalf("a second remove = %v, want errPromptGone", err)
	}
	if state := src.PoolState(); state.Read.Idle+state.Read.InUse != 0 {
		t.Fatalf("a write used a read connection: %+v", state)
	}
	sftpTestLeft(t, server, src)
}

func TestSFTPWriteNeverReplacesUnasked(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	ctx := context.Background()
	must(t, src.Put(ctx, "a.md", []byte("first"), false))
	if err := src.Put(ctx, "a.md", []byte("other"), false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a put on a taken name = %v, want fs.ErrExist", err)
	}
	hooks.holds(t, "/prompts/a.md", "first")
	if hooks.count("Open") != 1 {
		t.Fatal("the second put sent its text although the name was taken")
	}

	// The name is taken while the text is on its way.
	hooks.set(func(op, _ string) error {
		if op == "Rename" {
			hooks.file(t, "/prompts/late.md", "theirs")
		}
		return nil
	}, nil)
	if err := src.Put(ctx, "late.md", []byte("mine!!"), false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("a put on a name taken meanwhile = %v, want fs.ErrExist", err)
	}
	hooks.holds(t, "/prompts/late.md", "theirs")
}

// Of several puts of one new name exactly one wins, and the file is whole.
func TestSFTPWriteAtOnce(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	one := func(config *sourceConfig) { config.Fields["write_connections"] = 1 }
	sources := []*sftpSource{sftpWriteSource(t, server, keyFile, nil), sftpWriteSource(t, server, keyFile, one)}
	const puts = 12
	results := make([]error, puts)
	var group sync.WaitGroup
	for i := range puts {
		group.Add(1)
		go func() {
			defer group.Done()
			results[i] = sources[i%2].Put(context.Background(), "a.md", []byte(strings.Repeat(string(rune('a'+i)), 1000)), false)
		}()
	}
	group.Wait()
	won := -1
	for i, err := range results {
		switch {
		case err == nil && won >= 0:
			t.Fatalf("the puts %d and %d both won", won, i)
		case err == nil:
			won = i
		case !errors.Is(err, fs.ErrExist):
			t.Fatalf("put %d = %v, want fs.ErrExist", i, err)
		}
	}
	if won < 0 {
		t.Fatal("no put won")
	}
	hooks.holds(t, "/prompts/a.md", strings.Repeat(string(rune('a'+won)), 1000))
}

// A file of more than one segment arrives whole, and a lost connection in the
// middle costs one segment and not the file.
func TestSFTPWriteInSegments(t *testing.T) {
	content := make([]byte, 2*sftpSegmentBytes+12345)
	for i := range content {
		content[i] = byte(i * 31 >> 7)
	}
	job := sftpWrite{Root: "/prompts", Rel: []string{"results", "r1", "big.bin"}, Content: bytes.NewReader(content), Size: int64(len(content)), Replace: true}
	for name, cutAt := range map[string]int{"whole": 0, "cut in the second segment": sftpSegmentBytes/(32<<10) + 40} {
		t.Run(name, func(t *testing.T) {
			server, keyFile, hooks := startSFTPWriteServer(t)
			src := sftpWriteSource(t, server, keyFile, sftpWriteSeconds(30))
			if cutAt > 0 {
				var cut sync.Once
				hooks.set(func(op, _ string) (err error) {
					if op == "Write" && hooks.count("Write") >= cutAt {
						cut.Do(func() { err = errors.New("cut") })
					}
					if err != nil {
						server.Drop()
					}
					return err
				}, nil)
			}
			must(t, src.writeFile(context.Background(), job))
			hooks.holds(t, "/prompts/results/r1/big.bin", string(content))
			if most := 4 * sftpSegmentBytes / (32 << 10); hooks.count("Write") > most {
				t.Fatalf("%d packets were written, want at most %d", hooks.count("Write"), most)
			}
			sftpTestLeft(t, server, src)
		})
	}
}

// TestSFTPWriteCutAtEveryStep closes the connection at every single operation
// of a put. The name holds the old text or the whole new one, the answer says
// which, no temp file is left where the server still answers, and the next put
// works.
func TestSFTPWriteCutAtEveryStep(t *testing.T) {
	for _, replace := range []bool{true, false} {
		for _, mode := range []struct {
			name       string
			done, more bool
		}{{"before it", false, false}, {"after it", true, false}, {"and every later one", false, true}} {
			t.Run(fmt.Sprintf("replace=%v, cut %s", replace, mode.name), func(t *testing.T) {
				for number := 1; ; number++ {
					if number > 60 {
						t.Fatal("the put never came to its end")
					}
					if !sftpWriteCutOnce(t, number, replace, mode.done, mode.more) {
						if number < 10 {
							t.Fatalf("a put has only %d operations", number-1)
						}
						return
					}
				}
			})
		}
	}
}

func sftpWriteCutOnce(t *testing.T, number int, replace, done, more bool) bool {
	t.Helper()
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	if replace {
		hooks.file(t, "/prompts/a.md", "old")
	}
	text := "the new text"
	fired := hooks.cutAt(server, number, done, more)
	err := src.Put(context.Background(), "a.md", []byte(text), replace)
	hit := fired()
	hooks.set(nil, nil)

	got, there := hooks.files(t)["/prompts/a.md"]
	before := got == "old" && replace || !there && !replace
	switch {
	case err == nil && got != text:
		t.Fatalf("operation %d: the put worked and the name holds %q", number, got)
	case errors.Is(err, errSFTPUncertain) && !before && got != text:
		t.Fatalf("operation %d: the name holds %q", number, got)
	case err != nil && !errors.Is(err, errSFTPUncertain) && !before:
		t.Fatalf("operation %d: %v, and the name holds %q (there: %v)", number, err, got, there)
	case errors.Is(err, errSFTPUncertain) && !more:
		t.Fatalf("operation %d: one lost connection must not leave it open: %v", number, err)
	}
	if left := hooks.temps(t); !more && len(left) != 0 {
		t.Fatalf("operation %d: %v, and temp files are left: %v", number, err, left)
	}
	must(t, src.Put(context.Background(), "a.md", []byte("the next text"), true))
	if got := hooks.files(t)["/prompts/a.md"]; got != "the next text" {
		t.Fatalf("operation %d: after the next put the name holds %q", number, got)
	}
	sftpTestLeft(t, server, src)
	return hit
}

func TestSFTPWriteSettlesALostAnswer(t *testing.T) {
	for _, replace := range []bool{true, false} {
		for name, meanwhile := range map[string]func(*testing.T, *sftpWriteHooks){
			"there":    nil,
			"replaced": func(t *testing.T, hooks *sftpWriteHooks) { hooks.file(t, "/prompts/a.md", "of another one") },
			"removed":  func(t *testing.T, hooks *sftpWriteHooks) { hooks.remove(t, "/prompts/a.md") },
		} {
			t.Run(fmt.Sprintf("replace=%v, %s", replace, name), func(t *testing.T) {
				server, keyFile, hooks := startSFTPWriteServer(t)
				src := sftpWriteSource(t, server, keyFile, nil)
				hooks.set(nil, func(op, _ string) error {
					if op != "Rename" && op != "PosixRename" {
						return nil
					}
					if meanwhile != nil {
						meanwhile(t, hooks)
					}
					server.Drop()
					return errors.New("cut")
				})
				err := src.Put(context.Background(), "a.md", []byte("mine"), replace)
				if meanwhile == nil {
					must(t, err)
					hooks.holds(t, "/prompts/a.md", "mine")
					return
				}
				if !errors.Is(err, errSFTPUncertain) {
					t.Fatalf("error = %v, want errSFTPUncertain", err)
				}
				if !strings.Contains(err.Error(), "not known whether the file is there") {
					t.Fatalf("the error does not say so: %v", err)
				}
			})
		}
	}
}

// OpenSSH renames by a second name and then the removal of the first one. When
// it stops between the two, the put finds its file under both names and removes
// the first. OpenSSH then fails to remove that one and takes the final name away
// again, so the put must not have said that it worked.
func TestSFTPWriteTrustsNoHalfDoneRename(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	settled, late := make(chan struct{}), make(chan error, 1)
	hooks.set(func(op, name string) error {
		if op != "Rename" {
			return nil
		}
		request := sftp.NewRequest("Link", name)
		request.Target = "/prompts/a.md"
		if err := hooks.cmd.Filecmd(request); err != nil {
			late <- err
			return err
		}
		server.Drop()
		<-settled
		if err := hooks.cmd.Filecmd(sftp.NewRequest("Remove", name)); err == nil {
			late <- errors.New("the temp file was still there")
			return nil
		}
		late <- hooks.cmd.Filecmd(sftp.NewRequest("Remove", "/prompts/a.md"))
		return errors.New("late")
	}, nil)
	err := src.Put(context.Background(), "a.md", []byte("mine"), false)
	// The in-memory server lists a second name as the first one, so the file is read by its name.
	got := hooks.text(t, "/prompts/a.md")
	close(settled)
	must(t, <-late)
	if !errors.Is(err, errSFTPUncertain) || got != "mine" {
		t.Fatalf("error = %v with %q under the name, want errSFTPUncertain", err, got)
	}
	if files := hooks.files(t); files["/prompts/a.md"] != "" || len(hooks.temps(t)) != 0 {
		t.Fatalf("the server holds %v, so this test proves nothing", files)
	}
}

// Another program takes the name with a file of the same size and second, and
// the connection is lost before the server says so. That is no success.
func TestSFTPWriteKnowsItsOwnFile(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	sameTime := time.Now()
	hooks.lies(func(_, _ string, info os.FileInfo) os.FileInfo {
		return sftpWriteInfo{FileInfo: info, size: info.Size(), changed: sameTime}
	})
	hooks.set(func(op, _ string) error {
		if op != "Rename" {
			return nil
		}
		hooks.file(t, "/prompts/a.md", "ours")
		server.Drop()
		return errors.New("cut")
	}, nil)
	if err := src.Put(context.Background(), "a.md", []byte("mine"), false); err == nil || errors.Is(err, errSFTPUncertain) {
		t.Fatalf("error = %v, want a plain failure", err)
	}
	hooks.holds(t, "/prompts/a.md", "ours")
}

func TestSFTPWriteCleansUpAfterAFailedRename(t *testing.T) {
	for _, replace := range []bool{true, false} {
		server, keyFile, hooks := startSFTPWriteServer(t)
		src := sftpWriteSource(t, server, keyFile, nil)
		if replace {
			hooks.file(t, "/prompts/a.md", "old")
		}
		hooks.set(func(op, _ string) error {
			if op == "Rename" || op == "PosixRename" {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, nil)
		err := src.Put(context.Background(), "a.md", []byte("new"), replace)
		if !errors.Is(err, fs.ErrPermission) || errors.Is(err, errSFTPUncertain) {
			t.Fatalf("error = %v, want the refusal of the server", err)
		}
		if got, there := hooks.files(t)["/prompts/a.md"]; there != replace || replace && got != "old" {
			t.Fatalf("the name holds %q (there: %v)", got, there)
		}
		if left := hooks.temps(t); len(left) != 0 {
			t.Fatalf("temp files are left: %v", left)
		}
		if server.Connects.Load() != 1 {
			t.Fatal("a refusal must not cost the connection")
		}
	}
}

func TestSFTPWriteWithoutPosixRename(t *testing.T) {
	t.Cleanup(func() {
		must(t, sftp.SetSFTPExtensions("hardlink@openssh.com", "posix-rename@openssh.com", "statvfs@openssh.com"))
	})
	must(t, sftp.SetSFTPExtensions("hardlink@openssh.com"))
	start := func(t *testing.T) (*sftpTestServer, *sftpSource, *sftpWriteHooks) {
		server, keyFile, hooks := startSFTPWriteServer(t)
		return server, sftpWriteSource(t, server, keyFile, nil), hooks
	}
	ctx := context.Background()

	t.Run("put", func(t *testing.T) {
		_, src, hooks := start(t)
		must(t, src.Put(ctx, "a.md", []byte("one"), true))
		must(t, src.Put(ctx, "a.md", []byte("two"), true))
		hooks.holds(t, "/prompts/a.md", "two")
		if err := src.Put(ctx, "a.md", []byte("three"), false); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("error = %v, want fs.ErrExist", err)
		}
		if hooks.count("PosixRename") != 0 {
			t.Fatal("the server was asked for what it does not offer")
		}
	})
	// The old file is gone and the new one cannot take its name: the complete
	// new one stays, and the error names it.
	t.Run("the rename fails", func(t *testing.T) {
		_, src, hooks := start(t)
		hooks.file(t, "/prompts/a.md", "old")
		hooks.set(func(op, _ string) error {
			if op == "Rename" {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, nil)
		err := src.Put(ctx, "a.md", []byte("new"), true)
		left := hooks.temps(t)
		if err == nil || len(left) != 1 || hooks.files(t)[left[0]] != "new" || !strings.Contains(err.Error(), strings.TrimPrefix(left[0], "/prompts/")) {
			t.Fatalf("error = %v, temp files = %v", err, left)
		}
	})
	t.Run("the old file cannot be removed", func(t *testing.T) {
		_, src, hooks := start(t)
		hooks.file(t, "/prompts/a.md", "old")
		hooks.set(func(op, name string) error {
			if name == "/prompts/a.md" && (op == "Remove" || op == "Rmdir") {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, nil)
		if err := src.Put(ctx, "a.md", []byte("new"), true); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("error = %v", err)
		}
		hooks.holds(t, "/prompts/a.md", "old")
	})
	// Whatever step the connection is lost at, one whole copy is on the server.
	t.Run("cut at every step", func(t *testing.T) {
		for number := 1; number < 60; number++ {
			for _, done := range []bool{false, true} {
				server, src, hooks := start(t)
				hooks.file(t, "/prompts/a.md", "old")
				fired := hooks.cutAt(server, number, done, false)
				err := src.Put(ctx, "a.md", []byte("new"), true)
				if !fired() {
					return
				}
				files, whole := hooks.files(t), 0
				for _, name := range append(hooks.temps(t), "/prompts/a.md") {
					if files[name] == "new" || name == "/prompts/a.md" && files[name] == "old" {
						whole++
					}
				}
				if whole == 0 || err == nil && files["/prompts/a.md"] != "new" {
					t.Fatalf("operation %d: %v, and the server holds %v", number, err, files)
				}
			}
		}
		t.Fatal("the put never came to its end")
	})
	t.Run("no sweep", func(t *testing.T) {
		_, src, hooks := start(t)
		old := "/prompts/.nightagent/tmp/" + strings.Repeat("ab", 16)
		hooks.folder(t, "/prompts/.nightagent")
		hooks.folder(t, "/prompts/.nightagent/tmp")
		hooks.file(t, old, "the only copy")
		must(t, src.withWrite(ctx, func(conn *sftpConn) error {
			removed, err := sftpSweepTemp(conn, "/prompts", time.Now().Add(48*time.Hour))
			if removed != 0 {
				t.Errorf("%d files were removed", removed)
			}
			return err
		}))
		if hooks.files(t)[old] != "the only copy" {
			t.Fatal("a temp file was swept that may be the only copy")
		}
	})
}

// The in-process server has no fsync@openssh.com: a put works without it. The
// end-to-end test covers a server that has it.
func TestSFTPWriteWithoutSync(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	must(t, src.withWrite(context.Background(), func(conn *sftpConn) error {
		if _, offered := conn.HasExtension("fsync@openssh.com"); offered {
			t.Error("the test server offers fsync, so this test proves nothing")
		}
		return nil
	}))
	// A server that cannot set the mode of a file is accepted too.
	hooks.set(func(op, _ string) error {
		if op == "Setstat" {
			return sftp.ErrSSHFxOpUnsupported
		}
		return nil
	}, nil)
	must(t, src.Put(context.Background(), "a.md", []byte("text"), false))
	hooks.holds(t, "/prompts/a.md", "text")
}

// The connection is lost after the server got the final rename, and the server
// comes to it only later. The put says that it failed, so the rename must not
// happen any more: the temp file is gone by then.
func TestSFTPWriteLateRenameNeverHappens(t *testing.T) {
	for _, replace := range []bool{true, false} {
		server, keyFile, hooks := startSFTPWriteServer(t)
		src := sftpWriteSource(t, server, keyFile, nil)
		if replace {
			hooks.file(t, "/prompts/a.md", "old")
		}
		settled, late := make(chan struct{}), make(chan error, 1)
		hooks.set(func(op, name string) error {
			if op != "Rename" && op != "PosixRename" {
				return nil
			}
			server.Drop()
			<-settled
			request := sftp.NewRequest("Rename", name)
			request.Target = "/prompts/a.md"
			late <- hooks.cmd.(sftp.PosixRenameFileCmder).PosixRename(request)
			return errors.New("late")
		}, nil)
		err := src.Put(context.Background(), "a.md", []byte("new"), replace)
		close(settled)
		if err == nil || errors.Is(err, errSFTPUncertain) {
			t.Fatalf("error = %v, want a plain failure", err)
		}
		if err := <-late; err == nil {
			t.Fatal("the late rename worked after the put had failed")
		}
		if got, there := hooks.files(t)["/prompts/a.md"]; there != replace || replace && got != "old" {
			t.Fatalf("the name holds %q (there: %v)", got, there)
		}
	}
}
