package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func promptFilesPath(s *settings, name string) string {
	return filepath.Join(s.folder("inbox"), filesFolder(name))
}

func addPromptFiles(t *testing.T, s *settings, name string, files map[string]string) string {
	t.Helper()
	root := promptFilesPath(s, name)
	for path, content := range files {
		writeFilesTree(t, root, map[string][]byte{path: []byte(content)})
	}
	return root
}

func historyPromptWithFiles(t *testing.T, s *settings, name, text string, files map[string][]byte) prompt {
	t.Helper()
	source, clean := filepath.Join(t.TempDir(), "source"), filepath.Join(t.TempDir(), "clean")
	writeFilesTree(t, source, files)
	manifest, err := filesWalk(source, clean, limitsOf(s))
	must(t, err)
	p := historyInboxPrompt(s, name, text)
	p.Files, p.FilesDir = manifest, clean
	return p
}

func queueWaitingFile(t *testing.T, e *engine, name string) (string, map[string]any) {
	t.Helper()
	response, answer := queuePost(t, e, `{"file":"`+name+`","new_chain":true}`)
	return queuePostedID(t, response, answer), answer
}

func TestPromptFilesSchedule(t *testing.T) {
	t.Run("over limit", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["files"]["max_mb"] = 1 })
		scheduleFile(t, s, "large.md", "Waiting")
		root := addPromptFiles(t, s, "large.md", map[string]string{"large.bin": "data"})
		must(t, os.Truncate(filepath.Join(root, "large.bin"), 1<<20+1))
		e := idleEngine(t, s)
		got := captureEvents(t)
		reply, answer := queuePost(t, e, `{"file":"large.md","new_chain":true}`)
		reason := answer["fields"].(map[string]any)["files"].(string)
		if reply.Code != 422 || answer["code"] != "invalid_files" || !strings.Contains(reason, "large.bin") || !strings.Contains(reason, "limit") ||
			len(got.named("prompt.files_refused")) != 1 || len(e.queue.Entries) != 0 || !exists(filepath.Join(s.folder("inbox"), "large.md")) {
			t.Fatalf("refusal: %d %v, events %v", reply.Code, answer, got.all())
		}
	})
	t.Run("dry run", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "dry.md", "Dry")
		addPromptFiles(t, s, "dry.md", map[string]string{"data": "data"})
		e := idleEngine(t, s)
		orig := copyFilesFile
		t.Cleanup(func() { copyFilesFile = orig })
		copyFilesFile = func(dst io.Writer, src io.Reader) (int64, error) {
			stages, err := filepath.Glob(filepath.Join(queueDir(s), ".staging-*"))
			must(t, err)
			if len(stages) != 0 {
				t.Error("dry run wrote a queue entry to disk")
			}
			return orig(dst, src)
		}
		reply, answer := queuePost(t, e, `{"file":"dry.md","new_chain":true,"dry_run":true}`)
		if reply.Code != 200 || answer["entry"].(map[string]any)["files"] == nil || len(e.queue.Entries) != 0 {
			t.Fatalf("dry run: %d %v", reply.Code, answer)
		}
	})
	t.Run("source changed", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "report.md", "Report")
		addPromptFiles(t, s, "report.md", map[string]string{"data.csv": "old", "img/a.png": "png"})
		e := idleEngine(t, s)
		id, answer := queueWaitingFile(t, e, "report.md")
		entry := answer["entry"].(map[string]any)
		files := entry["files"].(map[string]any)
		if files["count"] != float64(2) || files["digest"] == "" {
			t.Fatalf("queued manifest: %v", files)
		}
		write(t, filepath.Join(promptFilesPath(s, "report.md"), "data.csv"), "new")
		must(t, os.Remove(filepath.Join(promptFilesPath(s, "report.md"), "img", "a.png")))
		if got, err := os.ReadFile(filepath.Join(queueDir(s), id, "files", "data.csv")); err != nil || string(got) != "old" {
			t.Fatalf("queued copy changed: %q, %v", got, err)
		}
		if _, err := os.Stat(filepath.Join(queueDir(s), id, "files", "img", "a.png")); err != nil {
			t.Fatalf("queued copy lost a file: %v", err)
		}
		r := startQueuedNight(t, e)
		archived := filepath.Join(s.folder("archive"), r.ID, ".files", "report.md")
		manifest, err := filesManifestAt(archived, limitsOf(s))
		must(t, err)
		if !sameFilesManifest(manifest, r.Steps[0].Files) || manifest.Digest != files["digest"] {
			t.Fatalf("scheduled and archived manifests differ: %v, %+v", files, manifest)
		}
	})

	t.Run("renamed while scheduling", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "old.md", "Use the files")
		addPromptFiles(t, s, "old.md", map[string]string{"data.csv": "data"})
		e := idleEngine(t, s)
		original := queueSourceRead
		t.Cleanup(func() { queueSourceRead = original })
		queueSourceRead = func() {
			queueSourceRead = original
			if reply := send(e, http.MethodPut, "/api/prompts/new.md", `{"content":"Use the files","original":"old.md"}`, nil); reply.Code != http.StatusOK {
				t.Errorf("rename answered %d: %s", reply.Code, reply.Body)
			}
		}
		reply, answer := queuePost(t, e, `{"file":"old.md","new_chain":true}`)
		// Either side of the rename is fine: the prompt with its files, or no old.md at all.
		if reply.Code == http.StatusCreated {
			wantManifest(t, answer["entry"].(map[string]any)["files"], 1, 4)
		} else if reply.Code != http.StatusNotFound || len(e.queue.Entries) != 0 {
			t.Fatalf("scheduling during a rename answered %d with %d entries: %v", reply.Code, len(e.queue.Entries), answer)
		}
	})

	t.Run("files changed while scheduling", func(t *testing.T) {
		for _, test := range []struct {
			name, method, target string
			files                map[string]string
		}{
			{"upload", http.MethodPut, "/api/prompts/old.md/files/new.txt", map[string]string{"data.csv": "data"}},
			{"delete", http.MethodDelete, "/api/prompts/old.md/files/data.csv", map[string]string{"data.csv": "data", "kept.csv": "kept"}},
			{"first file", http.MethodPut, "/api/prompts/old.md/files/new.txt", nil},
		} {
			t.Run(test.name, func(t *testing.T) {
				s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
				scheduleFile(t, s, "old.md", "Use the files")
				if test.files != nil {
					addPromptFiles(t, s, "old.md", test.files)
				}
				e := idleEngine(t, s)
				original := queueFilesStaged
				t.Cleanup(func() { queueFilesStaged = original })
				queueFilesStaged = func() {
					queueFilesStaged = original
					if reply := filesRequest(e, test.method, test.target, strings.NewReader("new")); reply.Code != http.StatusOK {
						t.Errorf("%s answered %d: %s", test.name, reply.Code, reply.Body)
					}
				}
				reply, answer := queuePost(t, e, `{"file":"old.md","new_chain":true}`)
				// The change committed first, so the copy made before it is stale.
				if reply.Code != http.StatusBadRequest || len(e.queue.Entries) != 0 {
					t.Fatalf("scheduling over a %s answered %d with %d entries: %v", test.name, reply.Code, len(e.queue.Entries), answer)
				}
			})
		}
	})

	t.Run("history copy", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		e := idleEngine(t, s)
		p := historyPromptWithFiles(t, s, "1a-kept.md", "Kept", map[string][]byte{"nested/data.txt": []byte("history")})
		run := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", p)
		response, answer := queuePost(t, e, fmt.Sprintf(`{"history":{"run":%q,"step":%q},"new_chain":true}`, run, p.Name))
		id := queuePostedID(t, response, answer)
		got, err := os.ReadFile(filepath.Join(queueDir(s), id, "files", "nested", "data.txt"))
		if err != nil || string(got) != "history" {
			t.Fatalf("history files scheduled as %q: %v", got, err)
		}
	})
}

func TestPromptFilesArchiveLink(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	e := idleEngine(t, s)
	p := historyPromptWithFiles(t, s, "1a-kept.md", "Kept", map[string][]byte{"data": []byte("keep")})
	run := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", p)
	root := filepath.Join(s.folder("archive"), run, ".files")
	must(t, os.Rename(root, root+"-moved"))
	must(t, os.Symlink(root+"-moved", root))
	if path, err := availablePromptFiles(s, job{run: run, step: p.Name}, p.Files); path != "" || err == nil {
		t.Errorf("the harness received a linked archive: %q, %v", path, err)
	}
	ref := fmt.Sprintf(`{"run":%q,"step":%q}`, run, p.Name)
	reply, answer := queuePost(t, e, `{"history":`+ref+`,"new_chain":true}`)
	if reply.Code != 422 || answer["code"] != "invalid_files" || len(e.queue.Entries) != 0 {
		t.Errorf("scheduled a linked archive: %d %v", reply.Code, answer)
	}
	reply, answer = historyCall(t, e, "POST", "/api/history/enqueue", `{"items":[`+ref+`]}`)
	if reply.Code != 422 || exists(filepath.Join(s.folder("inbox"), p.Name)) {
		t.Errorf("put back a linked archive: %d %v", reply.Code, answer)
	}
}

func TestPromptFilesWaitingImport(t *testing.T) {
	s := quietSettings(t, nil)
	scheduleFile(t, s, "1a-one.md", "One")
	root := addPromptFiles(t, s, "1a-one.md", map[string]string{"a": "one"})
	e := idleEngine(t, s)
	waiting := func() map[string]any {
		reply := queueCall(t, e, "GET", "/api/queue/waiting", "")
		return queueJSON(t, reply)["items"].([]any)[0].(map[string]any)
	}
	info := waiting()["files"].(map[string]any)
	if len(info) != 2 || info["count"] != float64(1) || info["bytes"] != float64(3) {
		t.Fatalf("waiting summary: %v", info)
	}
	must(t, os.Symlink("a", filepath.Join(root, "linked")))
	if issue, _ := waiting()["files_issue"].(string); !strings.Contains(issue, "linked") {
		t.Fatalf("no waiting issue: %v", issue)
	}
	reply := queueCall(t, e, "POST", "/api/queue/import", `{}`)
	queueWant(t, reply, 422, "invalid_files")
	must(t, os.Remove(filepath.Join(root, "linked")))
	added, _, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
	must(t, err)
	if len(added) != 1 || added[0].Files == nil {
		t.Fatalf("import: %+v", added)
	}
	reply = queueCall(t, e, "PUT", "/api/queue/"+added[0].ID, `{"content":"Updated"}`)
	if reply.Code != 200 || !exists(filepath.Join(queueDir(s), added[0].ID, "files", "a")) {
		t.Fatalf("queue edit lost files: %d %s", reply.Code, reply.Body)
	}
}

func TestPromptFilesImportRace(t *testing.T) {
	for _, test := range []struct {
		name string
		hook *func()
		act  func(*engine) *httptest.ResponseRecorder
	}{
		{"renamed before the copy", &queueSourceRead, func(e *engine) *httptest.ResponseRecorder {
			return send(e, http.MethodPut, "/api/prompts/1a-new.md", `{"content":"One","original":"1a-one.md"}`, nil)
		}},
		{"upload after the copy", &queueFilesStaged, func(e *engine) *httptest.ResponseRecorder {
			return filesRequest(e, http.MethodPut, "/api/prompts/1a-one.md/files/new.txt", strings.NewReader("new"))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := quietSettings(t, nil)
			scheduleFile(t, s, "1a-one.md", "One")
			addPromptFiles(t, s, "1a-one.md", map[string]string{"a": "one"})
			e := idleEngine(t, s)
			original := *test.hook
			t.Cleanup(func() { *test.hook = original })
			*test.hook = func() {
				*test.hook = original
				if reply := test.act(e); reply.Code != http.StatusOK {
					t.Errorf("%s answered %d: %s", test.name, reply.Code, reply.Body)
				}
			}
			added, _, err := e.queueImport(t.Context(), "", "import", "api", time.Now())
			// The change committed first, so the prompt and files read before it are stale.
			if err == nil || len(added) != 0 || len(e.queue.Entries) != 0 {
				t.Fatalf("import over a change: %v, %+v", err, added)
			}
		})
	}
}

func TestPromptFilesTake(t *testing.T) {
	t.Run("incomplete copy", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "keep.md", "Keep")
		addPromptFiles(t, s, "keep.md", map[string]string{"a": "first", "b": "second"})
		e := idleEngine(t, s)
		id, _ := queueWaitingFile(t, e, "keep.md")
		must(t, os.Remove(filepath.Join(queueDir(s), id, "files", "a")))
		if _, err := triggered(e, "manual"); err == nil || len(e.queue.Entries) != 1 {
			t.Fatalf("an incomplete folder was taken: %v, %+v", err, e.queue)
		}
	})
	t.Run("missing files", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "keep.md", "Keep")
		addPromptFiles(t, s, "keep.md", map[string]string{"data": "queued"})
		e := idleEngine(t, s)
		id, _ := queueWaitingFile(t, e, "keep.md")
		must(t, os.RemoveAll(filepath.Join(queueDir(s), id, "files")))
		if _, err := triggered(e, "manual"); err == nil || len(e.queue.Entries) != 1 {
			t.Fatalf("a missing folder was taken: %v, %+v", err, e.queue)
		}
	})
	for _, test := range []struct {
		name      string
		breakLink bool
	}{
		{name: "linked"},
		{name: "no link", breakLink: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
			scheduleFile(t, s, "report.md", "Report")
			addPromptFiles(t, s, "report.md", map[string]string{"nested/data.txt": "bytes"})
			e := idleEngine(t, s)
			queueWaitingFile(t, e, "report.md")
			if test.breakLink {
				original := linkFile
				t.Cleanup(func() { linkFile = original })
				linkFile = func(string, string) error { return errors.New("cross-device link") }
			}
			r := startQueuedNight(t, e)
			if r.Steps[0].Files == nil || r.Steps[0].Files.Count != 1 {
				t.Fatalf("step manifest: %+v", r.Steps[0].Files)
			}
			got, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, ".files", "report.md", "nested", "data.txt"))
			if err != nil || string(got) != "bytes" {
				t.Fatalf("archive copy: %q, %v", got, err)
			}
		})
	}

	t.Run("commit fails", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "report.md", "Report")
		addPromptFiles(t, s, "report.md", map[string]string{"data.txt": "kept"})
		e := idleEngine(t, s)
		id, _ := queueWaitingFile(t, e, "report.md")
		original := syncRunFolder
		t.Cleanup(func() { syncRunFolder = original })
		syncRunFolder = func(dir string) error {
			if filepath.Base(dir) == ".files" {
				return errors.New("archive files could not be synced")
			}
			return original(dir)
		}
		if r, err := triggered(e, "manual"); err == nil || r != nil || len(e.runs) != 0 || len(e.queue.Entries) != 1 {
			t.Fatalf("committed without saving the files: run=%v err=%v", r, err)
		}
		data, err := os.ReadFile(filepath.Join(queueDir(s), id, "files", "data.txt"))
		if err != nil || string(data) != "kept" {
			t.Fatalf("failed commit lost the queued files: %q, %v", data, err)
		}
	})
	t.Run("take fails", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "report.md", "Report")
		addPromptFiles(t, s, "report.md", map[string]string{"data.txt": "kept"})
		e := idleEngine(t, s)
		id, _ := queueWaitingFile(t, e, "report.md")
		original := writeQueue
		t.Cleanup(func() { writeQueue = original })
		writeQueue = func(*settings, *queueState) error { return errors.New("queue is read only") }
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		if err != nil || r == nil || len(e.queue.Entries) != 1 || e.queue.Entries[0].ID != id {
			t.Fatalf("failed take: run=%+v queue=%+v err=%v", r, e.queue.Entries, err)
		}
		if _, err := os.Stat(filepath.Join(queueDir(s), id, "files", "data.txt")); err != nil {
			t.Fatalf("failed take lost files: %v", err)
		}
	})
}

func TestPromptFilesByName(t *testing.T) {
	t.Run("renamed", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-report.md", "Waiting")
		addPromptFiles(t, s, "1a-report.md", map[string]string{"own.txt": "waiting files"})
		e := idleEngine(t, s)
		withQueue(t, e, queuedPrompt(81, "1a-report.md", "a", "upload", "", "Queued"))
		r := startQueuedNight(t, e)
		if len(r.Steps) != 2 || r.Steps[1].Name != "1a-report-2.md" || r.Steps[1].Files == nil {
			t.Fatalf("renamed step: %+v", r.Steps)
		}
		got, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, ".files", "1a-report-2.md", "own.txt"))
		if err != nil || string(got) != "waiting files" {
			t.Fatalf("renamed files: %q, %v", got, err)
		}
	})

	t.Run("over limit", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["files"]["max_mb"] = 1 })
		scheduleFile(t, s, "1a-large.md", "Large")
		addPromptFiles(t, s, "1a-large.md", map[string]string{"large.bin": strings.Repeat("x", (1<<20)+1)})
		got := captureEvents(t)
		e := idleEngine(t, s)
		e.mu.Lock()
		_, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		var start *startError
		if !errors.As(err, &start) || start.Reason != "invalid_prompt" || start.File != "1a-large.md" {
			t.Fatalf("large start: %#v", err)
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-large.md")); err != nil || len(got.named("prompt.files_refused")) != 1 {
			t.Fatalf("refused prompt changed or event missing: %v, %+v", err, got.all())
		}
	})

	t.Run("over limit in one source", func(t *testing.T) {
		team := t.TempDir()
		must(t, os.Mkdir(filepath.Join(team, "inbox"), 0750))
		write(t, filepath.Join(team, "inbox", "1a-small.md"), "Small")
		s := quietSettings(t, func(c config) { c["files"]["max_mb"] = 1 })
		s, err := effectiveWith(s.file, s.stored, s.contextSet, []map[string]any{{"id": "team", "kind": "folder", "path": team, "schedule_by_name": true}})
		must(t, err)
		scheduleFile(t, s, "1a-large.md", "Large")
		addPromptFiles(t, s, "1a-large.md", map[string]string{"large.bin": strings.Repeat("x", (1<<20)+1)})
		got := captureEvents(t)
		e := idleEngine(t, s)
		if r := startQueuedNight(t, e); len(r.Steps) != 1 || r.Steps[0].Name != "team.1a-small.md" {
			t.Fatalf("steps = %+v", r.Steps)
		}
		skipped := got.named("source.skipped")
		if len(skipped) != 1 || !is(skipped[0], "source", defaultSourceID) || !is(skipped[0], "reason", "invalid_prompt") || !is(skipped[0], "file", "1a-large.md") {
			t.Fatalf("skipped = %+v", skipped)
		}
	})

	t.Run("orphan", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		scheduleFile(t, s, "report.md", "Ignored")
		orphan := filepath.Join(s.folder("inbox"), "report")
		writeFilesTree(t, orphan, map[string][]byte{"ignored.txt": []byte("ignored")})
		e := idleEngine(t, s)
		startQueuedNight(t, e)
		if _, err := os.Stat(filepath.Join(orphan, "ignored.txt")); err != nil || !exists(filepath.Join(s.folder("inbox"), "report.md")) {
			t.Fatalf("ordinary folder or its ignored prompt was touched: %v", err)
		}
	})
}

func TestPromptFilesClear(t *testing.T) {
	t.Run("prompt replaced by link", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		other := filepath.Join(t.TempDir(), "other")
		write(t, other, "Run")
		path := filepath.Join(s.folder("inbox"), "1a-run.md")
		must(t, os.Symlink(other, path))
		got := captureEvents(t)
		e.clearInbox("run", []prompt{{Name: "1a-run.md", Raw: []byte("Run")}})
		if _, err := os.Lstat(path); err != nil || len(got.named("prompt.kept")) != 1 {
			t.Fatalf("cleared a replaced prompt through a link: %v", err)
		}
	})
	t.Run("empty folder", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-empty.md", "Empty")
		must(t, os.Mkdir(promptFilesPath(s, "1a-empty.md"), 0750))
		r := startQueuedNight(t, idleEngine(t, s))
		if r.Steps[0].Files != nil || exists(filepath.Join(s.folder("inbox"), "1a-empty.md")) {
			t.Fatal("an empty folder made the prompt run again")
		}
	})
	t.Run("removed", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		addPromptFiles(t, s, "1a-run.md", map[string]string{"data.txt": "data"})
		e := idleEngine(t, s)
		startQueuedNight(t, e)
		for _, path := range []string{filepath.Join(s.folder("inbox"), "1a-run.md"), promptFilesPath(s, "1a-run.md")} {
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s stayed: %v", path, err)
			}
		}
	})

	t.Run("changed", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		root := addPromptFiles(t, s, "1a-run.md", map[string]string{"data.txt": "before"})
		e := idleEngine(t, s)
		items, err := scanPrompts(s, s.folder("inbox"))
		must(t, err)
		staged := filepath.Join(t.TempDir(), "staged")
		items[0].Files, err = filesWalk(root, staged, limitsOf(s))
		must(t, err)
		items[0].FilesDir = staged
		write(t, filepath.Join(root, "data.txt"), "after")
		got := captureEvents(t)
		e.clearInbox("run", items)
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-run.md")); err != nil || len(got.named("prompt.kept")) != 1 {
			t.Fatalf("changed prompt was lost: %v, %+v", err, got.all())
		}
	})

	t.Run("prompt not removable", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		root := addPromptFiles(t, s, "1a-run.md", map[string]string{"data.txt": "data"})
		e := idleEngine(t, s)
		items, err := scanPrompts(s, s.folder("inbox"))
		must(t, err)
		staged := filepath.Join(t.TempDir(), "staged")
		items[0].Files, err = filesWalk(root, staged, limitsOf(s))
		must(t, err)
		items[0].FilesDir = staged
		original := removeInboxPrompt
		t.Cleanup(func() { removeInboxPrompt = original })
		removeInboxPrompt = func(string) error { return errors.New("busy") }
		e.clearInbox("run", items)
		if _, err := os.Stat(filepath.Join(root, "data.txt")); err != nil {
			t.Fatalf("folder was not restored: %v", err)
		}
	})

	t.Run("startup removes transaction", func(t *testing.T) {
		s := quietSettings(t, nil)
		leftover, err := os.MkdirTemp(s.folder("inbox"), ".nightagent-removing-run-*")
		must(t, err)
		write(t, filepath.Join(leftover, "data.txt"), "partial")
		_ = idleEngine(t, s)
		if exists(leftover) {
			t.Fatalf("startup kept transaction folder %s", filepath.Base(leftover))
		}
	})
}

func TestPromptFilesEnqueue(t *testing.T) {
	t.Run("reorder into orphan", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-one.md", "One")
		scheduleFile(t, s, "2a-two.md", "Two")
		addPromptFiles(t, s, "2a-one.md", map[string]string{"orphan": "stay"})
		if err := swapPrompts(s, "1a-one.md", "2a-two.md"); err == nil || !exists(filepath.Join(s.folder("inbox"), "1a-one.md")) {
			t.Fatal("reorder adopted an unrelated folder")
		}
	})
	t.Run("delete beside ordinary file", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-one.md", "One")
		path := promptFilesPath(s, "1a-one.md")
		write(t, path, "unrelated")
		reply := send(idleEngine(t, s), "DELETE", "/api/prompts/1a-one.md", "{}", nil)
		if reply.Code != 200 || !exists(path) {
			t.Fatalf("delete should only carry a folder: %d", reply.Code)
		}
	})
	t.Run("reorder", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-one.md", "One")
		scheduleFile(t, s, "2a-two.md", "Two")
		addPromptFiles(t, s, "1a-one.md", map[string]string{"one": "one"})
		addPromptFiles(t, s, "2a-two.md", map[string]string{"two": "two"})
		must(t, swapPrompts(s, "1a-one.md", "2a-two.md"))
		if !exists(filepath.Join(promptFilesPath(s, "2a-one.md"), "one")) || !exists(filepath.Join(promptFilesPath(s, "1a-two.md"), "two")) {
			t.Error("a reordered folder did not follow its prompt")
		}
	})
	t.Run("link race", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		source := addPromptFiles(t, s, "source.md", map[string]string{"data": "data"})
		original := linkPrompt
		t.Cleanup(func() { linkPrompt = original })
		linkPrompt = func(from, to string) error {
			if !exists(filepath.Join(promptFilesPath(s, "1a-back.md"), "data")) {
				t.Fatal("the prompt appeared before its folder")
			}
			write(t, to, "Other")
			return original(from, to)
		}
		err := e.enqueuePrompt(context.Background(), "", "1a-back.md", []byte("Back"), source, false)
		if !errors.Is(err, fs.ErrExist) || exists(promptFilesPath(s, "1a-back.md")) {
			t.Fatalf("failed link left the folder: %v", err)
		}
	})
	t.Run("rename into orphan", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-old.md", "Old")
		addPromptFiles(t, s, "1a-new.md", map[string]string{"orphan": "stay"})
		e := idleEngine(t, s)
		reply := send(e, "PUT", "/api/prompts/1a-new.md", `{"original":"1a-old.md","content":"New"}`, nil)
		if reply.Code != 409 || !exists(filepath.Join(s.folder("inbox"), "1a-old.md")) {
			t.Fatalf("adopted an unrelated folder: %d", reply.Code)
		}
	})
	t.Run("copies files before prompt", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		source := filepath.Join(t.TempDir(), "kept")
		writeFilesTree(t, source, map[string][]byte{"data.txt": []byte("data")})
		if err := e.enqueuePrompt(context.Background(), "", "1a-again.md", []byte("Again"), source, false); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(filepath.Join(promptFilesPath(s, "1a-again.md"), "data.txt")); err != nil || string(got) != "data" {
			t.Fatalf("enqueued files: %q, %v", got, err)
		}
	})

	t.Run("folder taken", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		source := filepath.Join(t.TempDir(), "kept")
		writeFilesTree(t, source, map[string][]byte{"data.txt": []byte("data")})
		must(t, os.Mkdir(promptFilesPath(s, "1a-again.md"), 0750))
		err := e.enqueuePrompt(context.Background(), "", "1a-again.md", []byte("Again"), source, false)
		if !errors.Is(err, fs.ErrExist) || exists(filepath.Join(s.folder("inbox"), "1a-again.md")) {
			t.Fatalf("taken folder: %v", err)
		}
	})

	t.Run("prompt taken cleans files", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		source := filepath.Join(t.TempDir(), "kept")
		writeFilesTree(t, source, map[string][]byte{"data.txt": []byte("data")})
		scheduleFile(t, s, "1a-again.md", "Existing")
		err := e.enqueuePrompt(context.Background(), "", "1a-again.md", []byte("Again"), source, false)
		if !errors.Is(err, fs.ErrExist) || exists(promptFilesPath(s, "1a-again.md")) {
			t.Fatalf("taken prompt: %v, folder=%t", err, exists(promptFilesPath(s, "1a-again.md")))
		}
	})

	t.Run("prompt api", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-old.md", "Old")
		addPromptFiles(t, s, "1a-old.md", map[string]string{"data.txt": "data"})
		e := idleEngine(t, s)
		must(t, os.Mkdir(promptFilesPath(s, "1a-new.md"), 0750))
		blocked := send(e, http.MethodPut, "/api/prompts/1a-new.md", `{"original":"1a-old.md","content":"New"}`, nil)
		if blocked.Code != http.StatusConflict || !exists(filepath.Join(s.folder("inbox"), "1a-old.md")) {
			t.Fatalf("folder conflict answered %d", blocked.Code)
		}
		must(t, os.Remove(promptFilesPath(s, "1a-new.md")))
		renamed := send(e, http.MethodPut, "/api/prompts/1a-new.md", `{"original":"1a-old.md","content":"New"}`, nil)
		if renamed.Code != http.StatusOK || !exists(filepath.Join(promptFilesPath(s, "1a-new.md"), "data.txt")) {
			t.Fatalf("rename answered %d: %s", renamed.Code, renamed.Body)
		}
		deleted := send(e, http.MethodDelete, "/api/prompts/1a-new.md", `{}`, nil)
		if deleted.Code != http.StatusOK || exists(promptFilesPath(s, "1a-new.md")) {
			t.Fatalf("delete answered %d: %s", deleted.Code, deleted.Body)
		}
	})

	t.Run("history put back", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		p := historyPromptWithFiles(t, s, "1a-kept.md", "Kept", map[string][]byte{"nested/data.txt": []byte("history")})
		run := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", p)
		response, answer := historyCall(t, e, http.MethodPost, "/api/history/enqueue", fmt.Sprintf(`{"items":[{"run":%q,"step":%q}]}`, run, p.Name))
		if response.Code != http.StatusOK {
			t.Fatalf("history enqueue answered %d: %v", response.Code, answer)
		}
		got, err := os.ReadFile(filepath.Join(promptFilesPath(s, p.Name), "nested", "data.txt"))
		if err != nil || string(got) != "history" {
			t.Fatalf("history files put back as %q: %v", got, err)
		}
	})
}
