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
	t.Run("no outputs", func(t *testing.T) {
		src, root := open(t, nil)
		outputs := filepath.Join(root, "outputs")
		must(t, os.Remove(outputs))
		wantCheck(t, src.Check(ctx), "reach list write outputs!", "does not exist")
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
		err := folderAnswer(canceled, func() error { cancel(); <-stuck; return nil })
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("folderAnswer = %v", err)
		}
	})
}
