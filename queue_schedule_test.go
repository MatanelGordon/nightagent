package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestQueueRequireRun(t *testing.T) {
	for _, test := range []struct{ path, body string }{
		{"/api/queue", queueUpload("plan.md", "Plan", `"new_chain":true,"require_run":true`)},
		{"/api/queue", queueUpload("plan.md", "Plan", `"new_chain":true,"require_run":true,"dry_run":true`)},
		{"/api/queue/import", `{"require_run":true}`},
	} {
		t.Run(test.path, func(t *testing.T) {
			e := idleEngine(t, nightlySettings(t))
			scheduleFile(t, e.s, "1a-plan.md", "Plan")
			staged := queueFilesStaged
			t.Cleanup(func() { queueFilesStaged = staged })
			queueFilesStaged = func() {
				queueFilesStaged = staged
				queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", `{"schedule":{"days":[]}}`), http.StatusOK, "")
			}
			wantUnmoved(t, e, func() {
				queueWant(t, queueCall(t, e, http.MethodPost, test.path, test.body), http.StatusConflict, "no_run")
			})
			if len(e.s.list("schedule", "days")) != 0 {
				t.Fatal("the schedule did not change during staging")
			}
		})
	}
	t.Run("off before reading the source", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		for _, path := range []string{"/api/queue", "/api/queue/import"} {
			body := `{"source":"gone","require_run":true}`
			if path == "/api/queue" {
				body = `{"source":"gone","file":"1a-plan.md","new_chain":true,"require_run":true}`
			}
			queueWant(t, queueCall(t, e, http.MethodPost, path, body), http.StatusConflict, "no_run")
		}
	})
	t.Run("fault", func(t *testing.T) {
		e := idleEngine(t, nightlySettings(t))
		e.fault = errors.New("cannot save")
		body := queueUpload("plan.md", "Plan", `"new_chain":true,"require_run":true`)
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", body), http.StatusConflict, "no_run")
	})
}

func TestSettingsQueueWaiting(t *testing.T) {
	e := modelsAPIEngine(t, "schedule:\n  days: [Friday]\n")
	tag := settingsTag(t, e)
	before := string(mustRead(t, e.s.file))
	uploadTwo(t, e)
	body := `{"schedule":{"days":[]},"budget":{"max_retries":4}}`
	response := send(e, http.MethodPut, "/api/settings", body, func(r *http.Request) { r.Header.Set("If-Match", tag) })
	queueWant(t, response, http.StatusConflict, "queue_waiting")
	if settingsTag(t, e) != tag || string(mustRead(t, e.s.file)) != before {
		t.Fatal("a refused save changed the settings")
	}
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", body), http.StatusOK, "")
}

func TestWaitingBlocked(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	prompts(t, s, map[string]string{"1a-empty.md": "", "1b-valid.md": "Valid", "draft.md": "Draft"})
	check := func(blocked ...string) {
		t.Helper()
		want := map[string]bool{}
		for _, name := range blocked {
			want[name] = true
		}
		waiting := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/waiting", ""), http.StatusOK, "")
		for _, raw := range waiting["items"].([]any) {
			item := raw.(map[string]any)
			name := item["name"].(string)
			if (item["blocked"] == true) != want[name] || item["runs"] != (!want[name] && name != "draft.md") {
				t.Errorf("unexpected eligibility for %v", item)
			}
			delete(want, name)
		}
		if len(want) != 0 {
			t.Errorf("missing blocked files %v", want)
		}
	}
	check("1a-empty.md", "1b-valid.md")
	scheduleFile(t, s, "2a-next.md", "Next")
	inbox, _ := e.sourceNamed("")
	inbox.(*folderSource).setHeld([]folderTaken{{Name: "1a-empty.md"}}, nil)
	check("1a-empty.md", "2a-next.md")
}

func TestStatusFolderLock(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	list := readFolder
	t.Cleanup(func() { readFolder = list })
	reached, release, done := make(chan struct{}), make(chan struct{}), make(chan int, 1)
	readFolder = func(dir string) ([]os.DirEntry, error) {
		close(reached)
		<-release
		return list(dir)
	}
	defer func() { close(release); waitFolders(t) }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		done <- send(e, http.MethodGet, "/api/status", "", func(r *http.Request) {
			*r = *r.WithContext(ctx)
		}).Code
	}()
	waitReached(t, reached)
	if !e.mu.TryLock() {
		t.Fatal("the engine is locked while status lists the folder")
	}
	e.mu.Unlock()
	cancel()
	select {
	case code := <-done:
		if code != http.StatusOK {
			t.Errorf("status answered %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("status still waits for the folder")
	}
}

func holdForManualStart(e *engine) {
	e.startToken = "collecting"
	dispatchNight(e, friday(e.s, "17:00:01"))
	e.startToken = ""
}

func TestQueueRefusedNight(t *testing.T) {
	s := nightlySettings(t)
	e := idleEngine(t, s)
	holdForManualStart(e)
	unfinishedRun(t, e, "manual")
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", `{"schedule":{"days":[]}}`), http.StatusOK, "")

	// A refused night polls the Inbox without the engine lock to decide
	// whether there was anything to miss.
	list := readFolder
	t.Cleanup(func() { readFolder = list })
	polled := make(chan error, 1)
	readFolder = func(dir string) ([]os.DirEntry, error) {
		e.mu.Lock()
		polled <- e.checkQueueRun(true)
		e.mu.Unlock()
		return list(dir)
	}
	dispatchNight(e, friday(s, "17:00:02"))
	select {
	case err := <-polled:
		var issue *scheduleError
		if !errors.As(err, &issue) || issue.Code != "no_run" {
			t.Fatalf("scheduling during the poll = %v, want no_run", err)
		}
	default:
		t.Fatal("the refused night did not poll the Inbox")
	}
}

func TestQueueFailedNight(t *testing.T) {
	s := nightlySettings(t)
	src := finishingSource{memorySource: namedMemorySource("lab", time.Second), reached: make(chan struct{}), hold: make(chan struct{})}
	e := withSources(t, s, src)
	scheduleFile(t, s, "1a-empty.md", "")
	holdForManualStart(e)

	done := make(chan struct{})
	go func() {
		dispatchNight(e, friday(s, "17:00:02"))
		close(done)
	}()
	defer func() { close(src.hold); <-done }()
	waitReached(t, src.reached)
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", `{"schedule":{"days":[]}}`), http.StatusOK, "")
	body := queueUpload("plan.md", "Plan", `"new_chain":true,"require_run":true`)
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", body), http.StatusConflict, "no_run")
}
