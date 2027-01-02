package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// A server can do a rename and say that it failed, such as one whose disk is
// behind a network and that tried twice. What is there decides.
func TestSFTPWriteRenameDoneAndAnsweredWithAnError(t *testing.T) {
	for _, replace := range []bool{true, false} {
		for _, answer := range []error{sftp.ErrSSHFxNoSuchFile, sftp.ErrSSHFxFailure} {
			server, keyFile, hooks := startSFTPWriteServer(t)
			src := sftpWriteSource(t, server, keyFile, nil)
			taken := false
			hooks.set(nil, func(op, _ string) error {
				if op != "Rename" && op != "PosixRename" {
					return nil
				}
				if taken {
					hooks.remove(t, "/prompts/a.md")
				}
				return answer
			})
			if err := src.Put(context.Background(), "a.md", []byte("new"), replace); err != nil {
				t.Fatalf("replace %v, %v: a put that was done = %v", replace, answer, err)
			}
			hooks.holds(t, "/prompts/a.md", "new")
			hooks.remove(t, "/prompts/a.md")
			// Somebody took the file at once: that cannot be told from a loss.
			taken = true
			if err := src.Put(context.Background(), "a.md", []byte("new"), replace); !errors.Is(err, errSFTPUncertain) {
				t.Fatalf("replace %v, %v: a put whose file was taken = %v, want errSFTPUncertain", replace, answer, err)
			}
		}
	}
}

// The temp folder is swapped for a link while the connection is lost: what has
// the name of the temp file there is not ours.
func TestSFTPWriteSettlesThroughNoLink(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	hooks.folder(t, "/outside")
	theirs := ""
	hooks.set(func(op, name string) error {
		if op == "Write" && theirs == "" {
			theirs = "/outside/" + path.Base(name)
			hooks.file(t, theirs, "theirs")
			hooks.swap(t, path.Dir(name), "/outside")
			server.Drop()
			return errors.New("cut")
		}
		return nil
	}, nil)
	if err := src.Put(context.Background(), "a.md", []byte("new"), true); !errors.Is(err, errSFTPNotFolder) {
		t.Fatalf("error = %v, want errSFTPNotFolder", err)
	}
	if theirs == "" || hooks.files(t)[theirs] != "theirs" {
		t.Fatal("the file behind the link was removed")
	}
}

// Without an atomic rename the old file is deleted first. When the name is taken
// by something else then, the new text is the only copy and stays.
func TestSFTPWriteKeepsTheOnlyCopy(t *testing.T) {
	sftpProbeNoRename(t)
	for what, take := range map[string]func(*testing.T, *sftpWriteHooks){
		"a folder": func(t *testing.T, hooks *sftpWriteHooks) { hooks.folder(t, "/prompts/a.md") },
		"a file":   func(t *testing.T, hooks *sftpWriteHooks) { hooks.file(t, "/prompts/a.md", "theirs") },
	} {
		t.Run(what, func(t *testing.T) {
			server, keyFile, hooks := startSFTPWriteServer(t)
			src := sftpWriteSource(t, server, keyFile, nil)
			hooks.file(t, "/prompts/a.md", "old")
			took := false
			hooks.set(nil, func(op, name string) error {
				if op == "Remove" && name == "/prompts/a.md" && !took {
					took = true
					take(t, hooks)
				}
				return nil
			})
			err := src.Put(context.Background(), "a.md", []byte("new"), true)
			left := hooks.temps(t)
			if !took || err == nil || len(left) != 1 || hooks.files(t)[left[0]] != "new" {
				t.Fatalf("error = %v, temp files = %v, want the new text kept", err, left)
			}
			if !strings.HasSuffix(left[0], ".kept") || !strings.Contains(err.Error(), strings.TrimPrefix(left[0], "/prompts/")) {
				t.Fatalf("error = %v, want it to name %s, which no sweep takes", err, left[0])
			}
		})
	}
	// The server would not delete the old file: nothing was lost, nothing stays.
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	hooks.file(t, "/prompts/a.md", "old")
	hooks.set(func(op, name string) error {
		if op == "Remove" && name == "/prompts/a.md" {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	}, nil)
	if err := src.Put(context.Background(), "a.md", []byte("new"), true); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("error = %v, want fs.ErrPermission", err)
	}
	hooks.holds(t, "/prompts/a.md", "old")
}

// The only copy cannot get the name that no sweep takes, or nobody knows
// whether it did: the error names the file that is there, or both names.
func TestSFTPWriteNamesTheKeptFileThatExists(t *testing.T) {
	sftpProbeNoRename(t)
	for what, test := range map[string]struct {
		done, cut  bool // the rename is done, the connection is lost
		kept, both bool // the name that the file has, the error says both
	}{
		"refused":                 {},
		"done and said to fail":   {done: true, kept: true},
		"lost before it was done": {cut: true, both: true},
		"lost after it was done":  {done: true, cut: true, kept: true, both: true},
	} {
		t.Run(what, func(t *testing.T) {
			server, keyFile, hooks := startSFTPWriteServer(t)
			src := sftpWriteSource(t, server, keyFile, nil)
			hooks.file(t, "/prompts/a.md", "old")
			var renames syncatomic.Int32
			rename := func(op, name string) error {
				if op != "Rename" {
					return nil
				}
				if renames.Add(1) == 1 {
					return sftp.ErrSSHFxPermissionDenied // the final name
				}
				if test.done {
					request := sftp.NewRequest("Rename", name)
					request.Target = name + sftpKeptEnd
					if err := hooks.cmd.Filecmd(request); err != nil {
						return err
					}
				}
				if test.cut {
					server.Drop()
				}
				return sftp.ErrSSHFxFailure
			}
			hooks.set(rename, nil)
			err := src.Put(context.Background(), "a.md", []byte("new"), true)
			left := hooks.temps(t)
			if err == nil || renames.Load() != 2 || len(left) != 1 || hooks.files(t)[left[0]] != "new" {
				t.Fatalf("error = %v after %d renames, temp files = %v, want the new text kept", err, renames.Load(), left)
			}
			temp, kept := strings.CutSuffix(strings.TrimPrefix(left[0], "/prompts/"), sftpKeptEnd)
			want := temp + ": "
			switch {
			case test.both:
				want = temp + " or " + path.Base(temp) + sftpKeptEnd + ": "
			case test.kept:
				want = temp + sftpKeptEnd + ": "
			}
			if kept != test.kept || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v with %s on the server, want %q in it", err, left[0], want)
			}
		})
	}
}

// The name of a temp file is taken: what has it is not removed.
func TestSFTPWriteRemovesNoFileItDidNotMake(t *testing.T) {
	for _, what := range []string{"put", "check"} {
		server, keyFile, hooks := startSFTPWriteServer(t)
		src := sftpWriteSource(t, server, keyFile, nil)
		theirs := ""
		hooks.set(func(op, name string) error {
			if op == "Open" && theirs == "" {
				theirs = name
				hooks.file(t, name, "theirs")
				return sftp.ErrSSHFxFailure
			}
			return nil
		}, nil)
		if what == "put" {
			if err := src.Put(context.Background(), "a.md", []byte("new"), true); err == nil {
				t.Fatal("the put succeeded")
			}
		} else if health := src.Check(context.Background()); health.OK {
			t.Fatalf("health = %+v, want a failed write check", health)
		}
		if theirs == "" || hooks.files(t)[theirs] != "theirs" {
			t.Fatalf("%s: a file that was there before is gone", what)
		}
	}
}

// The clock of NightAgent is days ahead: a file that was written a moment ago by
// the clock of the server is no leftover.
func TestSFTPWriteSweepGoesByTheClockOfTheServer(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	temp := "/prompts/.nightagent/tmp/" + strings.Repeat("0a", 16)
	hooks.folder(t, "/prompts/.nightagent")
	hooks.folder(t, "/prompts/.nightagent/tmp")
	hooks.file(t, temp, "half a file")
	sweep := func(now time.Time) (removed int) {
		must(t, src.withWrite(context.Background(), func(conn *sftpConn) (err error) {
			removed, err = sftpSweepTemp(conn, "/prompts", now)
			return err
		}))
		return removed
	}
	if sweep(time.Now().Add(72*time.Hour)) != 0 || hooks.files(t)[temp] != "half a file" {
		t.Fatal("a file that is still written was swept")
	}
	hooks.lies(func(_, name string, info os.FileInfo) os.FileInfo {
		changed := time.Now()
		if name == temp {
			changed = changed.Add(-25 * time.Hour)
		}
		return sftpWriteInfo{FileInfo: info, size: info.Size(), changed: changed}
	})
	if sweep(time.Now().Add(-48*time.Hour)) != 0 {
		t.Fatal("a folder from the future was swept")
	}
	if sweep(time.Now()) != 1 {
		t.Fatal("the old file was not swept")
	}
}

// The temp file is gone and another file with the same size and time has the
// name: a put does not take that one for its own.
func TestSFTPWriteTakesNoOtherFileForItsOwn(t *testing.T) {
	server, keyFile, hooks := startSFTPWriteServer(t)
	src := sftpWriteSource(t, server, keyFile, nil)
	same := time.Now()
	hooks.lies(func(_, _ string, info os.FileInfo) os.FileInfo {
		return sftpWriteInfo{FileInfo: info, size: info.Size(), changed: same}
	})
	cut := false
	hooks.set(func(op, name string) error {
		if op == "PosixRename" && !cut {
			cut = true
			hooks.remove(t, name)
			hooks.file(t, "/prompts/a.md", "abc")
			server.Drop()
			return errors.New("cut")
		}
		return nil
	}, nil)
	if err := src.Put(context.Background(), "a.md", []byte("new"), true); !errors.Is(err, errSFTPUncertain) {
		t.Fatalf("error = %v, want errSFTPUncertain", err)
	}
	hooks.holds(t, "/prompts/a.md", "abc")
}
