package main

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// setAside renames the files folder of name as the first step of removing a
// waiting prompt does, and stops there, as a process that ends at that point.
func setAside(t *testing.T, s *settings, name string) string {
	t.Helper()
	removing, err := os.MkdirTemp(s.folder("inbox"), ".nightagent-removing-"+promptStem(name)+"-*")
	must(t, err)
	must(t, os.Remove(removing))
	must(t, os.Rename(promptFilesPath(s, name), removing))
	return removing
}

func TestPromptFilesRemoval(t *testing.T) {
	t.Run("stopped before the prompt was removed", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		root := addPromptFiles(t, s, "1a-run.md", map[string]string{"data.txt": "data"})
		removing := setAside(t, s, "1a-run.md")
		_ = idleEngine(t, s)
		if got, err := os.ReadFile(filepath.Join(root, "data.txt")); err != nil || string(got) != "data" || exists(removing) {
			t.Fatalf("the waiting prompt lost its files at the start: %q, %v, transaction kept %t", got, err, exists(removing))
		}
	})
	t.Run("stopped after the prompt was removed", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		addPromptFiles(t, s, "1a-run.md", map[string]string{"data.txt": "data"})
		removing := setAside(t, s, "1a-run.md")
		must(t, os.Remove(filepath.Join(s.folder("inbox"), "1a-run.md")))
		_ = idleEngine(t, s)
		if exists(removing) || exists(promptFilesPath(s, "1a-run.md")) {
			t.Fatal("the files of a removed prompt stayed")
		}
	})
	t.Run("committed removal never comes back", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		removed := filepath.Join(s.folder("inbox"), ".nightagent-removed-1a-run-1")
		must(t, os.Mkdir(removed, 0750))
		write(t, filepath.Join(removed, "data.txt"), "old")
		_ = idleEngine(t, s)
		if exists(removed) || exists(promptFilesPath(s, "1a-run.md")) {
			t.Fatal("a committed removal was kept or given to a new prompt of that name")
		}
	})
	t.Run("set aside while the name is taken again", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		addPromptFiles(t, s, "1a-run.md", map[string]string{"data.txt": "data"})
		removing := setAside(t, s, "1a-run.md")
		root := addPromptFiles(t, s, "1a-run.md", map[string]string{"new.txt": "new"})
		_ = idleEngine(t, s)
		if !exists(filepath.Join(removing, "data.txt")) || !exists(filepath.Join(root, "new.txt")) || exists(filepath.Join(root, "data.txt")) {
			t.Fatal("startup replaced a folder or deleted files a prompt may still own")
		}
	})
	t.Run("delete whose files cannot all be removed", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "report.md", "Report")
		root := addPromptFiles(t, s, "report.md", map[string]string{"locked/data.txt": "old"})
		locked := filepath.Join(root, "locked")
		must(t, os.Chmod(locked, 0500))
		t.Cleanup(func() {
			_ = filepath.Walk(s.folder("inbox"), func(path string, info os.FileInfo, err error) error { return os.Chmod(path, 0750) })
		})
		e := idleEngine(t, s)
		if reply := send(e, http.MethodDelete, "/api/prompts/report.md", "{}", nil); reply.Code != http.StatusOK || exists(filepath.Join(s.folder("inbox"), "report.md")) {
			t.Fatalf("delete answered %d: %s", reply.Code, reply.Body)
		}
		if reply := send(e, http.MethodPut, "/api/prompts/report.md", `{"content":"New"}`, nil); reply.Code != http.StatusOK {
			t.Fatalf("create answered %d: %s", reply.Code, reply.Body)
		}
		if exists(root) {
			t.Fatal("a new prompt of the deleted name took its old files")
		}
	})
}
