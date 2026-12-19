package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The rows of section 3 of tests.md that log-service causes: the service,
// requests, settings, prompts and the connection tests. The schedules are in
// recurring_events_test.go.

var _ = addEventCases(
	eventCase{event: "service.started", variant: "serve", cause: startServe},
	eventCase{event: "service.started", variant: "run-now", cause: finishRunNow},
	eventCase{event: "service.stopped", variant: "signal", cause: func(t *testing.T, got *capturedEvents) { stopBySignal(t, got, 1) }},
	eventCase{event: "service.stopped", variant: "finished", cause: finishRunNow},
	eventCase{event: "service.failed", variant: "port_taken", cause: failPortTaken},
	eventCase{event: "service.failed", variant: "listener_closed", cause: failListenerClosed},
	eventCase{event: "service.failed", variant: "share_held", cause: failShareHeld},
	eventCase{event: "service.failed", variant: "run_unreadable", cause: failRunUnreadable},
	eventCase{event: "server.problem", cause: serverPanics},
	eventCase{event: "schedule.unavailable", cause: recurringUnavailable},
)

// startServe: service.started has the real port, and comes after the port is open.
func startServe(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["server"]["base_path"] = "/night"
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opened := false
	service := startService(t, ctx, s, func() { opened = true })
	started, ok := got.waitFor("service.started", 5*time.Second)
	if !ok || !opened {
		t.Fatal("no service.started after the port was open")
	}
	address := service.listener.Addr().String()
	if started.Data["mode"] != "serve" || started.Data["address"] != address || started.Data["version"] != version || !same(started.Data["runs"], 0) || started.Data["previous_stop"] == "" {
		t.Errorf("started: %+v", started.Data)
	}
	if want := "NightAgent " + version + " listening on " + address + "/night"; started.Message != want {
		t.Errorf("message %q, want %q", started.Message, want)
	}
	cancel()
	must(t, service.wait(t))
}

// finishRunNow: run-now writes service.started without an address, and ends
// with service.stopped, reason finished.
func finishRunNow(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	captureOutput(t, func() { must(t, runNow(context.Background(), s)) })
	started := got.named("service.started")
	if len(started) != 1 || started[0].Data["mode"] != "run-now" || started[0].Data["address"] != "" {
		t.Fatalf("started: %+v", started)
	}
	stopped := wantLast(t, got, "service.stopped")
	if stopped.Data["mode"] != "run-now" || stopped.Data["reason"] != "finished" {
		t.Errorf("stopped: %+v", stopped.Data)
	}
	if len(runsOnShare(s)) != 1 {
		t.Errorf("runs: %v", runsOnShare(s))
	}
	wantShareFree(t, s)
}

// stopBySignal sends SIGTERM to the service, as systemd does, once or more.
func stopBySignal(t *testing.T, got *capturedEvents, times int) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	ctx, stop := stopContext()
	defer stop()
	service := startService(t, ctx, s, nil)
	if _, ok := got.waitFor("service.started", 5*time.Second); !ok {
		t.Fatal("no service.started")
	}
	must(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
	<-ctx.Done()
	for i := 1; i < times; i++ {
		must(t, syscall.Kill(os.Getpid(), syscall.SIGTERM))
	}
	must(t, service.wait(t))
	stopped := wantLast(t, got, "service.stopped")
	if stopped.Data["mode"] != "serve" || stopped.Data["reason"] != "signal" {
		t.Errorf("stopped: %+v", stopped.Data)
	}
	if failed := got.named("service.failed"); len(failed) != 0 {
		t.Errorf("a stop by signal also failed: %+v", failed)
	}
	wantShareFree(t, s)
}

// wantFailed fails unless service.failed is the one last record, in this
// phase, and no service.stopped was written.
func wantFailed(t *testing.T, got *capturedEvents, phase string) {
	t.Helper()
	failed := wantLast(t, got, "service.failed")
	if failed.Data["phase"] != phase {
		t.Errorf("phase %v, want %s", failed.Data["phase"], phase)
	}
	if stopped := got.named("service.stopped"); len(stopped) != 0 {
		t.Errorf("both service.failed and service.stopped: %+v", stopped)
	}
}

// failPortTaken: the test holds the port. Nothing is started, not even a due
// nightly run.
func failPortTaken(t *testing.T, got *capturedEvents) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer held.Close()
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["server"]["bind"] = "127.0.0.1"
		c["server"]["port"] = held.Addr().(*net.TCPAddr).Port
		nightlyDueNow(c)
	})
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	if err := serve(context.Background(), s, net.Listen); err == nil {
		t.Fatal("serve started on a port that is taken")
	}
	wantFailed(t, got, "start")
	if len(got.named("service.started")) != 0 || len(runsOnShare(s)) != 0 {
		t.Errorf("work began without a port: %v, runs %v", eventNames(got.all()), runsOnShare(s))
	}
	wantShareFree(t, s)
}

// failListenerClosed: the listener is closed under the running service.
func failListenerClosed(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	service := startService(t, context.Background(), s, nil)
	if _, ok := got.waitFor("service.started", 5*time.Second); !ok {
		t.Fatal("no service.started")
	}
	service.listener.Close()
	if err := service.wait(t); err == nil {
		t.Fatal("serve ended without an error")
	}
	wantFailed(t, got, "running")
	wantShareFree(t, s)
}

// failShareHeld: another engine holds the share, so this one has no log files
// and writes to the journal only.
func failShareHeld(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	holder, err := newEngine(s)
	must(t, err)
	// After the log of this process is back, so that the holder closes it.
	t.Cleanup(func() { holder.shutdown("finished", nil) })
	before := folderState(t, s.folder("logs"))
	journal := asNewProcess(t)
	if err := serve(context.Background(), s, net.Listen); err == nil {
		t.Fatal("serve started on a share that another engine holds")
	}
	wantFailed(t, got, "start")
	if !strings.Contains(journal.String(), "ERROR service.failed") {
		t.Errorf("journal: %q", journal.String())
	}
	if after := folderState(t, s.folder("logs")); after != before {
		t.Errorf("the log folder changed from %q to %q", before, after)
	}
}

// folderState names every file of a folder with its size.
func folderState(t *testing.T, dir string) string {
	t.Helper()
	var state []string
	filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if info, err := entry.Info(); err == nil {
				state = append(state, fmt.Sprintf("%s %d %s", path, info.Size(), info.ModTime()))
			}
		}
		return nil
	})
	return strings.Join(state, "\n")
}

// failRunUnreadable: a run.json that cannot be read stops the start.
func failRunUnreadable(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	state := filepath.Join(s.folder("results"), "2026-12-18_1700", ".state")
	must(t, os.MkdirAll(state, 0750))
	write(t, filepath.Join(state, "run.json"), "{")
	if err := serve(context.Background(), s, net.Listen); err == nil {
		t.Fatal("serve started with a damaged run")
	}
	wantFailed(t, got, "start")
	wantShareFree(t, s)
}

// serverPanics: net/http writes a crash in a request with its stack in one
// message, which becomes one record.
func serverPanics(t *testing.T, got *capturedEvents) {
	stack := strings.Repeat("net/http.(*conn).serve.func1()\n\t/usr/lib/go/src/net/http/server.go:1898 +0xbe\n", 60)
	serverLog.Printf("http: panic serving 192.0.2.1:4242: boom\ngoroutine 7 [running]:\n%s", stack)
	problems := got.named("server.problem")
	if len(problems) != 1 {
		t.Fatalf("%d records for one crash", len(problems))
	}
	if p := problems[0]; strings.Contains(p.Message, "\n") || !strings.Contains(p.Message, "boom") || !strings.Contains(fieldText(p.Data["err"]), "goroutine 7") {
		t.Errorf("problem: %q %q", p.Message, p.Data["err"])
	}
}

// recurringUnavailable: a file in place of the scheduled folder turns recurring
// prompts off, while the service starts and the inbox works.
func recurringUnavailable(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["recurring"]["enabled"] = true
	})
	must(t, os.RemoveAll(s.folder("scheduled")))
	write(t, s.folder("scheduled"), "not a folder")
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service := startService(t, ctx, s, nil)
	if _, ok := got.waitFor("schedule.unavailable", 5*time.Second); !ok {
		t.Fatal("no schedule.unavailable")
	}
	if len(got.named("service.started")) != 1 {
		t.Error("the service did not start")
	}
	request, err := http.NewRequest("POST", service.url+"/api/runs", strings.NewReader("{}"))
	must(t, err)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	must(t, err)
	response.Body.Close()
	if response.StatusCode != 201 {
		t.Errorf("the inbox did not start: %d", response.StatusCode)
	}
	cancel()
	must(t, service.wait(t))
}

// Requests, logins and settings.

var _ = addEventCases(
	eventCase{event: "request.failed", variant: "report", cause: failReport},
	eventCase{event: "request.failed", variant: "prompts", cause: failPromptList},
	eventCase{event: "request.failed", variant: "live_view", cause: failLiveView},
	eventCase{event: "request.handled", cause: handleRequests},
	eventCase{event: "login.refused", cause: refuseLogins},
	eventCase{event: "settings.changed", cause: changeSettings},
)

// send answers one request of the browser with the handler of e.
func send(e *engine, method, target, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(req)
	}
	response := httptest.NewRecorder()
	e.handler().ServeHTTP(response, req)
	return response
}

// wantRequestFailed fails unless the records are request.failed of this
// request and status.
func wantRequestFailed(t *testing.T, records []record, method, path string, status int) {
	t.Helper()
	for _, r := range records {
		if r.Data["method"] != method || r.Data["path"] != path || !same(r.Data["status"], status) {
			t.Errorf("request.failed: %+v, want %s %s %d", r.Data, method, path, status)
		}
	}
}

// failReport: a file in place of responses/<run>. A report that does not
// exist is no problem of the share.
func failReport(t *testing.T, got *capturedEvents) {
	e, id, get := pageFixture(t, "")
	if response := get("/responses/" + id + "/missing.html"); response.Code != 404 || len(got.named("request.failed")) != 0 {
		t.Fatalf("a missing report: %d, %v", response.Code, eventNames(got.all()))
	}
	folder := filepath.Join(e.s.folder("responses"), id)
	must(t, os.RemoveAll(folder))
	write(t, folder, "a file in place of the folder")
	if response := get("/responses/" + id + "/1a-page.html"); response.Code != 404 {
		t.Fatalf("status %d", response.Code)
	}
	failed := got.named("request.failed")
	if len(failed) != 1 {
		t.Fatalf("%d records", len(failed))
	}
	wantRequestFailed(t, failed, "GET", "/responses/"+id+"/1a-page.html", 404)
}

// failPromptList: a file in place of the inbox. The same failure again folds.
func failPromptList(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	e := engineFor(t, s)
	defer e.close()
	must(t, os.RemoveAll(s.folder("inbox")))
	write(t, s.folder("inbox"), "a file in place of the inbox")
	for i := 0; i < 2; i++ {
		if response := send(e, "GET", "/api/prompts", "", nil); response.Code != 500 {
			t.Fatalf("status %d", response.Code)
		}
	}
	failed := got.named("request.failed")
	wantRequestFailed(t, failed, "GET", "/api/prompts", 500)
	wantFolds(t, failed)
}

// failLiveView: the log of a step cannot be read. One record for the whole view.
func failLiveView(t *testing.T, got *capturedEvents) {
	e, id, _ := pageFixture(t, "")
	must(t, os.MkdirAll(filepath.Join(e.s.folder("results"), id, ".state", "1a-page.md.log", "inside"), 0750))
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	request := httptest.NewRequest("GET", "/api/log/"+id+"/1a-page.md/stream", nil).WithContext(ctx)
	e.handler().ServeHTTP(httptest.NewRecorder(), request)
	failed := got.named("request.failed")
	if len(failed) != 1 {
		t.Fatalf("%d records for one view", len(failed))
	}
	wantRequestFailed(t, failed, "GET", "/api/log/"+id+"/1a-page.md/stream", 200)
}

// handleRequests: request.handled is for answers the browser asked for, not
// for polls, log reads, live views and static files.
func handleRequests(t *testing.T, got *capturedEvents) {
	e, id, get := pageFixture(t, "")
	if response := get("/api/prompts"); response.Code != 200 {
		t.Fatalf("status %d", response.Code)
	}
	handled := got.named("request.handled")
	if len(handled) != 1 || handled[0].Level != "debug" || handled[0].Data["path"] != "/api/prompts" || !same(handled[0].Data["status"], 200) || handled[0].Data["method"] != "GET" {
		t.Fatalf("handled: %+v", handled)
	}
	if took, ok := number(handled[0].Data["duration_ms"]); !ok || took < 0 {
		t.Errorf("duration_ms is %T", handled[0].Data["duration_ms"])
	}
	for _, path := range []string{"/api/status", "/api/logs", "/api/logs/range", "/app.js", "/"} {
		get(path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	e.handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/log/"+id+"/1a-page.md/stream", nil).WithContext(ctx))
	if handled := got.named("request.handled"); len(handled) != 1 {
		t.Errorf("records for polls, log reads, live views or static files: %+v", handled[1:])
	}
}

// refuseLogins: five wrong passwords from one address fold into one; a request
// without credentials gives no record, and the typed name is nowhere.
func refuseLogins(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["server"]["username"] = "operator"
		c["server"]["password"] = "right-password"
	})
	e := engineFor(t, s)
	defer e.close()
	from := func(address string) func(*http.Request) {
		return func(r *http.Request) { r.RemoteAddr = address }
	}
	send(e, "GET", "/api/prompts", "", from("192.0.2.9:1000"))
	for port := 1001; port <= 1005; port++ {
		address := fmt.Sprintf("192.0.2.9:%d", port)
		response := send(e, "GET", "/api/prompts", "", func(r *http.Request) {
			r.RemoteAddr = address
			r.SetBasicAuth("typed-name", "wrong-password")
		})
		if response.Code != 401 {
			t.Fatalf("status %d", response.Code)
		}
	}
	send(e, "GET", "/api/prompts", "", func(r *http.Request) { r.SetBasicAuth("operator", "right-password") })
	send(e, "GET", "/", "", func(r *http.Request) {
		r.RemoteAddr = "[2001:db8::7]:443"
		r.SetBasicAuth("operator", "wrong")
	})
	refused := got.named("login.refused")
	if len(refused) != 6 {
		t.Fatalf("%d records for 6 wrong logins", len(refused))
	}
	wantFolds(t, refused[:5])
	if refused[0].Data["address"] != "192.0.2.9" || refused[5].Data["address"] != "2001:db8::7" || refused[0].Data["err"] != "wrong name or password" {
		t.Errorf("refused: %+v %+v", refused[0].Data, refused[5].Data)
	}
	b, err := json.Marshal(got.all())
	must(t, err)
	for _, text := range []string{"typed-name", "wrong-password", "right-password"} {
		if strings.Contains(string(b), text) {
			t.Errorf("%s reached the log", text)
		}
	}
}

// changeSettings: three changes, secrets hidden, and a save that changes
// nothing gives no record.
func changeSettings(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) { c["report"]["token"] = "old-token-1234" })
	e := engineFor(t, s)
	defer e.close()
	body := `{"budget":{"backoff":"45ms"},"report":{"token":"new-token-5678"},"folders":{"inbox":"other-inbox"}}`
	for i := 0; i < 2; i++ {
		if response := send(e, "PUT", "/api/settings", body, nil); response.Code != 200 {
			t.Fatalf("status %d: %s", response.Code, response.Body)
		}
	}
	changed := got.named("settings.changed")
	if len(changed) != 1 {
		t.Fatalf("%d records for one change", len(changed))
	}
	b, err := json.Marshal(changed[0].Data)
	must(t, err)
	var data struct {
		Changes         []struct{ Key, From, To any }
		RestartRequired bool `json:"restart_required"`
	}
	must(t, json.Unmarshal(b, &data))
	var keys []string
	for _, c := range data.Changes {
		keys = append(keys, fmt.Sprint(c.Key))
		if c.Key == "report.token" && (c.From != "[hidden]" || c.To != "[hidden]") {
			t.Errorf("the token is not hidden: %+v", c)
		}
		if c.Key == "budget.backoff" && (c.From != "20ms" || c.To != "45ms") {
			t.Errorf("backoff: %+v", c)
		}
	}
	if strings.Join(keys, " ") != "budget.backoff folders.inbox report.token" || !data.RestartRequired {
		t.Errorf("changes: %s", b)
	}
	all, err := json.Marshal(got.all())
	must(t, err)
	if strings.Contains(string(all), "token-1234") || strings.Contains(string(all), "token-5678") {
		t.Error("a token reached the log")
	}
}

// Prompts in the app, and the tests of the model and the harness.

var _ = addEventCases(
	eventCase{event: "prompt.saved", cause: savePrompts},
	eventCase{event: "prompt.deleted", cause: deletePromptCase},
	eventCase{event: "prompt.reordered", cause: reorderPrompts},
	eventCase{event: "prompt.save_failed", variant: "locked_inbox", cause: failPromptSaves},
	eventCase{event: "model.test_passed", cause: func(t *testing.T, got *capturedEvents) { testModelAt(t, got, 200) }},
	eventCase{event: "model.test_failed", cause: func(t *testing.T, got *capturedEvents) { testModelAt(t, got, 401) }},
	eventCase{event: "harness.test_passed", cause: func(t *testing.T, got *capturedEvents) { testHarnessWith(t, got, false) }},
	eventCase{event: "harness.test_failed", cause: func(t *testing.T, got *capturedEvents) { testHarnessWith(t, got, true) }},
)

// promptEngine is an engine with an empty inbox, for the prompt API.
func promptEngine(t *testing.T) *engine {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	e := engineFor(t, s)
	t.Cleanup(e.close)
	return e
}

// wantStatus fails unless the answer has this status.
func wantStatus(t *testing.T, response *httptest.ResponseRecorder, status int) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("status %d, want %d: %s", response.Code, status, response.Body)
	}
}

// wantNowhere fails if a text reached any record.
func wantNowhere(t *testing.T, got *capturedEvents, texts ...string) {
	t.Helper()
	b, err := json.Marshal(got.all())
	must(t, err)
	for _, text := range texts {
		if strings.Contains(string(b), text) {
			t.Errorf("%q reached the log", text)
		}
	}
}

// savePrompts: create, change and rename. The text of a prompt is never logged.
func savePrompts(t *testing.T, got *capturedEvents) {
	e := promptEngine(t)
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-new.md", `{"content":"private words"}`, nil), 200)
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-new.md", `{"content":"more private words","original":"1a-new.md"}`, nil), 200)
	wantStatus(t, send(e, "PUT", "/api/prompts/1b-renamed.md", `{"content":"other private words","original":"1a-new.md"}`, nil), 200)
	saved := got.named("prompt.saved")
	if len(saved) != 3 {
		t.Fatalf("%d records for three saves", len(saved))
	}
	for i, want := range []fields{
		{"file": "1a-new.md", "created": true, "bytes": 13},
		{"file": "1a-new.md", "created": false, "bytes": 18},
		{"file": "1b-renamed.md", "created": false, "bytes": 19, "was": "1a-new.md"},
	} {
		if fmt.Sprint(saved[i].Data) != fmt.Sprint(want) {
			t.Errorf("save %d: %v, want %v", i+1, saved[i].Data, want)
		}
	}
	wantNowhere(t, got, "private words")
}

func deletePromptCase(t *testing.T, got *capturedEvents) {
	e := promptEngine(t)
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-gone.md", `{"content":"Work"}`, nil), 200)
	wantStatus(t, send(e, "DELETE", "/api/prompts/1a-gone.md", "", nil), 200)
	if deleted := got.named("prompt.deleted"); len(deleted) != 1 || deleted[0].Data["file"] != "1a-gone.md" {
		t.Fatalf("deleted: %+v", deleted)
	}
}

func reorderPrompts(t *testing.T, got *capturedEvents) {
	e := promptEngine(t)
	for _, name := range []string{"1a-first.md", "2a-second.md"} {
		wantStatus(t, send(e, "PUT", "/api/prompts/"+name, `{"content":"Work"}`, nil), 200)
	}
	wantStatus(t, send(e, "POST", "/api/prompts/reorder", `{"first":"1a-first.md","second":"2a-second.md"}`, nil), 200)
	if reordered := got.named("prompt.reordered"); len(reordered) != 1 || reordered[0].Data["first"] != "1a-first.md" || reordered[0].Data["second"] != "2a-second.md" {
		t.Fatalf("reordered: %+v", reordered)
	}
}

// failPromptSaves: an inbox that cannot be written fails each of the four
// actions. Mistakes of the request are not failures of the inbox.
func failPromptSaves(t *testing.T, got *capturedEvents) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	e := promptEngine(t)
	inbox := e.s.folder("inbox")
	for _, name := range []string{"1a-first.md", "2a-second.md"} {
		wantStatus(t, send(e, "PUT", "/api/prompts/"+name, `{"content":"Work"}`, nil), 200)
	}
	must(t, os.Mkdir(filepath.Join(inbox, "3a-folder.md"), 0750))
	send(e, "PUT", "/api/prompts/..hidden.md", `{"content":"Work"}`, nil)
	send(e, "PUT", "/api/prompts/3a-folder.md", `{"content":"Work"}`, nil)
	send(e, "DELETE", "/api/prompts/9a-missing.md", "", nil)
	send(e, "POST", "/api/prompts/reorder", `{"first":"1a-first.md","second":"9a-missing.md"}`, nil)
	wantStatus(t, send(e, "PUT", "/api/prompts/4a-broken.md", `{"content":"---\nmodel: [\nWork"}`, nil), 200)
	if failed := got.named("prompt.save_failed"); len(failed) != 0 {
		t.Fatalf("mistakes of the request gave %+v", failed)
	}
	must(t, os.Chmod(inbox, 0500))
	defer os.Chmod(inbox, 0750)
	send(e, "PUT", "/api/prompts/5a-new.md", `{"content":"Work"}`, nil)
	send(e, "PUT", "/api/prompts/1b-renamed.md", `{"content":"Work","original":"1a-first.md"}`, nil)
	send(e, "DELETE", "/api/prompts/2a-second.md", "", nil)
	send(e, "POST", "/api/prompts/reorder", `{"first":"1a-first.md","second":"2a-second.md"}`, nil)
	failed := got.named("prompt.save_failed")
	var actions []string
	for _, r := range failed {
		actions = append(actions, fmt.Sprint(r.Data["action"], " ", r.Data["file"]))
	}
	if want := "save 5a-new.md,rename 1a-first.md,delete 2a-second.md,reorder 1a-first.md"; strings.Join(actions, ",") != want {
		t.Errorf("failed: %v, want %s", actions, want)
	}
}

// testModelAt tests the connection to a model server that answers with status.
func testModelAt(t *testing.T, got *capturedEvents, status int) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != 200 {
			w.WriteHeader(status)
			w.Write([]byte(`{"error":{"message":"the token is not valid"}}`))
			return
		}
		respond(w, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "NIGHTAGENT_OK"}}}})
	}))
	defer server.Close()
	s := testSettings(t, func(c config) { c["report"]["url"] = server.URL })
	e := engineFor(t, s)
	defer e.close()
	response := send(e, "POST", "/api/test/vllm", "{}", nil)
	if status == 200 {
		wantStatus(t, response, 200)
		passed := got.named("model.test_passed")
		if len(passed) != 1 || passed[0].Data["model"] != "test-model" {
			t.Fatalf("passed: %+v", passed)
		}
		return
	}
	wantStatus(t, response, 502)
	failed := got.named("model.test_failed")
	if len(failed) != 1 || !same(failed[0].Data["status"], 401) || !strings.Contains(fieldText(failed[0].Data["err"]), "the token is not valid") {
		t.Fatalf("failed: %+v", failed)
	}
}

// testHarnessWith tests the harness: fake-claude, or a script that writes a
// line to standard error and ends with 3.
func testHarnessWith(t *testing.T, got *capturedEvents, fails bool) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		if fails {
			script := filepath.Join(t.TempDir(), "broken-harness")
			must(t, os.WriteFile(script, []byte("#!/bin/sh\necho 'harness cannot reach its model' >&2\nexit 3\n"), 0700))
			c["harness"]["command"] = []string{script, "{prompt}"}
		}
	})
	e := engineFor(t, s)
	defer e.close()
	response := send(e, "POST", "/api/test/harness", "{}", nil)
	if !fails {
		wantStatus(t, response, 200)
		if passed := got.named("harness.test_passed"); len(passed) != 1 || passed[0].Data["harness"] != "fake-claude" {
			t.Fatalf("passed: %+v", passed)
		}
		return
	}
	wantStatus(t, response, 502)
	failed := got.named("harness.test_failed")
	if len(failed) != 1 || failed[0].Data["harness"] != "broken-harness" || !same(failed[0].Data["exit_code"], 3) {
		t.Fatalf("failed: %+v", failed)
	}
	if !strings.Contains(fmt.Sprint(failed[0].Data["last_lines"]), "harness cannot reach its model") {
		t.Errorf("last_lines: %#v", failed[0].Data["last_lines"])
	}
}
