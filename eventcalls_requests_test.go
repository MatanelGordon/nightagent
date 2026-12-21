package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Requests, logins and settings.

var _ = addEventCases(
	eventCase{event: "request.failed", variant: "report", cause: failReport},
	eventCase{event: "request.failed", variant: "prompts", cause: failPromptList},
	eventCase{event: "request.failed", variant: "live_view", cause: failLiveView},
	eventCase{event: "request.failed", variant: "prompt not examined", cause: failPromptLookup},
	eventCase{event: "request.handled", cause: handleRequests},
	eventCase{event: "login.refused", cause: refuseLogins},
	eventCase{event: "settings.changed", cause: changeSettings},
	eventCase{event: "settings.changed", variant: "only secrets hidden", cause: hideOnlySecrets},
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
// for polls, log reads, live views and static files. The Prompts and Schedules
// pages poll the prompts, the schedules, and the status and runs of one
// schedule; an open run older than the recent ones is polled by its id
// (review 2, log-4).
func handleRequests(t *testing.T, got *capturedEvents) {
	e, id, get := pageFixture(t, "")
	if response := get("/api/settings"); response.Code != 200 {
		t.Fatalf("status %d", response.Code)
	}
	handled := got.named("request.handled")
	if len(handled) != 1 || handled[0].Level != "debug" || handled[0].Data["path"] != "/api/settings" || !same(handled[0].Data["status"], 200) || handled[0].Data["method"] != "GET" {
		t.Fatalf("handled: %+v", handled)
	}
	if took, ok := number(handled[0].Data["duration_ms"]); !ok || took < 0 {
		t.Errorf("duration_ms is %T", handled[0].Data["duration_ms"])
	}
	for _, path := range []string{"/api/status", "/api/logs", "/api/logs/range", "/app.js", "/",
		"/api/prompts", "/api/schedules?limit=20", "/api/schedules/nightly-check/status", "/api/schedules/nightly-check/runs", "/api/runs/" + id} {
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

// hideOnlySecrets: report.chars_per_token is a number, not a secret, although
// its name holds "token". server.password is hidden.
func hideOnlySecrets(t *testing.T, got *capturedEvents) {
	s := testSettings(t, func(c config) {
		c["server"]["username"] = "operator"
		c["server"]["password"] = "old-password-1"
	})
	e := engineFor(t, s)
	defer e.close()
	login := func(r *http.Request) { r.SetBasicAuth("operator", "old-password-1") }
	if response := send(e, "PUT", "/api/settings", `{"report":{"chars_per_token":3.5},"server":{"password":"new-password-2"}}`, login); response.Code != 200 {
		t.Fatalf("status %d: %s", response.Code, response.Body)
	}
	changed := got.named("settings.changed")
	if len(changed) != 1 {
		t.Fatalf("%d records for one save", len(changed))
	}
	b, err := json.Marshal(changed[0].Data["changes"])
	must(t, err)
	var changes []struct{ Key, From, To any }
	must(t, json.Unmarshal(b, &changes))
	seen := map[string]bool{}
	for _, c := range changes {
		seen[fmt.Sprint(c.Key)] = true
		if c.Key == "report.chars_per_token" && (c.From == "[hidden]" || fmt.Sprint(c.To) != "3.5") {
			t.Errorf("a plain number is hidden: %+v", c)
		}
		if c.Key == "server.password" && (c.From != "[hidden]" || c.To != "[hidden]") {
			t.Errorf("the password is not hidden: %+v", c)
		}
	}
	if len(changes) != 2 || !seen["report.chars_per_token"] || !seen["server.password"] {
		t.Errorf("changes: %s", b)
	}
	if all, _ := json.Marshal(got.all()); strings.Contains(string(all), "password-1") || strings.Contains(string(all), "password-2") {
		t.Error("a password reached the log")
	}
}

// failPromptLookup: an inbox that cannot be searched is no prompt that does not
// exist. Only "does not exist" is a 404 without a record.
func failPromptLookup(t *testing.T, got *capturedEvents) {
	if os.Geteuid() == 0 {
		t.Skip("root searches every folder")
	}
	e := promptEngine(t)
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-first.md", `{"content":"Work"}`, nil), 200)
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-new.md", `{"content":"Work","original":"1a-gone.md"}`, nil), 404)
	tooLong := strings.Repeat("a", 300) + ".md"
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-new.md", `{"content":"Work","original":"`+tooLong+`"}`, nil), 500)
	inbox := e.s.folder("inbox")
	must(t, os.Chmod(inbox, 0600))
	defer os.Chmod(inbox, 0750)
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-first.md", `{"content":"Edited","original":"1a-first.md"}`, nil), 500)
	wantStatus(t, send(e, "PUT", "/api/prompts/1a-second.md", `{"content":"Moved","original":"1a-first.md"}`, nil), 500)
	wantStatus(t, send(e, "GET", "/api/prompts/1a-first.md", "", nil), 500)
	failed := got.named("request.failed")
	if len(failed) != 4 {
		t.Fatalf("%d records: %+v", len(failed), failed)
	}
	wantRequestFailed(t, failed[:1], "PUT", "/api/prompts/1a-new.md", 500)
	wantRequestFailed(t, failed[1:2], "PUT", "/api/prompts/1a-first.md", 500)
	wantRequestFailed(t, failed[2:3], "PUT", "/api/prompts/1a-second.md", 500)
	wantRequestFailed(t, failed[3:], "GET", "/api/prompts/1a-first.md", 500)
	if !strings.Contains(fieldText(failed[1].Data["err"]), "permission denied") {
		t.Errorf("err: %+v", failed[1].Data)
	}
}
