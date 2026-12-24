package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptContext(t *testing.T) {
	t.Run("save recreates missing folder", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		must(t, os.Remove(contextFolder(s)))
		reply := send(e, "PUT", "/api/settings", `{}`, nil)
		if reply.Code != 200 || !exists(contextFolder(s)) {
			t.Fatalf("settings save left context missing: %d", reply.Code)
		}
	})
	t.Run("default survives save", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["inbox"] = "." })
		e := idleEngine(t, s)
		reply := send(e, "PUT", "/api/settings", `{}`, nil)
		if _, err := loadSettings(s.file); err != nil || reply.Code != 200 {
			t.Fatalf("saving made an implicit default explicit: %d %v", reply.Code, err)
		}
	})
	t.Run("settings", func(t *testing.T) {
		for _, value := range []int{1, 1024} {
			if _, err := effective(filepath.Join(t.TempDir(), "nightagent.yaml"), func() config {
				c := defaults()
				c["files"]["max_mb"] = value
				return c
			}()); err != nil {
				t.Errorf("files.max_mb %d: %v", value, err)
			}
		}
		for _, value := range []int{0, 1025} {
			_, err := effective(filepath.Join(t.TempDir(), "nightagent.yaml"), func() config {
				c := defaults()
				c["files"]["max_mb"] = value
				return c
			}())
			if err == nil || !strings.Contains(err.Error(), "files.max_mb") {
				t.Errorf("files.max_mb %d gave %v", value, err)
			}
		}
		for _, value := range []int{1, 10000} {
			c := defaults()
			c["files"]["max_count"] = value
			if _, err := effective(filepath.Join(t.TempDir(), "nightagent.yaml"), c); err != nil {
				t.Errorf("files.max_count %d: %v", value, err)
			}
		}
		for _, value := range []int{0, 10001} {
			c := defaults()
			c["files"]["max_count"] = value
			if _, err := effective(filepath.Join(t.TempDir(), "nightagent.yaml"), c); err == nil || !strings.Contains(err.Error(), "files.max_count") {
				t.Errorf("files.max_count %d gave %v", value, err)
			}
		}
	})

	t.Run("missing", func(t *testing.T) {
		s := quietSettings(t, nil)
		path := contextFolder(s)
		must(t, os.RemoveAll(path))
		(&engine{s: s}).prepareContext()
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("context folder: %v, %v", info, err)
		}
	})

	t.Run("empty", func(t *testing.T) {
		s := quietSettings(t, nil)
		path := contextFolder(s)
		(&engine{s: s}).prepareContext()
		if got := availableContext(s); got != "" {
			t.Fatalf("empty context is %q", got)
		}
		write(t, filepath.Join(path, ".hidden"), "hidden")
		if got := availableContext(s); got != "" {
			t.Fatalf("hidden-only context is %q", got)
		}
		write(t, filepath.Join(path, "notes.md"), "notes")
		if got := availableContext(s); got != path {
			t.Fatalf("visible context is %q, want %q", got, path)
		}
	})

	t.Run("unavailable", func(t *testing.T) {
		s := quietSettings(t, nil)
		path := contextFolder(s)
		must(t, os.RemoveAll(path))
		write(t, path, "not a folder")
		got := captureEvents(t)
		(&engine{s: s}).prepareContext()
		if records := got.named("prompt.context_unavailable"); len(records) != 1 || records[0].Data["file"] != path {
			t.Fatalf("unavailable event: %+v", records)
		}
	})

	t.Run("overlap", func(t *testing.T) {
		root := t.TempDir()
		file := filepath.Join(root, "nightagent.yaml")
		write(t, file, "folders:\n  share: .\n  inbox: .\n  context: context\n")
		if _, err := loadSettings(file); err == nil || !strings.Contains(err.Error(), "folders.context must be separate from folders.inbox") {
			t.Fatalf("explicit overlap: %v", err)
		}
		c := defaults()
		c["folders"]["share"], c["folders"]["inbox"] = root, "."
		s, err := effective(file, c)
		must(t, err)
		if contextFolder(s) != "" {
			t.Fatalf("default overlapping context was enabled: %s", contextFolder(s))
		}
		got := captureEvents(t)
		(&engine{s: s}).prepareContext()
		if len(got.named("prompt.context_unavailable")) != 1 {
			t.Fatalf("default overlap event: %+v", got.all())
		}
	})

	t.Run("linked parent", func(t *testing.T) {
		for name, test := range map[string]struct{ link, target, yaml string }{
			"context through a link": {"alias", "archive", "folders:\n  share: .\n  context: alias/run\n"},
			"archive through a link": {"stored", "data/archive", "folders:\n  share: .\n  archive: stored\n  context: data/archive/run\n"},
		} {
			t.Run(name, func(t *testing.T) {
				root := t.TempDir()
				must(t, os.MkdirAll(filepath.Join(root, test.target), 0750))
				must(t, os.Symlink(filepath.Join(root, test.target), filepath.Join(root, test.link)))
				file := filepath.Join(root, "nightagent.yaml")
				write(t, file, test.yaml)
				if _, err := loadSettings(file); err == nil || !strings.Contains(err.Error(), "folders.context must be separate from folders.archive") {
					t.Fatalf("a linked parent hid the overlap: %v", err)
				}
			})
		}
	})

	t.Run("root link", func(t *testing.T) {
		s := quietSettings(t, nil)
		path, real := contextFolder(s), filepath.Join(t.TempDir(), "real")
		must(t, os.RemoveAll(path))
		must(t, os.Mkdir(real, 0750))
		must(t, os.Symlink(real, path))
		got := captureEvents(t)
		(&engine{s: s}).prepareContext()
		if availableContext(s) != "" || len(got.named("prompt.context_unavailable")) != 1 {
			t.Fatalf("linked context accepted: %+v", got.all())
		}
	})

	t.Run("empty setting", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["context"] = "" })
		if contextFolder(s) != "" || availableContext(s) != "" {
			t.Fatal("an empty context setting produced a folder")
		}
		if err := os.MkdirAll(filepath.Dir(s.file), 0750); err != nil && !errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
	})
}
