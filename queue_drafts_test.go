package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func moveToDrafts(t *testing.T, e *engine, status int, code string) map[string]any {
	t.Helper()
	return queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/drafts", `{}`), status, code)
}

// draftNames are the drafts of an answer, as source/name.
func draftNames(answer map[string]any) []string {
	var names []string
	for _, draft := range answer["drafts"].([]any) {
		draft := draft.(map[string]any)
		names = append(names, fmt.Sprintf("%s/%s", draft["source"], draft["name"]))
	}
	return names
}

// folderTexts is every file below dir, hidden ones too, with its bytes.
func folderTexts(t *testing.T, dir string) map[string]string {
	t.Helper()
	texts := map[string]string{}
	must(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if entry.IsDir() {
			texts[rel+"/"] = ""
			return err
		}
		texts[rel] = string(mustRead(t, path))
		return err
	}))
	return texts
}

// wantUnmoved runs a request that must change neither the queue nor the inbox.
func wantUnmoved(t *testing.T, e *engine, request func()) {
	t.Helper()
	inbox, queue := folderTexts(t, e.s.folder("inbox")), folderTexts(t, queueDir(e.s))
	request()
	if got := folderTexts(t, e.s.folder("inbox")); !maps.Equal(got, inbox) {
		t.Errorf("the inbox holds %q, want %q", got, inbox)
	}
	if got := folderTexts(t, queueDir(e.s)); !maps.Equal(got, queue) {
		t.Errorf("the queue folder holds %q, want %q", got, queue)
	}
}

// onLink runs do before the nth prompt gets its name in a folder. An error of
// do is the error of that write.
func onLink(t *testing.T, nth int, do func() error) {
	t.Helper()
	link, calls := linkPrompt, 0
	t.Cleanup(func() { linkPrompt = link })
	linkPrompt = func(from, to string) error {
		if calls++; calls == nth {
			if err := do(); err != nil {
				return err
			}
		}
		return link(from, to)
	}
}

func uploadTwo(t *testing.T, e *engine) {
	t.Helper()
	for _, name := range []string{"1a-one.md", "1b-two.md"} {
		response, answer := queuePost(t, e, queueUpload(name, "Text of "+name, `"new_chain":true`))
		queuePostedID(t, response, answer)
	}
}

func TestQueueDraftsMove(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	binary := map[string][]byte{"data/raw.bin": {0, 1, 0xff, '\r', '\n'}}
	run := enqueueRun(t, e, s, historyPromptWithFiles(t, s, "2a-report.md", "\uFEFFReport \r\n", binary))
	scheduleFile(t, s, "1a-own.md", "Own")
	addPromptFiles(t, s, "1a-own.md", map[string]string{"own.txt": "own file"})
	scheduleFile(t, s, "1c-changed.md", "Before")
	scheduleFile(t, s, "1d-files.md", "Same text")
	addPromptFiles(t, s, "1d-files.md", map[string]string{"a.txt": "before"})
	for _, body := range []string{
		`{"file":"1a-own.md","new_chain":true}`,
		`{"history":{"run":"` + run + `","step":"2a-report.md"},"after":["1a"]}`,
		`{"file":"1c-changed.md","new_chain":true}`,
		`{"file":"1d-files.md","new_chain":true}`,
		queueUpload("3b-report.md", "Uploaded", `"new_chain":true`),
	} {
		response, answer := queuePost(t, e, body)
		queuePostedID(t, response, answer)
	}
	scheduleFile(t, s, "1c-changed.md", "After, by hand")
	addPromptFiles(t, s, "1d-files.md", map[string]string{"a.txt": "after!"})
	got := captureEvents(t)

	response := queueCall(t, e, http.MethodPost, "/api/queue/drafts", `{}`)
	answer := queueWant(t, response, http.StatusOK, "")
	if names, want := draftNames(answer), []string{"/1a-own.md", "/report.md", "/changed.md", "/files.md", "/report-2.md"}; !slices.Equal(names, want) {
		t.Errorf("drafts = %q, want %q", names, want)
	}
	queue := answer["queue"].(map[string]any)
	if len(queue["entries"].([]any)) != 0 || response.Header().Get("ETag") != `"`+fieldText(queue["revision"])+`"` {
		t.Errorf("queue = %v, ETag %s", queue, response.Header().Get("ETag"))
	}
	if left := queueLeftoverNames(t, s); len(left) != 0 {
		t.Errorf("the queue folder keeps %q", left)
	}
	want := map[string]string{
		"./": "", "1a-own.md": "Own", "1a-own.files/": "", "1a-own.files/own.txt": "own file",
		"report.md": "\uFEFFReport \r\n", "report.files/": "", "report.files/data/": "", "report.files/data/raw.bin": string(binary["data/raw.bin"]),
		"1c-changed.md": "After, by hand", "changed.md": "Before",
		"1d-files.md": "Same text", "1d-files.files/": "", "1d-files.files/a.txt": "after!",
		"files.md": "Same text", "files.files/": "", "files.files/a.txt": "before", "report-2.md": "Uploaded",
	}
	if inbox := folderTexts(t, s.folder("inbox")); !maps.Equal(inbox, want) {
		t.Errorf("inbox = %q\nwant %q", inbox, want)
	}
	if saved := got.named("prompt.saved"); len(saved) != 4 || !is(saved[0], "file", "report.md") || !is(saved[0], "created", true) {
		t.Errorf("saved: %+v", saved)
	}

	// The waiting files are files like any others again, and no start takes a draft.
	var taken []string
	for _, p := range startQueuedNight(t, e).Steps {
		taken = append(taken, p.Name)
	}
	slices.Sort(taken)
	if want := []string{"1a-own.md", "1c-changed.md", "1d-files.md"}; !slices.Equal(taken, want) {
		t.Errorf("the next start takes %q, want %q", taken, want)
	}
	if answer = moveToDrafts(t, e, http.StatusOK, ""); len(answer["drafts"].([]any)) != 0 {
		t.Errorf("an empty queue gave %v", answer)
	}
}

func TestQueueDraftsNames(t *testing.T) {
	s := quietSettings(t, nil)
	prompts(t, s, map[string]string{"plan.md": "Taken", "other.txt": "Owns other.files"})
	addPromptFiles(t, s, "other.txt", map[string]string{"a.txt": "a"})
	e := idleEngine(t, s)
	for i := range 30 {
		response, answer := queuePost(t, e, queueUpload(fmt.Sprintf("%da-plan.md", i+1), fmt.Sprint("Plan ", i+1), `"new_chain":true`))
		queuePostedID(t, response, answer)
	}
	response, answer := queuePost(t, e, queueUpload("1b-other.md", "Other", `"new_chain":true`))
	queuePostedID(t, response, answer)

	names := draftNames(moveToDrafts(t, e, http.StatusOK, ""))
	if len(names) != 31 || names[0] != "/plan-2.md" || names[29] != "/plan-31.md" || names[30] != "/other-2.md" {
		t.Fatalf("drafts = %q", names)
	}
	if texts := inboxTexts(t, s); texts["plan.md"] != "Taken" || texts["plan-2.md"] != "Plan 1" || texts["plan-31.md"] != "Plan 30" || texts["other-2.md"] != "Other" {
		t.Fatalf("inbox = %q", texts)
	}
}

// TestQueueDraftsAllOrNone: whatever fails, the queue and the inbox stay as they were.
func TestQueueDraftsAllOrNone(t *testing.T) {
	twoWithFiles := func(t *testing.T) *engine {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		run := enqueueRun(t, e, s, historyPromptWithFiles(t, s, "1c-files.md", "Files", map[string][]byte{"a.txt": []byte("a")}))
		response, answer := queuePost(t, e, `{"history":{"run":"`+run+`","step":"1c-files.md"},"new_chain":true}`)
		queuePostedID(t, response, answer)
		uploadTwo(t, e)
		return e
	}

	t.Run("a write fails in the middle", func(t *testing.T) {
		e := twoWithFiles(t)
		onLink(t, 2, func() error { return &os.LinkError{Op: "link", Err: syscall.ENOSPC} })
		wantUnmoved(t, e, func() { moveToDrafts(t, e, http.StatusInternalServerError, "internal_error") })
		moveToDrafts(t, e, http.StatusOK, "") // The person tries again.
	})

	t.Run("the inbox cannot be synced", func(t *testing.T) {
		e := twoWithFiles(t)
		t.Cleanup(func() { syncInboxFolder = syncFolder })
		syncInboxFolder = func(string) error { return syscall.EIO }
		wantUnmoved(t, e, func() { moveToDrafts(t, e, http.StatusInternalServerError, "internal_error") })
	})

	t.Run("the queue cannot be saved", func(t *testing.T) {
		e := twoWithFiles(t)
		save := writeQueue
		t.Cleanup(func() { writeQueue = save })
		writeQueue = func(*settings, *queueState) error { return errors.New("no space left") }
		wantUnmoved(t, e, func() { moveToDrafts(t, e, http.StatusInternalServerError, "internal_error") })
	})

	t.Run("the request ends", func(t *testing.T) {
		e := twoWithFiles(t)
		ctx, cancel := context.WithCancel(t.Context())
		onLink(t, 1, func() error { cancel(); return nil })
		wantUnmoved(t, e, func() {
			answer := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/queue/drafts", strings.NewReader(`{}`)).WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			e.handler().ServeHTTP(answer, req)
			if answer.Code < 500 {
				t.Errorf("answered %d: %s", answer.Code, answer.Body)
			}
		})
	})

	t.Run("the queue changes meanwhile", func(t *testing.T) {
		for name, change := range map[string]func(*testing.T, *engine){
			"another prompt": func(t *testing.T, e *engine) {
				response, answer := queuePost(t, e, queueUpload("late.md", "Late", `"new_chain":true`))
				queuePostedID(t, response, answer)
			},
			"a start": func(t *testing.T, e *engine) { startQueuedNight(t, e) },
		} {
			t.Run(name, func(t *testing.T) {
				e := twoWithFiles(t)
				inbox := folderTexts(t, e.s.folder("inbox"))
				onLink(t, 2, func() error { change(t, e); return nil })
				moveToDrafts(t, e, http.StatusPreconditionFailed, "queue_changed")
				if got := folderTexts(t, e.s.folder("inbox")); !maps.Equal(got, inbox) {
					t.Errorf("left behind: %q", got)
				}
				if want := map[string]int{"another prompt": 4, "a start": 0}[name]; len(e.queue.Entries) != want {
					t.Errorf("%d prompts are queued, want %d", len(e.queue.Entries), want)
				}
			})
		}
	})

	t.Run("an old revision", func(t *testing.T) {
		e := twoWithFiles(t)
		wantUnmoved(t, e, func() {
			answer := send(e, http.MethodPost, "/api/queue/drafts", `{}`, func(r *http.Request) { r.Header.Set("If-Match", `"0123456789abcdef"`) })
			queueWant(t, answer, http.StatusPreconditionFailed, "queue_changed")
		})
	})

	t.Run("a name that a start would take", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) { c["chains"]["pattern"] = anyPosition }))
		response, answer := queuePost(t, e, queueUpload("1a-2b-plan.md", "Plan", `"new_chain":true`))
		queuePostedID(t, response, answer)
		wantUnmoved(t, e, func() { moveToDrafts(t, e, http.StatusUnprocessableEntity, "invalid_name") })
	})
}

// TestQueueDraftsUnsynced: when a power loss may bring back either queue, the
// drafts stay, so that no prompt is lost.
func TestQueueDraftsUnsynced(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	uploadTwo(t, e)
	unsyncedQueueWrites(t)
	moveToDrafts(t, e, http.StatusInternalServerError, "internal_error")
	writeQueue = saveQueue
	e = restartQueue(t, e, s)
	texts := inboxTexts(t, s)
	if len(e.queue.Entries) != 0 || texts["one.md"] != "Text of 1a-one.md" || texts["two.md"] != "Text of 1b-two.md" {
		t.Fatalf("after the restart %d prompts are queued and the inbox holds %q", len(e.queue.Entries), texts)
	}
}

func TestQueueDraftsInbox(t *testing.T) {
	inboxWith := func(t *testing.T, change func(*sourceConfig)) *engine {
		t.Helper()
		e, src := remoteQueueEngine(t)
		response, answer := queuePost(t, e, queueFromLab["schedule"][1])
		queuePostedID(t, response, answer)
		config := e.s.defaultSource()
		change(&config)
		inbox, err := openFolderSource(config, sourceEnv{Settings: e.s})
		must(t, err)
		installSource(e, inbox)
		if string(src.prompts["1a-waiting.md"]) != "Waiting" {
			t.Fatal("the lab lost its prompt")
		}
		return e
	}
	for name, change := range map[string]func(*sourceConfig){
		"off":       func(c *sourceConfig) { c.Enabled = false },
		"read only": func(c *sourceConfig) { c.ReadOnly = true },
	} {
		t.Run(name, func(t *testing.T) {
			e := inboxWith(t, change)
			if names := draftNames(moveToDrafts(t, e, http.StatusOK, "")); !slices.Equal(names, []string{"lab/1a-waiting.md"}) {
				t.Fatalf("a prompt that still waits in its source needs no inbox: %q", names)
			}
			uploadTwo(t, e)
			wantUnmoved(t, e, func() { moveToDrafts(t, e, http.StatusConflict, "source_gone") })
		})
	}
}

func TestQueueDraftsSources(t *testing.T) {
	queued := func(t *testing.T) (*engine, *memorySource) {
		t.Helper()
		e, src := remoteQueueEngine(t)
		response, answer := queuePost(t, e, queueFromLab["schedule"][1])
		queuePostedID(t, response, answer)
		return e, src
	}

	t.Run("removed", func(t *testing.T) {
		e, _ := queued(t)
		if status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody("keep", e.queue.Revision), sourcesTag(t, e)); status != http.StatusOK {
			t.Fatalf("removal answered %d: %s", status, raw)
		}
		names := draftNames(moveToDrafts(t, e, http.StatusOK, ""))
		if len(names) != 1 || !strings.HasPrefix(names[0], "/") || inboxTexts(t, e.s)[names[0][1:]] != "Waiting" {
			t.Fatalf("drafts = %q, inbox = %q", names, inboxTexts(t, e.s))
		}
	})

	t.Run("held by another start", func(t *testing.T) {
		e, src := queued(t)
		src.held["1a-waiting.md"] = true
		if names := draftNames(moveToDrafts(t, e, http.StatusOK, "")); len(names) != 1 || strings.HasPrefix(names[0], "lab/") {
			t.Fatalf("drafts = %q", names)
		}
	})

	t.Run("down", func(t *testing.T) {
		e, src := queued(t)
		src.down = true
		wantUnmoved(t, e, func() { moveToDrafts(t, e, http.StatusServiceUnavailable, "source_unavailable") })
	})

	t.Run("slow", func(t *testing.T) {
		e, src := queued(t)
		release, reached := make(chan struct{}), make(chan struct{}, 1)
		src.slow, src.reached = release, reached
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- queueCall(t, e, http.MethodPost, "/api/queue/drafts", `{}`) }()
		waitReached(t, reached)
		if !e.mu.TryLock() {
			close(release)
			t.Fatal("the source is read while the engine lock is held")
		}
		e.mu.Unlock()
		close(release)
		select {
		case answer := <-done:
			queueWant(t, answer, http.StatusOK, "")
		case <-time.After(5 * time.Second):
			t.Fatal("no answer")
		}
	})
}
