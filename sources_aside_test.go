package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// replacedAtRemoval runs change after the prompt was verified and before it is
// removed, once.
func replacedAtRemoval(t *testing.T, change func()) {
	t.Helper()
	original := removeTakenPromptAndFiles
	t.Cleanup(func() { removeTakenPromptAndFiles = original })
	removeTakenPromptAndFiles = func(f *folderSource, ctx context.Context, instance string, taken folderTaken) error {
		removeTakenPromptAndFiles = original
		change()
		return original(f, ctx, instance, taken)
	}
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	must(t, err)
	return string(raw)
}

func TestSourcesRemovalKeepsAReplacement(t *testing.T) {
	const name = "1a-work.md"
	for _, test := range []struct {
		name   string
		change func(t *testing.T, inbox string)
		names  []string
		reads  map[string]string
	}{
		{"nothing changed", func(*testing.T, string) {}, []string{}, nil},
		{"the prompt was replaced", func(t *testing.T, inbox string) {
			write(t, filepath.Join(inbox, "new"), "Newer")
			must(t, os.Rename(filepath.Join(inbox, "new"), filepath.Join(inbox, name)))
		}, []string{"1a-work.files", name}, map[string]string{name: "Newer", "1a-work.files/note.txt": "note"}},
		{"its files were changed", func(t *testing.T, inbox string) {
			write(t, filepath.Join(inbox, "1a-work.files", "note.txt"), "new note")
		}, []string{"1a-work.files", name}, map[string]string{name: "Work", "1a-work.files/note.txt": "new note"}},
		{"it was deleted", func(t *testing.T, inbox string) {
			must(t, os.Remove(filepath.Join(inbox, name)))
		}, []string{"1a-work.files"}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, inbox := sharedInbox(t, map[string]string{name: "Work"})
			must(t, os.Mkdir(filepath.Join(inbox, "1a-work.files"), 0750))
			write(t, filepath.Join(inbox, "1a-work.files", "note.txt"), "note")
			e, _ := folderClaimEngine(t, root)
			replacedAtRemoval(t, func() { test.change(t, inbox) })
			_, err := triggered(e, "manual")
			must(t, err)
			if names := inboxNames(t, inbox); !slices.Equal(names, test.names) {
				t.Fatalf("inbox = %q, want %q", names, test.names)
			}
			for path, want := range test.reads {
				if got := fileText(t, filepath.Join(inbox, path)); got != want {
					t.Errorf("%s = %q, want %q", path, got, want)
				}
			}
		})
	}
}

// A process that dies while it removes a prompt leaves it aside. Its next start
// settles that: what ran is gone, and what did not run waits again.
func TestSourcesRemovalAfterACrash(t *testing.T) {
	const name = "1a-work.md"
	for _, test := range []struct {
		name   string
		aside  func(t *testing.T, inbox, aside string)
		starts bool // the next start has something to run
		first  string
	}{
		{"the prompt was moved", func(t *testing.T, inbox, aside string) {
			must(t, os.Rename(filepath.Join(inbox, name), filepath.Join(aside, name)))
		}, false, ""},
		{"the prompt and its files were moved", func(t *testing.T, inbox, aside string) {
			must(t, os.Rename(filepath.Join(inbox, name), filepath.Join(aside, name)))
			must(t, os.Rename(filepath.Join(inbox, "1a-work.files"), filepath.Join(aside, "1a-work.files")))
		}, false, ""},
		{"a replacement was moved", func(t *testing.T, inbox, aside string) {
			write(t, filepath.Join(aside, name), "Newer")
			must(t, os.Remove(filepath.Join(inbox, name)))
		}, true, "Newer"},
		{"it ran and a newer one waits", func(t *testing.T, inbox, aside string) {
			must(t, os.Rename(filepath.Join(inbox, name), filepath.Join(aside, name)))
			write(t, filepath.Join(inbox, name), "Newest")
		}, true, "Newest"},
		{"it was being put back", func(t *testing.T, inbox, aside string) {
			write(t, filepath.Join(aside, name), "Newer")
			must(t, os.Remove(filepath.Join(inbox, name)))
			must(t, os.Link(filepath.Join(aside, name), filepath.Join(inbox, name)))
		}, true, "Newer"},
		{"nothing was moved yet", func(*testing.T, string, string) {}, false, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, inbox := sharedInbox(t, map[string]string{name: "Work"})
			must(t, os.Mkdir(filepath.Join(inbox, "1a-work.files"), 0750))
			write(t, filepath.Join(inbox, "1a-work.files", "note.txt"), "note")
			e, _ := folderClaimEngine(t, root)
			dieAfterCommit(t, e)
			instance, err := sourceInstance(e.s)
			must(t, err)
			aside := filepath.Join(inbox, ".nightagent-taken-"+instance+"-1")
			must(t, os.Mkdir(aside, 0700))
			test.aside(t, inbox, aside)
			e = reopenShared(t, e, root)
			r, err := triggered(e, "manual")
			if !test.starts {
				if !nothingToStart(err) {
					t.Fatalf("start = %v, %v, want nothing to start", r, err)
				}
			} else {
				must(t, err)
				if got := fileText(t, filepath.Join(e.s.folder("archive"), r.ID, r.Steps[0].Name)); len(r.Steps) != 1 || got != test.first {
					t.Fatalf("%d steps, the first has %q, want %q", len(r.Steps), got, test.first)
				}
			}
			if names := inboxNames(t, inbox); len(names) != 0 {
				t.Fatalf("inbox = %q", names)
			}
		})
	}

	t.Run("two versions that did not run wait for each other", func(t *testing.T) {
		root, inbox := sharedInbox(t, map[string]string{name: "Newest"})
		e, _ := folderClaimEngine(t, root)
		instance, err := sourceInstance(e.s)
		must(t, err)
		aside := filepath.Join(inbox, ".nightagent-taken-"+instance+"-1")
		must(t, os.Mkdir(aside, 0700))
		write(t, filepath.Join(aside, name), "Newer")
		for i, want := range []string{"Newest", "Newer"} {
			e.mu.Lock()
			r, err := e.trigger("manual", time.Now().Add(time.Duration(i)*time.Minute))
			e.mu.Unlock()
			must(t, err)
			r.Finished = time.Now()
			if got := fileText(t, filepath.Join(e.s.folder("archive"), r.ID, r.Steps[0].Name)); got != want {
				t.Fatalf("start %d ran %q, want %q", i+1, got, want)
			}
		}
		if names := inboxNames(t, inbox); len(names) != 0 {
			t.Fatalf("inbox = %q", names)
		}
	})
}

func TestSourcesForeignClaimAndFiles(t *testing.T) {
	const name = "1a-work.md"
	open := func(t *testing.T) (b *engine, note string) {
		root, inbox := sharedInbox(t, map[string]string{name: "Work"})
		must(t, os.Mkdir(filepath.Join(inbox, "1a-work.files"), 0750))
		note = filepath.Join(inbox, "1a-work.files", "note.txt")
		write(t, note, "note")
		a, _ := folderClaimEngine(t, root)
		b, _ = folderClaimEngine(t, root)
		dieAfterCommit(t, a)
		return b, note
	}
	t.Run("unchanged", func(t *testing.T) {
		b, _ := open(t)
		if _, err := triggered(b, "manual"); !nothingToStart(err) {
			t.Fatalf("start = %v, want nothing to start", err)
		}
	})
	t.Run("changed", func(t *testing.T) {
		b, note := open(t)
		write(t, note, "another note")
		if _, err := triggered(b, "manual"); err != nil {
			t.Fatalf("start = %v, want a run of the new version", err)
		}
	})
	t.Run("not readable", func(t *testing.T) {
		b, note := open(t)
		must(t, os.Symlink(note, note+".link"))
		if r, err := triggered(b, "manual"); err == nil {
			t.Fatalf("a claimed prompt ran although its files cannot be compared: %+v", r.Steps)
		}
	})
}

func TestSourceFolderOverlap(t *testing.T) {
	load := func(t *testing.T, sources func(share string) string, folders string) error {
		t.Helper()
		dir := t.TempDir()
		share := filepath.Join(dir, "share")
		must(t, os.MkdirAll(filepath.Join(share, "results"), 0750))
		file := filepath.Join(dir, "nightagent.yaml")
		write(t, file, "folders:\n  share: "+share+"\n"+folders+"sources:\n"+sources(share))
		_, err := loadSettings(file)
		return err
	}
	folder := func(id, path, inbox string) string {
		return "  - id: " + id + "\n    kind: folder\n    path: " + path + "\n    inbox: " + inbox + "\n    outputs: ''\n"
	}
	link := func(t *testing.T, to string) string {
		path := filepath.Join(t.TempDir(), "alias")
		must(t, os.Symlink(to, path))
		return path
	}
	for _, test := range []struct {
		name, folders, want string
		sources             func(t *testing.T, share string) string
	}{
		{"context", "", "folders.context", func(t *testing.T, share string) string { return folder("team", share, "context") }},
		{"context is off", "  context: ''\n", "", func(t *testing.T, share string) string { return folder("team", share, "context") }},
		{"a link to the results", "", "folders.results", func(t *testing.T, share string) string { return folder("team", link(t, share), "results") }},
		{"a link to a folder that does not exist yet", "", "folders.archive", func(t *testing.T, share string) string { return folder("team", link(t, share), "archive/deep") }},
		{"a link to another source", "", "sources.one.inbox", func(t *testing.T, share string) string {
			other := t.TempDir()
			return folder("one", other, "inbox") + folder("two", link(t, other), "inbox")
		}},
		{"apart", "", "", func(t *testing.T, share string) string { return folder("team", link(t, t.TempDir()), "inbox") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := load(t, func(share string) string { return test.sources(t, share) }, test.folders)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), "must be separate from "+test.want)) {
				t.Fatalf("load = %v, want a clash with %q", err, test.want)
			}
		})
	}

	t.Run("the default share through a link", func(t *testing.T) {
		dir := t.TempDir()
		real := filepath.Join(dir, "real")
		must(t, os.MkdirAll(filepath.Join(real, "inbox"), 0750))
		must(t, os.Symlink(real, filepath.Join(dir, "share")))
		must(t, os.Symlink(filepath.Join(real, "inbox"), filepath.Join(real, "scheduled")))
		file := filepath.Join(dir, "nightagent.yaml")
		write(t, file, "folders:\n  share: "+filepath.Join(dir, "share")+"\n")
		s, err := loadSettings(file)
		must(t, err)
		must(t, (&engine{sourceStates: map[string]sourceState{}}).reopenSources(s))
	})

	t.Run("a link made after the settings were read", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "team")
		s := quietSettings(t, nil)
		s, err := effectiveWith(s.file, s.stored, s.contextSet, []map[string]any{{"id": "team", "kind": "folder", "path": root, "schedule_by_name": true}})
		must(t, err)
		e := idleEngine(t, s)
		results := s.folder("results")
		write(t, filepath.Join(results, "1a-not-a-prompt.md"), "An answer")
		must(t, os.Mkdir(root, 0750))
		must(t, os.Symlink(results, filepath.Join(root, "inbox")))
		if r, err := triggered(e, "manual"); err == nil {
			t.Errorf("an answer ran as a prompt: %+v", r.Steps)
		}
		if err := (&engine{sourceStates: map[string]sourceState{}}).reopenSources(s); err == nil || !strings.Contains(err.Error(), "folders.results") {
			t.Errorf("open = %v, want a clash with folders.results", err)
		}
	})
}
