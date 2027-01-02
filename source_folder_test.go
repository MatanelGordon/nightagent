package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSourceFolder(t *testing.T) {
	t.Run("missing is not created", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		root := filepath.Join(filepath.Dir(file), "not-mounted")
		write(t, file, "sources:\n  - id: extra\n    kind: folder\n    path: not-mounted\n")
		s, err := loadSettings(file)
		must(t, err)
		config, ok := s.sourceNamed("extra")
		if !ok {
			t.Fatal("extra source missing")
		}
		src, err := openFolderSource(config, sourceEnv{Settings: s})
		must(t, err)
		if _, err = src.List(context.Background()); err == nil {
			t.Fatal("missing source listed without an error")
		}
		if _, err = os.Stat(root); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing mount was created: %v", err)
		}
	})
	t.Run("folders", func(t *testing.T) {
		s := quietSettings(t, nil)
		defaultConfig, _ := s.sourceNamed("")
		if got, ok := folderInbox(defaultConfig, s); !ok || got != s.folder("inbox") {
			t.Fatalf("default inbox = %q, %t", got, ok)
		}
		other := sourceConfig{ID: "other", Kind: "folder", Fields: map[string]any{"path": "team", "inbox": "waiting", "outputs": "copies"}}
		if got, ok := folderInbox(other, s); !ok || got != filepath.Join(filepath.Dir(s.file), "team", "waiting") {
			t.Fatalf("other inbox = %q, %t", got, ok)
		}
		if _, ok := folderInbox(sourceConfig{Kind: "config-test"}, s); ok {
			t.Fatal("a non-folder kind has a folder inbox")
		}
	})
	t.Run("validation", func(t *testing.T) {
		for _, text := range []string{
			"sources:\n  - id: extra\n    kind: folder\n",
			"sources:\n  - id: extra\n    kind: folder\n    path: share\n",
			"sources:\n  - id: extra\n    kind: folder\n    path: other\n    inbox: same\n    outputs: same/copies\n",
			"sources:\n  - id: one\n    kind: folder\n    path: one\n  - id: two\n    kind: folder\n    path: one/inbox\n",
		} {
			file := filepath.Join(t.TempDir(), "nightagent.yaml")
			write(t, file, text)
			if _, err := loadSettings(file); err == nil || !strings.HasPrefix(err.Error(), "sources.") {
				t.Errorf("%q gave %v", text, err)
			}
		}
	})
}

func TestSourceFolderCheck(t *testing.T) {
	ctx := context.Background()
	open := func(t *testing.T, change func(*sourceConfig)) (*folderSource, string) {
		t.Helper()
		root := filepath.Join(t.TempDir(), "team")
		must(t, os.MkdirAll(filepath.Join(root, "inbox"), 0750))
		must(t, os.MkdirAll(filepath.Join(root, "outputs"), 0750))
		config := sourceConfig{ID: "team", Kind: "folder", Enabled: true, Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": "outputs"}}
		if change != nil {
			change(&config)
		}
		src, err := openFolderSource(config, sourceEnv{Settings: quietSettings(t, nil)})
		must(t, err)
		return src.(*folderSource), root
	}
	wantEmpty := func(t *testing.T, dirs ...string) {
		t.Helper()
		for _, dir := range dirs {
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Errorf("%s holds %v, %v", dir, entries, err)
			}
		}
	}
	t.Run("passes and leaves nothing", func(t *testing.T) {
		src, root := open(t, nil)
		wantCheck(t, src.Check(ctx), "reach list write outputs", "")
		wantEmpty(t, src.inbox, filepath.Join(root, "outputs"))
	})
	t.Run("default source", func(t *testing.T) {
		s := quietSettings(t, nil)
		config, _ := s.sourceNamed(defaultSourceID)
		src, err := openFolderSource(config, sourceEnv{Settings: s})
		must(t, err)
		wantCheck(t, src.Check(ctx), "reach list write", "")
	})
	t.Run("outputs off", func(t *testing.T) {
		src, _ := open(t, func(c *sourceConfig) { c.Fields["outputs"] = "" })
		wantCheck(t, src.Check(ctx), "reach list write", "")
	})
	t.Run("read only writes nothing", func(t *testing.T) {
		src, root := open(t, func(c *sourceConfig) { c.ReadOnly = true })
		// Without the folders any attempt to write would fail the check.
		must(t, os.Remove(filepath.Join(root, "outputs")))
		health := src.Check(ctx)
		wantCheck(t, health, "reach list", "")
		if len(health.Warnings) != 1 || !strings.Contains(health.Warnings[0], "not tested") {
			t.Errorf("warnings = %q", health.Warnings)
		}
		wantEmpty(t, src.inbox)
		if _, err := os.Lstat(filepath.Join(root, "outputs")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the check made the outputs folder: %v", err)
		}
	})
	t.Run("not mounted", func(t *testing.T) {
		src, root := open(t, nil)
		must(t, os.RemoveAll(root))
		wantCheck(t, src.Check(ctx), "reach!", "does not exist")
		if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the check made the folder: %v", err)
		}
	})
	t.Run("no inbox", func(t *testing.T) {
		src, _ := open(t, nil)
		must(t, os.Remove(src.inbox))
		wantCheck(t, src.Check(ctx), "reach list!", "does not exist")
	})
	t.Run("outputs is no folder", func(t *testing.T) {
		src, root := open(t, nil)
		outputs := filepath.Join(root, "outputs")
		must(t, os.Remove(outputs))
		write(t, outputs, "a file")
		wantCheck(t, src.Check(ctx), "reach list write outputs!", "is not a folder")
		must(t, os.Remove(outputs))
		must(t, os.Symlink(src.inbox, outputs))
		wantCheck(t, src.Check(ctx), "reach list write outputs!", "is a link")
	})
	t.Run("stopped", func(t *testing.T) {
		src, _ := open(t, nil)
		expired, cancel := context.WithTimeout(ctx, 0)
		defer cancel()
		wantCheck(t, src.Check(expired), "reach!", "did not answer in time")
	})
	t.Run("a share that hangs", func(t *testing.T) {
		stuck := make(chan struct{})
		defer close(stuck)
		canceled, cancel := context.WithCancel(ctx)
		err := (&folderGate{}).answer(canceled, "test", func() error { cancel(); <-stuck; return nil })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("answer = %v", err)
		}
	})
}

// The outputs folder of a source is made when it is missing, by the check and
// by the first copy, but nothing above it.
func TestSourceFolderOutputs(t *testing.T) {
	ctx := context.Background()
	open := func(t *testing.T, outputs string) (src source, root string) {
		t.Helper()
		root = filepath.Join(t.TempDir(), "team")
		must(t, os.MkdirAll(filepath.Join(root, "inbox"), 0750))
		config := sourceConfig{ID: "team", Kind: "folder", Enabled: true, Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": outputs}}
		src, err := openFolderSource(config, sourceEnv{Settings: quietSettings(t, nil)})
		must(t, err)
		return src, root
	}
	answer := filepath.Join(t.TempDir(), "answer.md")
	write(t, answer, "answer")
	out := outputSet{Run: "run", Step: "one.md", Files: []outputFile{{Rel: "results/run/one.md", Path: answer}}}
	missing := func(t *testing.T, path string) {
		t.Helper()
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was made: %v", path, err)
		}
	}

	t.Run("made by the check", func(t *testing.T) {
		src, root := open(t, "outputs")
		wantCheck(t, src.Check(ctx), "reach list write outputs", "")
		info, err := os.Lstat(filepath.Join(root, "outputs"))
		if err != nil || !info.IsDir() || info.Mode().Perm()&^0750 != 0 {
			t.Fatalf("outputs = %v, %v", info, err)
		}
	})
	t.Run("made by a copy", func(t *testing.T) {
		src, root := open(t, "outputs")
		must(t, src.Publish(ctx, out))
		raw, err := os.ReadFile(filepath.Join(root, "outputs", "results", "run", "one.md"))
		if err != nil || string(raw) != "answer" {
			t.Fatalf("copy = %q, %v", raw, err)
		}
	})
	t.Run("root is missing", func(t *testing.T) {
		src, root := open(t, "outputs")
		must(t, os.RemoveAll(root))
		wantCheck(t, src.Check(ctx), "reach!", "does not exist")
		if err := src.Publish(ctx, out); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Publish = %v", err)
		}
		missing(t, root)
	})
	t.Run("the root may be a link itself", func(t *testing.T) {
		_, root := open(t, "outputs")
		link := filepath.Join(t.TempDir(), "mount")
		must(t, os.Symlink(root, link))
		config := sourceConfig{ID: "team", Kind: "folder", Enabled: true, Fields: map[string]any{"path": link + "/", "inbox": "inbox", "outputs": "outputs"}}
		src, err := openFolderSource(config, sourceEnv{Settings: quietSettings(t, nil)})
		must(t, err)
		wantCheck(t, src.Check(ctx), "reach list write outputs", "")
	})
	t.Run("one level only", func(t *testing.T) {
		src, root := open(t, "copies/outputs")
		wantCheck(t, src.Check(ctx), "reach list write outputs!", "does not exist")
		if err := src.Publish(ctx, out); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Publish = %v", err)
		}
		missing(t, filepath.Join(root, "copies"))
	})
	t.Run("never through a link", func(t *testing.T) {
		elsewhere := t.TempDir()
		for _, outputs := range []string{"copies", "copies/outputs"} {
			src, root := open(t, outputs)
			must(t, os.Symlink(elsewhere, filepath.Join(root, "copies")))
			wantCheck(t, src.Check(ctx), "reach list write outputs!", "is a link")
			if err := src.Publish(ctx, out); err == nil {
				t.Errorf("Publish to %s went through a link", outputs)
			}
		}
		if entries, err := os.ReadDir(elsewhere); err != nil || len(entries) != 0 {
			t.Errorf("the target of the link holds %v, %v", entries, err)
		}
	})
}
