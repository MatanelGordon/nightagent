package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sharedFiles makes report.md and report.txt, which both map to report.files,
// with one file in that folder.
func sharedFiles(t *testing.T) (*settings, *engine, string) {
	t.Helper()
	s := quietSettings(t, nil)
	scheduleFile(t, s, "report.md", "Report")
	scheduleFile(t, s, "report.txt", "Notes")
	root := addPromptFiles(t, s, "report.md", map[string]string{"data.csv": "data"})
	return s, idleEngine(t, s), root
}

func wantSharedKept(t *testing.T, root string) {
	t.Helper()
	if got, err := os.ReadFile(filepath.Join(root, "data.csv")); err != nil || string(got) != "data" {
		t.Fatalf("the shared folder changed: %q, %v", got, err)
	}
}

func TestPromptFilesShared(t *testing.T) {
	t.Run("delete keeps the folder of the other prompt", func(t *testing.T) {
		s, e, root := sharedFiles(t)
		if reply := send(e, http.MethodDelete, "/api/prompts/report.txt", "{}", nil); reply.Code != http.StatusOK || exists(filepath.Join(s.folder("inbox"), "report.txt")) {
			t.Fatalf("delete answered %d: %s", reply.Code, reply.Body)
		}
		wantSharedKept(t, root)
		if reply := send(e, http.MethodDelete, "/api/prompts/report.md", "{}", nil); reply.Code != http.StatusOK || exists(root) {
			t.Fatalf("the last owner's delete left its folder: %d", reply.Code)
		}
	})
	t.Run("stems that differ in case", func(t *testing.T) {
		// One folder on a disk that ignores case, as macOS's does by default.
		// Each check below fails without case folding on any disk: the
		// lowercase owner's delete reaches report.files by its exact name.
		s := quietSettings(t, nil)
		scheduleFile(t, s, "report.md", "Report")
		scheduleFile(t, s, "Report.txt", "Notes")
		root := addPromptFiles(t, s, "report.md", map[string]string{"data.csv": "data"})
		for name, want := range map[string]string{"report.md": "Report.txt", "Report.txt": "report.md"} {
			if other, err := filesSharer(s.folder("inbox"), name); err != nil || other != want {
				t.Fatalf("filesSharer(%s) = %q, %v; want %s", name, other, err, want)
			}
		}
		e := idleEngine(t, s)
		filesAnswer(t, filesRequest(e, http.MethodPut, "/api/prompts/report.md/files/new.txt", strings.NewReader("new")), http.StatusConflict, "files_shared")
		if reply := send(e, http.MethodDelete, "/api/prompts/report.md", "{}", nil); reply.Code != http.StatusOK || exists(filepath.Join(s.folder("inbox"), "report.md")) {
			t.Fatalf("delete answered %d: %s", reply.Code, reply.Body)
		}
		wantSharedKept(t, root)
	})
	t.Run("files routes refuse changes", func(t *testing.T) {
		_, e, root := sharedFiles(t)
		for _, test := range []struct{ method, target string }{
			{http.MethodPut, "/api/prompts/report.txt/files/new.txt"},
			{http.MethodDelete, "/api/prompts/report.txt/files/data.csv"},
			{http.MethodDelete, "/api/prompts/report.md/files"},
		} {
			answer := filesAnswer(t, filesRequest(e, test.method, test.target, strings.NewReader("new")), http.StatusConflict, "files_shared")
			if !strings.Contains(answer["error"].(string), "report.") {
				t.Errorf("%s %s does not name the other prompt: %v", test.method, test.target, answer)
			}
		}
		wantSharedKept(t, root)
		if exists(filepath.Join(root, "new.txt")) {
			t.Fatal("an upload changed a shared folder")
		}
		if download := filesRequest(e, http.MethodGet, "/api/prompts/report.txt/files/data.csv", nil); download.Code != http.StatusOK || download.Body.String() != "data" {
			t.Fatalf("reading a shared folder answered %d %q", download.Code, download.Body.String())
		}
	})
	t.Run("rename leaves the folder to the other prompt", func(t *testing.T) {
		s, e, root := sharedFiles(t)
		if reply := send(e, http.MethodPut, "/api/prompts/notes.txt", `{"original":"report.txt","content":"Notes"}`, nil); reply.Code != http.StatusOK {
			t.Fatalf("rename answered %d: %s", reply.Code, reply.Body)
		}
		wantSharedKept(t, root)
		if exists(promptFilesPath(s, "notes.txt")) {
			t.Fatal("a rename took a shared folder")
		}
	})
	t.Run("rename onto a stem in use", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "report.md", "Report")
		scheduleFile(t, s, "other.md", "Other")
		addPromptFiles(t, s, "other.md", map[string]string{"own.txt": "own"})
		reply := send(idleEngine(t, s), http.MethodPut, "/api/prompts/report.txt", `{"original":"other.md","content":"Other"}`, nil)
		if reply.Code != http.StatusConflict || !exists(filepath.Join(promptFilesPath(s, "other.md"), "own.txt")) || exists(promptFilesPath(s, "report.md")) {
			t.Fatalf("a rename gave its folder to another prompt: %d", reply.Code)
		}
	})
	t.Run("reorder leaves the folder to the other prompt", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-one.md", "One")
		scheduleFile(t, s, "1a-one.txt", "Notes")
		scheduleFile(t, s, "2a-two.md", "Two")
		root := addPromptFiles(t, s, "1a-one.md", map[string]string{"data.csv": "data"})
		must(t, swapPrompts(s, "1a-one.md", "2a-two.md"))
		wantSharedKept(t, root)
		if exists(promptFilesPath(s, "2a-one.md")) {
			t.Fatal("a reorder took a shared folder")
		}
	})
	t.Run("reorder onto a stem in use", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-one.md", "One")
		scheduleFile(t, s, "2a-two.md", "Two")
		scheduleFile(t, s, "2a-one.txt", "Notes")
		addPromptFiles(t, s, "1a-one.md", map[string]string{"own.txt": "own"})
		if err := swapPrompts(s, "1a-one.md", "2a-two.md"); err == nil || exists(promptFilesPath(s, "2a-one.md")) {
			t.Fatalf("a reorder gave its folder to another prompt: %v", err)
		}
	})
	t.Run("by-name start keeps the folder of the other prompt", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		scheduleFile(t, s, "1a-run.txt", "Notes")
		root := addPromptFiles(t, s, "1a-run.md", map[string]string{"data.csv": "data"})
		r := startQueuedNight(t, idleEngine(t, s))
		if r.Steps[0].Files == nil || exists(filepath.Join(s.folder("inbox"), "1a-run.md")) {
			t.Fatalf("the by-name start did not take the prompt with its files: %+v", r.Steps[0])
		}
		wantSharedKept(t, root)
	})
	t.Run("put back onto a stem in use", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		source := filepath.Join(t.TempDir(), "kept")
		writeFilesTree(t, source, map[string][]byte{"data.txt": []byte("data")})
		scheduleFile(t, s, "1a-again.txt", "Notes")
		err := e.enqueuePrompt(context.Background(), "", "1a-again.md", []byte("Again"), source, false)
		if !errors.Is(err, fs.ErrExist) || exists(promptFilesPath(s, "1a-again.md")) || exists(filepath.Join(s.folder("inbox"), "1a-again.md")) {
			t.Fatalf("put back made a shared folder: %v", err)
		}
	})
}
