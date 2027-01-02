package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const deleteOld = "/api/sources/bucket/prompts/1a-old.md"

// A prompt that takes the place of the one that was listed is not deleted, nor
// are its files.
func TestS3DeleteKeepsAReplacement(t *testing.T) {
	const old, file = "team/inbox/1a-old.md", "team/inbox/1a-old.files/a.txt"
	for name, c := range map[string]struct {
		at, put string
		status  int
		want    []string
	}{
		"prompt after the listing": {"HEAD " + old, old, http.StatusConflict, []string{"1a-old.files/a.txt=a", "1a-old.files/sub/b.txt=b", "1a-old.md=Newer"}},
		"prompt at the last look":  {"DELETE " + old, old, http.StatusConflict, []string{"1a-old.files/a.txt=a", "1a-old.files/sub/b.txt=b", "1a-old.md=Newer"}},
		"file at the last look":    {"DELETE " + old, file, http.StatusOK, []string{"1a-old.files/a.txt=Newer"}},
	} {
		t.Run(name, func(t *testing.T) {
			fake, e, _ := renameBucket(t)
			done := false
			fake.before = func(method, key string) {
				if !done && method+" "+key == c.at {
					done = true
					fake.put(c.put, "Newer")
				}
			}
			response := send(e, http.MethodDelete, deleteOld, `{}`, nil)
			if got := fake.all("team/inbox/"); !done || response.Code != c.status || !slices.Equal(got, c.want) {
				t.Fatalf("done %t, delete answered %d: %s, objects %q", done, response.Code, response.Body.String(), got)
			}
		})
	}
}

// A start never sees the prompt without its files while it is deleted.
func TestS3DeleteTakesThePromptFirst(t *testing.T) {
	fake, e, _ := renameBucket(t)
	fake.before = func(method, _ string) {
		if method == http.MethodDelete && fake.object("team/inbox/1a-old.md") != nil && len(fake.keys("team/inbox/1a-old.files/")) != 2 {
			t.Error("the prompt waits without its files")
		}
	}
	if response := send(e, http.MethodDelete, deleteOld, `{}`, nil); response.Code != http.StatusOK || len(fake.keys("team/")) != 0 {
		t.Fatalf("delete answered %d, objects %q", response.Code, fake.keys(""))
	}
}

func TestSourceFolderDelete(t *testing.T) {
	names := func(t *testing.T, src *folderSource) []string {
		t.Helper()
		entries, err := os.ReadDir(src.inbox)
		must(t, err)
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	t.Run("whole", func(t *testing.T) {
		e, src := renameFolder(t)
		if response := send(e, http.MethodDelete, deleteOld, `{}`, nil); response.Code != http.StatusOK || len(names(t, src)) != 0 {
			t.Fatalf("delete answered %d: %s, left %q", response.Code, response.Body.String(), names(t, src))
		}
	})
	t.Run("files that no start would take", func(t *testing.T) {
		e, src := renameFolder(t)
		must(t, os.Symlink("a.txt", filepath.Join(src.inbox, "1a-old.files", "link")))
		if response := send(e, http.MethodDelete, deleteOld, `{}`, nil); response.Code != http.StatusOK || len(names(t, src)) != 0 {
			t.Fatalf("delete answered %d: %s, left %q", response.Code, response.Body.String(), names(t, src))
		}
	})
	t.Run("a replacement stays", func(t *testing.T) {
		e, src := renameFolder(t)
		entry := listedPrompt(t, src)
		write(t, filepath.Join(src.inbox, "1a-old.md"), "Another prompt")
		err := e.deleteListedPrompt(t.Context(), src, []sourceEntry{entry}, entry)
		if refusal, ok := err.(*scheduleError); !ok || refusal.Code != "prompt_changed" {
			t.Fatalf("delete = %v", err)
		}
		if got := names(t, src); !slices.Equal(got, []string{"1a-old.files", "1a-old.md"}) || string(mustRead(t, filepath.Join(src.inbox, "1a-old.md"))) != "Another prompt" {
			t.Fatalf("inbox = %q", got)
		}
	})
}
