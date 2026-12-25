package main

import (
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestQueueDraftChanges(t *testing.T) {
	for _, change := range []string{"delete", "edit", "attachment"} {
		t.Run("retained "+change, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			scheduleFile(t, s, "1a-own.md", "Own")
			addPromptFiles(t, s, "1a-own.md", map[string]string{"a.txt": "Old"})
			queueWaitingFile(t, e, "1a-own.md")
			uploadTwo(t, e)
			before := folderTexts(t, queueDir(s))
			onLink(t, 1, func() error {
				path := filepath.Join(s.folder("inbox"), "1a-own.md")
				if change == "delete" {
					return os.Remove(path)
				}
				if change == "attachment" {
					path = filepath.Join(s.folder("inbox"), "1a-own.files", "a.txt")
				}
				return os.WriteFile(path, []byte("New"), 0640)
			})
			moveToDrafts(t, e, http.StatusConflict, "waiting_changed")
			if !maps.Equal(before, folderTexts(t, queueDir(s))) || len(inboxTexts(t, s)) > 1 {
				t.Fatal("the queued copies changed or a draft was left behind")
			}
		})
	}
	t.Run("edit before sync fails", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		uploadTwo(t, e)
		sync := syncInboxFolder
		t.Cleanup(func() { syncInboxFolder = sync })
		syncInboxFolder = func(dir string) error {
			write(t, filepath.Join(dir, "one.md"), "Edited")
			return os.ErrPermission
		}
		moveToDrafts(t, e, http.StatusInternalServerError, "internal_error")
		if inboxTexts(t, e.s)["one.md"] != "Edited" || len(e.queue.Entries) != 2 {
			t.Fatal("an edit or a queued copy was lost")
		}
	})
	for _, change := range []string{"edit", "replace", "attachment"} {
		t.Run("rollback "+change, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			run := enqueueRun(t, e, s, historyPromptWithFiles(t, s, "1c-files.md", "Files", map[string][]byte{"a.txt": []byte("Old")}))
			response, answer := queuePost(t, e, `{"history":{"run":"`+run+`","step":"1c-files.md"},"new_chain":true}`)
			queuePostedID(t, response, answer)
			uploadTwo(t, e)
			text, attachment := "Files", "Old"
			onLink(t, 2, func() error {
				path := filepath.Join(s.folder("inbox"), "files.md")
				switch change {
				case "edit":
					text = "Other"
					write(t, path, text)
				case "replace":
					info, err := os.Stat(path)
					must(t, err)
					must(t, atomic(path, []byte(text), 0640))
					must(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
				case "attachment":
					attachment = "New"
					file := filepath.Join(s.folder("inbox"), "files.files", "a.txt")
					must(t, os.Chmod(file, 0640))
					write(t, file, attachment)
				}
				response, answer := queuePost(t, e, queueUpload("late.md", "Late", `"new_chain":true`))
				queuePostedID(t, response, answer)
				return nil
			})
			moveToDrafts(t, e, http.StatusPreconditionFailed, "queue_changed")
			want := map[string]string{"./": "", "files.md": text, "files.files/": "", "files.files/a.txt": attachment}
			if got := folderTexts(t, s.folder("inbox")); !maps.Equal(got, want) {
				t.Errorf("inbox = %q, want %q", got, want)
			}
		})
	}
}

func TestDraftCollision(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	onLink(t, 1, func() error {
		if !e.mu.TryLock() {
			t.Fatal("the engine is locked while saving the draft")
		}
		e.mu.Unlock()
		return os.WriteFile(filepath.Join(e.s.folder("inbox"), "plan.md"), []byte("History"), 0640)
	})
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/prompts/1a-plan.md", `{"content":"Plan","draft":true}`), http.StatusConflict, "name_taken")
	if got := inboxTexts(t, e.s)["plan.md"]; got != "History" {
		t.Errorf("the other prompt became %q", got)
	}
}

func TestHistoryDetachedDraft(t *testing.T) {
	s := quietSettings(t, nil)
	replacement := namedMemorySource("lab", time.Second)
	e := withSources(t, s, replacement)
	run := enqueueRun(t, e, s, historyPromptWithFiles(t, s, "1a-plan.md", "Plan", map[string][]byte{"a.txt": []byte("Data")}))
	st := e.getRun(run).Steps[0]
	st.Source, st.Detached = "lab", true
	put := func(extra string, status int, code string) {
		t.Helper()
		body := `{"draft":true,"items":[{"run":"` + run + `","step":"1a-plan.md"` + extra + `}]}`
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/history/enqueue", body), status, code)
	}
	put("", http.StatusConflict, "source_gone")
	put(`,"source":""`, http.StatusOK, "")
	if len(replacement.prompts) != 0 || folderTexts(t, s.folder("inbox"))["plan.files/a.txt"] != "Data" {
		t.Fatal("the prompt and its files belong only in the Inbox")
	}
}

func TestHistoryReusedSource(t *testing.T) {
	s := quietSettings(t, nil)
	e := withSources(t, s, namedMemorySource("lab", time.Second))
	run := enqueueRun(t, e, s, historyInboxPrompt(s, "1a-plan.md", "Plan"))
	e.getRun(run).Steps[0].Source = "lab"
	replacement := namedMemorySource("lab", time.Second)
	open := openArchived
	t.Cleanup(func() { openArchived = open })
	openArchived = func(s *settings, runID, stepName string) (*os.File, os.FileInfo, error) {
		installSource(e, replacement)
		return open(s, runID, stepName)
	}
	body := `{"draft":true,"items":[{"run":"` + run + `","step":"1a-plan.md"}]}`
	reply := queueCall(t, e, http.MethodPost, "/api/history/enqueue", body)
	if len(replacement.prompts) != 0 {
		t.Error("the replacement source received the archived prompt")
	}
	queueWant(t, reply, http.StatusConflict, "source_gone")
}
