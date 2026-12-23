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
