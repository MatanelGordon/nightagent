package main

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpWriteListed is the entry of a.md as List gives it.
func sftpWriteListed(t *testing.T, src *sftpSource) sourceEntry {
	t.Helper()
	entries, err := src.List(context.Background())
	must(t, err)
	for _, entry := range entries {
		if entry.Name == "a.md" {
			return entry
		}
	}
	t.Fatal("a.md is not listed")
	return sourceEntry{}
}

func startSFTPWriteEdit(t *testing.T) (*sftpTestServer, *sftpSource, *sftpWriteHooks, sourceEntry) {
	t.Helper()
	server, keyFile, hooks := startSFTPWriteServer(t)
	hooks.file(t, "/prompts/a.md", "old")
	src := sftpWriteSource(t, server, keyFile, nil)
	return server, src, hooks, sftpWriteListed(t, src)
}

func TestSFTPEditRemovesAndRenames(t *testing.T) {
	_, src, hooks, listed := startSFTPWriteEdit(t)
	ctx := context.Background()
	must(t, src.renamePrompt(ctx, "", listed, "b.md", []byte("new text"), false))
	hooks.holds(t, "/prompts/b.md", "new text")
	if _, there := hooks.files(t)["/prompts/a.md"]; there {
		t.Fatal("the old name is still there")
	}
	if err := src.renamePrompt(ctx, "", listed, "c.md", nil, false); !errors.Is(err, errPromptGone) {
		t.Fatalf("a rename of a missing prompt = %v, want errPromptGone", err)
	}
	if err := src.removeListed(ctx, "", listed); !errors.Is(err, errPromptGone) {
		t.Fatalf("a removal of a missing prompt = %v, want errPromptGone", err)
	}
	hooks.file(t, "/prompts/a.md", "again")
	must(t, src.removeListed(ctx, "", sftpWriteListed(t, src)))
	if _, there := hooks.files(t)["/prompts/a.md"]; there {
		t.Fatal("the removed prompt is still there")
	}
	hooks.holds(t, "/prompts/b.md", "new text")
}

func TestSFTPEditRefusesAChangedPrompt(t *testing.T) {
	ctx := context.Background()
	t.Run("before", func(t *testing.T) {
		_, src, hooks, listed := startSFTPWriteEdit(t)
		hooks.file(t, "/prompts/a.md", "changed")
		if err := src.removeListed(ctx, "", listed); !errors.Is(err, errDeleteChanged) {
			t.Fatalf("removeListed = %v, want errDeleteChanged", err)
		}
		if err := src.renamePrompt(ctx, "", listed, "b.md", []byte("new"), false); !errors.Is(err, errRenameChanged) {
			t.Fatalf("renamePrompt = %v, want errRenameChanged", err)
		}
		hooks.holds(t, "/prompts/a.md", "changed")
	})
	// Another program writes between the look and the rename: its text goes back.
	t.Run("in the last moment", func(t *testing.T) {
		_, src, hooks, listed := startSFTPWriteEdit(t)
		hooks.set(func(op, name string) error {
			if op == "Rename" && name == "/prompts/a.md" {
				hooks.file(t, name, "changed")
			}
			return nil
		}, nil)
		if err := src.renamePrompt(ctx, "", listed, "b.md", []byte("new"), false); !errors.Is(err, errRenameChanged) {
			t.Fatalf("renamePrompt = %v, want errRenameChanged", err)
		}
		hooks.holds(t, "/prompts/a.md", "changed")
		if _, there := hooks.files(t)["/prompts/b.md"]; there {
			t.Fatal("the new name is still there")
		}
	})
}

func TestSFTPEditRefusesAHeldPrompt(t *testing.T) {
	_, src, hooks, listed := startSFTPWriteEdit(t)
	listed.Held = true
	ctx := context.Background()
	if err := src.renamePrompt(ctx, "", listed, "b.md", []byte("new"), false); !errors.Is(err, errRenameHeld) {
		t.Fatalf("renamePrompt = %v, want errRenameHeld", err)
	}
	if err := src.removeListed(ctx, "", listed); !errors.Is(err, errSFTPDeleteHeld) {
		t.Fatalf("removeListed = %v, want errSFTPDeleteHeld", err)
	}
	// A start claims the prompt under its new name before the new text is there.
	listed.Held = false
	hooks.set(nil, func(op, name string) error {
		if op == "Rename" && name == "/prompts/a.md" {
			hooks.remove(t, "/prompts/b.md")
		}
		return nil
	})
	if err := src.renamePrompt(ctx, "", listed, "b.md", []byte("new"), false); !errors.Is(err, errRenameHeld) {
		t.Fatalf("renamePrompt = %v, want errRenameHeld", err)
	}
	if files := hooks.files(t); files["/prompts/a.md"] != "" || files["/prompts/b.md"] != "" {
		t.Fatalf("the claimed prompt came back: %v", files)
	}
}

func TestSFTPEditNeverReplacesAnotherPrompt(t *testing.T) {
	_, src, hooks, listed := startSFTPWriteEdit(t)
	hooks.file(t, "/prompts/b.md", "theirs")
	for _, to := range []string{"b.md", "a.md"} {
		if err := src.renamePrompt(context.Background(), "", listed, to, []byte("new"), false); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("a rename to %s = %v, want fs.ErrExist", to, err)
		}
	}
	hooks.holds(t, "/prompts/a.md", "old")
	hooks.holds(t, "/prompts/b.md", "theirs")
}

func TestSFTPEditGoesBackWhenTheTextCannotBeWritten(t *testing.T) {
	for _, failing := range []string{"Write", "Rename", "PosixRename"} {
		_, src, hooks, listed := startSFTPWriteEdit(t)
		failed := false
		hooks.set(func(op, _ string) error {
			if op == failing && !failed {
				failed = true
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, nil)
		err := src.renamePrompt(context.Background(), "", listed, "b.md", []byte("new"), false)
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("%s: error = %v", failing, err)
		}
		hooks.holds(t, "/prompts/a.md", "old")
		if _, there := hooks.files(t)["/prompts/b.md"]; there {
			t.Fatalf("%s: both names are there", failing)
		}
	}
}

// One lost connection at any operation of a rename: exactly one name is there,
// with the old or the new text, and the answer says whether it was done.
func TestSFTPEditRenameCutAtEveryStep(t *testing.T) {
	for _, done := range []bool{false, true} {
		for number := 1; ; number++ {
			if number > 80 {
				t.Fatal("the rename never came to its end")
			}
			server, src, hooks, listed := startSFTPWriteEdit(t)
			fired := hooks.cutAt(server, number, done, false)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err := src.renamePrompt(ctx, "", listed, "b.md", []byte("new text"), false)
			cancel()
			hit := fired()
			hooks.set(nil, nil)
			files := hooks.files(t)
			old, oldThere := files["/prompts/a.md"]
			renamed, newThere := files["/prompts/b.md"]
			switch {
			case oldThere == newThere:
				t.Fatalf("operation %d (done: %v): %v, and the server holds %v", number, done, err, files)
			case err == nil && renamed != "new text", err != nil && (!oldThere || old != "old"):
				t.Fatalf("operation %d (done: %v): %v, and the server holds %v", number, done, err, files)
			}
			if left := hooks.temps(t); len(left) != 0 {
				t.Fatalf("operation %d (done: %v): temp files are left: %v", number, done, left)
			}
			if !hit {
				break
			}
		}
	}
}

// The server does a rename of an edit and answers with an error.
func TestSFTPEditRenameDoneAndAnsweredWithAnError(t *testing.T) {
	for _, answer := range []error{sftp.ErrSSHFxNoSuchFile, sftp.ErrSSHFxFailure} {
		for _, failing := range []string{"Rename", "PosixRename"} {
			_, src, hooks, listed := startSFTPWriteEdit(t)
			hooks.set(nil, func(op, _ string) error {
				if op == failing {
					return answer
				}
				return nil
			})
			if err := src.renamePrompt(context.Background(), "", listed, "b.md", []byte("new"), false); err != nil {
				t.Fatalf("%s, %v: a rename that was done = %v", failing, answer, err)
			}
			hooks.holds(t, "/prompts/b.md", "new")
			if _, there := hooks.files(t)["/prompts/a.md"]; there {
				t.Fatalf("%s, %v: both names are there", failing, answer)
			}
		}
		// The way back is done too, so the error says nothing of the new name.
		_, src, hooks, listed := startSFTPWriteEdit(t)
		hooks.set(func(op, _ string) error {
			if op == "PosixRename" {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, func(op, name string) error {
			if op == "Rename" && name == "/prompts/b.md" {
				return answer
			}
			return nil
		})
		err := src.renamePrompt(context.Background(), "", listed, "b.md", []byte("new"), false)
		if !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "may have the name") {
			t.Fatalf("%v: error = %v, want only the refusal", answer, err)
		}
		hooks.holds(t, "/prompts/a.md", "old")
	}
}

// Another NightAgent claims the prompt right before the rename, and somebody
// uploads a prompt with the new name: that one is not moved.
func TestSFTPEditMovesNoPromptOfAnotherBack(t *testing.T) {
	_, src, hooks, listed := startSFTPWriteEdit(t)
	hooks.set(func(op, name string) error {
		if op == "Rename" && name == "/prompts/a.md" {
			hooks.remove(t, "/prompts/a.md")
			hooks.file(t, "/prompts/b.md", "theirs")
			return sftp.ErrSSHFxNoSuchFile
		}
		return nil
	}, nil)
	if err := src.renamePrompt(context.Background(), "", listed, "b.md", []byte("new"), false); !errors.Is(err, errRenameHeld) {
		t.Fatalf("error = %v, want errRenameHeld", err)
	}
	hooks.holds(t, "/prompts/b.md", "theirs")
	if _, there := hooks.files(t)["/prompts/a.md"]; there {
		t.Fatal("the prompt of another program was moved")
	}
}
