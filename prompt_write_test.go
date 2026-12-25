package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPromptCreateCollision(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	// The draft wins the name between the ordinary PUT's lookup and link.
	onLink(t, 1, func() error {
		return os.WriteFile(filepath.Join(e.s.folder("inbox"), "plan.md"), []byte("Draft"), 0640)
	})
	reply := queueCall(t, e, http.MethodPut, "/api/prompts/plan.md", `{"content":"Other"}`)
	if got := inboxTexts(t, e.s)["plan.md"]; got != "Draft" {
		t.Errorf("the draft became %q", got)
	}
	answer := queueWant(t, reply, http.StatusConflict, "name_taken")
	if answer["error"] != waitingNameTaken("plan.md") {
		t.Errorf("taken name = %v", answer)
	}
}

func failDraftSync(t *testing.T, edit bool) {
	t.Helper()
	sync := syncInboxFolder
	t.Cleanup(func() { syncInboxFolder = sync })
	syncInboxFolder = func(dir string) error {
		if edit {
			write(t, filepath.Join(dir, "plan.md"), "Edit")
		}
		return os.ErrPermission
	}
}

func TestPromptDraftRollback(t *testing.T) {
	for _, edit := range []bool{false, true} {
		e := idleEngine(t, quietSettings(t, nil))
		failDraftSync(t, edit)
		reply := queueCall(t, e, http.MethodPut, "/api/prompts/1a-plan.md", `{"content":"Plan","draft":true}`)
		queueWant(t, reply, http.StatusInternalServerError, "internal_error")
		if got, exists := inboxTexts(t, e.s)["plan.md"]; exists != edit || edit && got != "Edit" {
			t.Errorf("edit = %t, after rollback got %q", edit, got)
		}
	}
}

type promptRequestBody struct {
	io.ReadCloser
	check func()
}

func (b promptRequestBody) Read(p []byte) (int, error) {
	b.check()
	return b.ReadCloser.Read(p)
}

func TestPromptBodyLocks(t *testing.T) {
	for _, test := range []struct{ method, path, body string }{
		{"PUT", "/api/sources/lab/prompts/plan.md", `{"content":"Plan"}`},
		{"DELETE", "/api/sources/lab/prompts/old.md", `{}`},
		{"PUT", "/api/prompts/plan.md", `{"content":"Plan"}`},
		{"PUT", "/api/sources/default/prompts/plan.md", `{"content":"Plan"}`},
		{"POST", "/api/prompts/reorder", `{"first":"1a-one.md","second":"2a-two.md"}`},
		{"PUT", "/api/prompts/1a-one.md/files/input.txt", "Data"},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			lab := namedMemorySource("lab", time.Second)
			lab.prompts["old.md"] = []byte("Old")
			e := withSources(t, quietSettings(t, nil), lab)
			prompts(t, e.s, map[string]string{"1a-one.md": "One", "2a-two.md": "Two"})
			read := false
			reply := send(e, test.method, test.path, test.body, func(r *http.Request) {
				if strings.Contains(test.path, "/files/") {
					r.Header.Set("Content-Type", "application/octet-stream")
				}
				r.Body = promptRequestBody{r.Body, func() {
					read = true
					if !e.draftMu.TryLock() {
						t.Error("Move to drafts is blocked by the request body")
					} else {
						e.draftMu.Unlock()
					}
				}}
			})
			if !read || reply.Code != http.StatusOK {
				t.Fatalf("read = %t, answered %d %s", read, reply.Code, reply.Body)
			}
		})
	}
}

func TestHistoryDraftRollback(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	run := enqueueRun(t, e, s, historyPromptWithFiles(t, s, "1a-plan.md", "Plan", map[string][]byte{"a.txt": []byte("Data")}))
	failDraftSync(t, true)
	body := `{"draft":true,"items":[{"run":"` + run + `","step":"1a-plan.md"}]}`
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/history/enqueue", body), http.StatusInternalServerError, "internal_error")
	got := folderTexts(t, s.folder("inbox"))
	if got["plan.md"] != "Edit" || got["plan.files/a.txt"] != "Data" {
		t.Errorf("after rollback got %q", got)
	}
}
