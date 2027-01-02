package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type noteAnswer struct {
	Text        string `json:"text"`
	DefaultText string `json:"default_text"`
	IsDefault   bool   `json:"is_default"`
	Path        string `json:"path"`
	Editable    bool   `json:"editable"`
	Problem     string `json:"problem"`
	OutputDir   string `json:"output_dir"`
	ETag        string `json:"-"`
}

type noteRefusal struct {
	Code   string            `json:"code"`
	Fields map[string]string `json:"fields"`
}

// noteRequest sends a request to /api/output-note with the tag, when there is one.
func noteRequest(e *engine, method, tag, body string) *httptest.ResponseRecorder {
	return send(e, method, "/api/output-note", body, func(r *http.Request) {
		if tag != "" {
			ifMatch(tag)(r)
		}
	})
}

// noteRead reads the note, or fails the test.
func noteRead(t *testing.T, e *engine) noteAnswer {
	t.Helper()
	return noteAnswerOf(t, noteRequest(e, "GET", "", ""), 200)
}

func noteAnswerOf(t *testing.T, response *httptest.ResponseRecorder, status int) noteAnswer {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status %d, want %d: %s", response.Code, status, response.Body)
	}
	var answer noteAnswer
	must(t, json.Unmarshal(response.Body.Bytes(), &answer))
	if answer.ETag = response.Header().Get("ETag"); answer.ETag == "" {
		t.Fatalf("no ETag: %s", response.Body)
	}
	return answer
}

// noteRefused checks a refusal and returns it.
func noteRefused(t *testing.T, response *httptest.ResponseRecorder, status int, code string) noteRefusal {
	t.Helper()
	var refusal noteRefusal
	must(t, json.Unmarshal(response.Body.Bytes(), &refusal))
	if response.Code != status || refusal.Code != code {
		t.Fatalf("got %d %s, want %d %s", response.Code, response.Body, status, code)
	}
	return refusal
}

func noteBody(text string) string {
	b, _ := json.Marshal(map[string]string{"text": text})
	return string(b)
}

func noteFileText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return string(b)
}

const goodNote = "Files go to {output_dir}.\n"

func TestOutputNoteAPI(t *testing.T) {
	setup := func(t *testing.T, change func(config)) (*engine, *settings) {
		s := noteSettings(t, change)
		return idleEngine(t, s), s
	}
	t.Run("read", func(t *testing.T) {
		e, s := setup(t, nil)
		got := noteRead(t, e)
		if got.Text != builtinOutputNote() || got.DefaultText != builtinOutputNote() || !got.IsDefault || !got.Editable || got.Problem != "" {
			t.Fatalf("built-in: %+v", got)
		}
		if got.Path != s.path("templates/output.txt") || got.OutputDir != "/tmp/night" {
			t.Fatalf("paths: %+v", got)
		}
		noteFile(t, s, "templates/output.txt", "Mine: {output_dir}\n\n")
		own := noteRead(t, e)
		if own.Text != "Mine: {output_dir}" || own.IsDefault || own.DefaultText != builtinOutputNote() || own.ETag == got.ETag {
			t.Fatalf("own file: %+v", own)
		}
	})
	t.Run("read output_dir", func(t *testing.T) {
		e, _ := setup(t, func(c config) { c["harness"]["output_dir"] = "" })
		if got := noteRead(t, e); got.OutputDir != "" {
			t.Fatalf("empty: %+v", got)
		}
		e, s := setup(t, func(c config) { c["harness"]["output_dir"] = "out/files" })
		if got := noteRead(t, e); got.OutputDir != s.path("out/files") {
			t.Fatalf("relative: %+v", got)
		}
		abs := filepath.Join(t.TempDir(), "abs")
		e, _ = setup(t, func(c config) {
			c["harness"]["output_dir"], c["harness"]["output_note"] = abs, filepath.Join(t.TempDir(), "n.txt")
		})
		if got := noteRead(t, e); got.OutputDir != abs || !filepath.IsAbs(got.Path) || !got.Editable {
			t.Fatalf("absolute: %+v", got)
		}
	})
	t.Run("tag follows the file and the path, not the folder", func(t *testing.T) {
		e, s := setup(t, nil)
		missing := noteRead(t, e).ETag
		path := noteFile(t, s, "templates/output.txt", goodNote)
		present := noteRead(t, e).ETag
		write(t, path, goodNote+"more")
		changed := noteRead(t, e).ETag
		must(t, os.Remove(path))
		if back := noteRead(t, e).ETag; back != missing || present == missing || changed == present {
			t.Fatalf("tags: %s %s %s %s", missing, present, changed, back)
		}
		change := func(key, value string) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.pending.values["harness"][key] = value
		}
		change("output_dir", "/tmp/other")
		if noteRead(t, e).ETag != missing {
			t.Fatal("another output folder gives another tag")
		}
		change("output_note", "other.txt")
		if noteRead(t, e).ETag == missing {
			t.Fatal("another path gives the same tag")
		}
	})
	t.Run("edit", func(t *testing.T) {
		e, s := setup(t, func(c config) { c["harness"]["output_note"] = "deep/er/note.txt" })
		before := noteRead(t, e)
		got := noteAnswerOf(t, noteRequest(e, "PUT", before.ETag, noteBody(goodNote)), 200)
		path := s.path("deep/er/note.txt")
		if noteFileText(t, path) != goodNote || got.Text != strings.TrimSpace(goodNote) || got.ETag == before.ETag || got.IsDefault {
			t.Fatalf("edit: %+v", got)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("mode: %v %v", info, err)
		}
		if info, err := os.Stat(filepath.Dir(path)); err != nil || info.Mode().Perm() != 0o750 {
			t.Fatalf("folder mode: %v %v", info, err)
		}
		if text, _, problem := outputNoteText(s); text != strings.TrimSpace(goodNote) || problem != nil {
			t.Fatalf("next session: %q %v", text, problem)
		}
		must(t, os.Chmod(path, 0o600))
		noteAnswerOf(t, noteRequest(e, "PUT", got.ETag, noteBody("Again {output_dir}")), 200)
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
			t.Fatalf("an existing file changed its mode: %v", info.Mode())
		}
	})
	t.Run("reset", func(t *testing.T) {
		e, s := setup(t, nil)
		path := noteFile(t, s, "templates/output.txt", goodNote)
		got := noteAnswerOf(t, noteRequest(e, "DELETE", noteRead(t, e).ETag, "{}"), 200)
		if _, err := os.Lstat(path); !os.IsNotExist(err) || got.Text != builtinOutputNote() || !got.IsDefault {
			t.Fatalf("reset: %v %+v", err, got)
		}
		noteAnswerOf(t, noteRequest(e, "DELETE", got.ETag, "{}"), 200)
	})
	t.Run("conflict", func(t *testing.T) {
		e, s := setup(t, nil)
		path := noteFile(t, s, "templates/output.txt", goodNote)
		stale := noteRead(t, e).ETag
		write(t, path, "Elsewhere {output_dir}")
		noteRefused(t, noteRequest(e, "PUT", stale, noteBody(goodNote)), 412, "revision_changed")
		noteRefused(t, noteRequest(e, "DELETE", stale, "{}"), 412, "revision_changed")
		if noteFileText(t, path) != "Elsewhere {output_dir}" {
			t.Fatal("the other text is gone")
		}
		must(t, os.Remove(path))
		missing := noteRead(t, e).ETag
		write(t, path, "Appeared {output_dir}")
		noteRefused(t, noteRequest(e, "PUT", missing, noteBody(goodNote)), 412, "revision_changed")
		if noteFileText(t, path) != "Appeared {output_dir}" {
			t.Fatal("a file that appeared was replaced")
		}
	})
	t.Run("If-Match", func(t *testing.T) {
		e, _ := setup(t, nil)
		noteRefused(t, noteRequest(e, "PUT", "", noteBody(goodNote)), 428, "precondition_required")
		noteRefused(t, noteRequest(e, "DELETE", "", "{}"), 428, "precondition_required")
		noteRefused(t, noteRequest(e, "PUT", "abc", noteBody(goodNote)), 400, "invalid_request")
	})
	t.Run("text rules", func(t *testing.T) {
		e, s := setup(t, nil)
		put := func(text string) *httptest.ResponseRecorder {
			return noteRequest(e, "PUT", noteRead(t, e).ETag, noteBody(text))
		}
		full := "{output_dir}" + strings.Repeat("a", outputNoteBytes-len("{output_dir}"))
		noteAnswerOf(t, put(full), 200)
		if _, _, problem := outputNoteText(s); problem != nil {
			t.Fatalf("4096 bytes cannot be used: %v", problem)
		}
		for name, text := range map[string]string{
			"no placeholder": "Put files somewhere.",
			"too long":       full + "a",
			"bytes":          "{output_dir}" + strings.Repeat("é", 2043),
			"NUL":            "{output_dir}\x00",
		} {
			if refusal := noteRefused(t, put(text), 422, "invalid_output_note"); refusal.Fields["text"] == "" {
				t.Fatalf("%s: no field text", name)
			}
		}
		if noteFileText(t, s.path("templates/output.txt")) != full {
			t.Fatal("a refused text was saved")
		}
		tag := noteRead(t, e).ETag
		for _, body := range []string{`{"text":"{output_dir}","more":1}`, `{}`, `nope`, `{"text":null}`} {
			noteRefused(t, noteRequest(e, "PUT", tag, body), 400, "invalid_request")
		}
	})
	t.Run("not editable", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Run("chmod", func(t *testing.T) {
				e, s := setup(t, nil)
				path := noteFile(t, s, "templates/output.txt", goodNote)
				must(t, os.Chmod(path, 0o400))
				if got := noteRead(t, e); got.Editable || got.Problem == "" {
					t.Fatalf("read-only file: %+v", got)
				}
				must(t, os.Chmod(path, 0o600))
				must(t, os.Chmod(filepath.Dir(path), 0o500))
				t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o750) })
				if got := noteRead(t, e); got.Editable || got.Problem == "" {
					t.Fatalf("read-only folder: %+v", got)
				}
				must(t, os.Chmod(filepath.Dir(path), 0o700))
				must(t, os.Remove(path))
				must(t, os.Chmod(filepath.Dir(path), 0o500))
				if got := noteRead(t, e); got.Editable || !strings.Contains(got.Problem, "may not write to its folder") {
					t.Fatalf("read-only folder without the file: %+v", got)
				}
			})
		}
		cases := map[string]func(t *testing.T, s *settings){
			"the parent is a file": func(t *testing.T, s *settings) { noteFile(t, s, "templates", "x") },
			"a folder at the path": func(t *testing.T, s *settings) { must(t, os.MkdirAll(s.path("templates/output.txt"), 0o750)) },
			"a link to a note": func(t *testing.T, s *settings) {
				noteFile(t, s, "real.txt", goodNote)
				must(t, os.MkdirAll(s.path("templates"), 0o750))
				linkOrSkip(t, s.path("real.txt"), s.path("templates/output.txt"))
			},
			"a dangling link": func(t *testing.T, s *settings) {
				must(t, os.MkdirAll(s.path("templates"), 0o750))
				linkOrSkip(t, s.path("nowhere.txt"), s.path("templates/output.txt"))
			},
			"not a note": func(t *testing.T, s *settings) { noteFile(t, s, "templates/output.txt", "Just a letter.") },
		}
		for name, prepare := range cases {
			t.Run(name, func(t *testing.T) {
				e, s := setup(t, nil)
				prepare(t, s)
				got := noteRead(t, e)
				if got.Editable || got.Problem == "" || got.Text == "" {
					t.Fatalf("read: %+v", got)
				}
				before, beforeErr := os.ReadFile(s.path("templates/output.txt"))
				noteRefused(t, noteRequest(e, "PUT", got.ETag, noteBody(goodNote)), 409, "not_editable")
				noteRefused(t, noteRequest(e, "DELETE", got.ETag, "{}"), 409, "not_editable")
				after, afterErr := os.ReadFile(s.path("templates/output.txt"))
				if string(before) != string(after) || (beforeErr == nil) != (afterErr == nil) {
					t.Fatal("the file changed")
				}
				if _, err := os.Lstat(s.path("templates/output.txt")); err != nil && !errors.Is(err, syscall.ENOTDIR) {
					t.Fatalf("the file is gone: %v", err)
				}
			})
		}
	})
	t.Run("empty setting", func(t *testing.T) {
		e, _ := setup(t, func(c config) { c["harness"]["output_note"] = "" })
		got := noteRead(t, e)
		if got.Editable || got.Path != "" || got.Problem == "" || got.Text != builtinOutputNote() {
			t.Fatalf("empty: %+v", got)
		}
		noteRefused(t, noteRequest(e, "PUT", got.ETag, noteBody(goodNote)), 409, "not_editable")
		noteRefused(t, noteRequest(e, "DELETE", got.ETag, "{}"), 409, "not_editable")
	})
	t.Run("other methods", func(t *testing.T) {
		e, _ := setup(t, nil)
		for _, method := range []string{"POST", "PATCH"} {
			noteRefused(t, noteRequest(e, method, "", "{}"), 404, "not_found")
		}
		noteRefused(t, send(e, "GET", "/api/output-note/x", "", nil), 404, "not_found")
	})
	t.Run("no answer", func(t *testing.T) {
		e, s := setup(t, nil)
		path := noteFile(t, s, "templates/output.txt", goodNote)
		tag := noteRead(t, e).ETag
		refused := func(t *testing.T) {
			t.Helper()
			for _, method := range []string{"GET", "PUT", "DELETE"} {
				if method == "GET" && len(noteWriting) == 1 {
					continue // Reading does not wait for a write.
				}
				body := map[string]string{"PUT": noteBody("New {output_dir}"), "DELETE": "{}"}[method]
				response := send(e, method, "/api/output-note", body, func(r *http.Request) {
					ifMatch(tag)(r)
					ctx, cancel := context.WithTimeout(r.Context(), 50*time.Millisecond)
					t.Cleanup(cancel)
					*r = *r.WithContext(ctx)
				})
				noteRefused(t, response, 503, "no_answer")
			}
			if noteFileText(t, path) != goodNote {
				t.Fatal("the file changed")
			}
		}
		t.Run("the disk", func(t *testing.T) {
			release, blocked, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
			go func() {
				defer close(ended)
				_ = folderChecks.answer(context.Background(), "output note "+path, func() error { close(blocked); <-release; return nil })
			}()
			<-blocked
			refused(t)
			close(release)
			<-ended
		})
		t.Run("another change", func(t *testing.T) {
			noteWriting <- struct{}{}
			defer func() { <-noteWriting }()
			refused(t)
			noteRead(t, e)
		})
	})
	t.Run("a write that fails", func(t *testing.T) {
		e, s := setup(t, nil)
		path := noteFile(t, s, "templates/output.txt", goodNote)
		defer func() { writeNoteFile = atomic }()
		writeNoteFile = func(string, []byte, os.FileMode) error { return syscall.ENOSPC }
		tag := noteRead(t, e).ETag
		noteRefused(t, noteRequest(e, "PUT", tag, noteBody("New {output_dir}")), 500, "internal_error")
		if noteFileText(t, path) != goodNote || noteRead(t, e).ETag != tag {
			t.Fatal("the note changed")
		}
		// The new file is there, and only its folder could not be synced.
		writeNoteFile = func(path string, b []byte, mode os.FileMode) error {
			must(t, atomic(path, b, mode))
			return errUnsynced
		}
		if got := noteAnswerOf(t, noteRequest(e, "PUT", tag, noteBody("New {output_dir}")), 200); got.Text != "New {output_dir}" {
			t.Fatalf("saved without a sync: %+v", got)
		}
	})
	t.Run("the answer of a change is what the next read gives", func(t *testing.T) {
		e, _ := setup(t, nil)
		saved := noteAnswerOf(t, noteRequest(e, "PUT", noteRead(t, e).ETag, noteBody("\n"+goodNote+"\n")), 200)
		if next := noteRead(t, e); next != saved {
			t.Fatalf("after PUT: %+v, then %+v", saved, next)
		}
		same := noteAnswerOf(t, noteRequest(e, "PUT", saved.ETag, noteBody(builtinOutputNote())), 200)
		if next := noteRead(t, e); next != same || !same.IsDefault {
			t.Fatalf("after PUT of the built-in text: %+v, then %+v", same, next)
		}
		gone := noteAnswerOf(t, noteRequest(e, "DELETE", same.ETag, "{}"), 200)
		if next := noteRead(t, e); next != gone {
			t.Fatalf("after DELETE: %+v, then %+v", gone, next)
		}
	})
	t.Run("two edits with one tag", func(t *testing.T) {
		e, s := setup(t, nil)
		tag := noteRead(t, e).ETag
		codes := make([]int, 2)
		var wait sync.WaitGroup
		for i := range codes {
			wait.Add(1)
			go func() {
				defer wait.Done()
				codes[i] = noteRequest(e, "PUT", tag, noteBody("Text "+string(rune('a'+i))+" {output_dir}")).Code
			}()
		}
		wait.Wait()
		if codes[0]+codes[1] != 200+412 {
			t.Fatalf("codes: %v", codes)
		}
		if text := noteFileText(t, s.path("templates/output.txt")); !strings.HasPrefix(text, "Text ") {
			t.Fatalf("file: %q", text)
		}
	})
}
