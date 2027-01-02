package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type apiClient struct {
	t       *testing.T
	e       *engine
	handler http.Handler
	root    string
}

// apiFor starts the real service loops behind an in-process HTTP handler.
func apiFor(t *testing.T, extra func(config)) *apiClient {
	t.Helper()
	s := recurringSettings(t, extra)
	e := engineFor(t, s)
	must(t, e.startRecurring())
	t.Cleanup(e.close)
	return &apiClient{t, e, e.handler(), s.folder("scheduled")}
}

type apiResponse struct {
	*httptest.ResponseRecorder
	body map[string]any
}

func (c *apiClient) send(method, path, body string, headers ...string) apiResponse {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	response := apiResponse{httptest.NewRecorder(), map[string]any{}}
	c.handler.ServeHTTP(response, req)
	json.Unmarshal(response.Body.Bytes(), &response.body)
	return response
}

func (c *apiClient) want(response apiResponse, status int, code string) apiResponse {
	c.t.Helper()
	if response.Code != status || code != "" && response.body["code"] != code {
		c.t.Fatalf("got %d %s, want %d %s", response.Code, response.Body, status, code)
	}
	return response
}

func (c *apiClient) eventually(what string, ready func() bool) {
	c.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ready() {
			return
		}
	}
	c.t.Fatalf("timed out waiting until %s", what)
}

func scheduleBody(id, settings, prompt string) string {
	b, _ := json.Marshal(prompt)
	return fmt.Sprintf(`{"id":%q,"prompt":%s,"settings":%s}`, id, b, settings)
}

const farInterval = `{"type":"interval","every":"1d","anchor":"2090-01-01T00:00:00Z"}`

func TestRecurringAPICreateReadEdit(t *testing.T) {
	c := apiFor(t, func(c config) { c["server"]["base_path"] = "/night" })
	body := scheduleBody("review", settingsJSON("Review", true, farInterval), "Work\r\n🌙")
	created := c.want(c.send("POST", "/night/api/schedules", body), 201, "")
	tag := created.Header().Get("ETag")
	if created.Header().Get("Location") != "/night/api/schedules/review" || !strings.HasPrefix(tag, `"`) {
		t.Fatalf("headers: %v", created.Header())
	}
	c.want(c.send("POST", "/night/api/schedules", body), 409, "id_exists")
	prompt, err := os.ReadFile(filepath.Join(c.root, "review", schedulePromptFile))
	must(t, err)
	if string(prompt) != "Work\r\n🌙" {
		t.Fatalf("stored prompt: %q", prompt)
	}
	status := c.want(c.send("GET", "/night/api/schedules/review/status", ""), 200, "")
	if status.body["state"] != "scheduled" || status.body["next_at"] != "2090-01-01T00:00:00Z" || `"`+status.body["revision"].(string)+`"` != tag {
		t.Fatalf("status: %s", status.Body)
	}

	path := "/night/api/schedules/review"
	if read := c.want(c.send("GET", path, ""), 200, ""); read.Header().Get("ETag") != tag || read.body["prompt"] != "Work\r\n🌙" {
		t.Fatalf("read: %s", read.Body)
	}
	if same := c.want(c.send("PUT", path, body, "If-Match", tag), 200, ""); same.Header().Get("ETag") != tag {
		t.Fatal("an unchanged save created a new revision")
	}
	edited := scheduleBody("review", settingsJSON("Renamed", false, farInterval), "Other")
	c.want(c.send("PUT", path, edited), 428, "precondition_required")
	for _, bad := range []string{"*", "W/" + tag, tag + ", " + tag, "unquoted"} {
		c.want(c.send("PUT", path, edited, "If-Match", bad), 400, "invalid_request")
	}
	c.want(c.send("PUT", "/night/api/schedules/other", edited, "If-Match", tag), 409, "id_mismatch")
	saved := c.want(c.send("PUT", path, edited, "If-Match", tag), 200, "")
	if saved.Header().Get("ETag") == tag {
		t.Fatal("an edit kept the old tag")
	}
	c.want(c.send("PUT", path, body, "If-Match", tag), 412, "revision_changed")
	if status = c.send("GET", path+"/status", ""); status.body["state"] != "disabled" || status.body["next_at"] != nil || status.body["name"] != "Renamed" {
		t.Fatalf("status after disabling: %s", status.Body)
	}

	// An edit on disk shows up in the next read, with a new tag.
	write(t, filepath.Join(c.root, "review", schedulePromptFile), "By hand")
	if read := c.send("GET", path, ""); read.body["prompt"] != "By hand" || read.Header().Get("ETag") == saved.Header().Get("ETag") {
		t.Fatalf("read after an outside edit: %s", read.Body)
	}
	must(t, os.RemoveAll(filepath.Join(c.root, "review")))
	c.want(c.send("PUT", path, body, "If-Match", tag), 404, "not_found")
	c.want(c.send("GET", path, ""), 404, "not_found")
	c.eventually("the schedule is retired", func() bool { return c.send("GET", path+"/status", "").Code == 404 })
}

func TestRecurringAPIKeepsSettingsFormatting(t *testing.T) {
	c := apiFor(t, nil)
	raw := "{\n\t\"timezone\": \"UTC\", \"enabled\": false,\n\t\"version\": 1, \"name\": \"Hand written\",\n\t\"schedule\": " + dailyRule + "}\n"
	writeSchedule(t, c.root, "review", filesFor(raw, "Old"))
	tag := c.want(c.send("GET", "/api/schedules/review", ""), 200, "").Header().Get("ETag")
	c.want(c.send("PUT", "/api/schedules/review", scheduleBody("review", settingsJSON("Hand written", false, dailyRule), "New"), "If-Match", tag), 200, "")
	if b, err := os.ReadFile(filepath.Join(c.root, "review", scheduleSettingsFile)); err != nil || string(b) != raw {
		t.Fatalf("a prompt edit reformatted settings.json: %s", b)
	}
}

func TestRecurringAPIRejectsRequests(t *testing.T) {
	c := apiFor(t, nil)
	valid := settingsJSON("Review", false, dailyRule)
	for name, test := range map[string]struct {
		method, path, body string
		status             int
		code               string
	}{
		"malformed JSON":   {"POST", "/api/schedules", "{", 400, "invalid_request"},
		"unknown property": {"POST", "/api/schedules", strings.Replace(scheduleBody("a", valid, "Work"), `"id"`, `"path":"/etc","id"`, 1), 400, "invalid_request"},
		"duplicate key":    {"POST", "/api/schedules", strings.Replace(scheduleBody("a", valid, "Work"), `"id"`, `"id":"b","id"`, 1), 400, "invalid_request"},
		"reserved ID":      {"POST", "/api/schedules", scheduleBody("preview", valid, "Work"), 400, "invalid_request"},
		"path as ID":       {"POST", "/api/schedules", scheduleBody("../inbox", valid, "Work"), 400, "invalid_request"},
		"no prompt":        {"POST", "/api/schedules", `{"id":"a","settings":` + valid + `}`, 422, "invalid_prompt"},
		"bad rule":         {"POST", "/api/schedules", scheduleBody("a", settingsJSON("A", false, `{"type":"weekly","days":[],"at":"09:00"}`), "Work"), 422, "invalid_schedule"},
		"impossible date":  {"POST", "/api/schedules", scheduleBody("a", settingsJSON("A", true, `{"type":"cron","expression":"0 9 31 2 *"}`), "Work"), 422, "no_occurrence"},
		"large prompt":     {"POST", "/api/schedules", scheduleBody("a", valid, strings.Repeat("x", maxScheduleFileBytes+1)), 413, "too_large"},
		"large request":    {"POST", "/api/schedules", `{"id":"` + strings.Repeat("x", maxRequestBytes) + `"}`, 413, "too_large"},
		"script missing":   {"POST", "/api/schedules", scheduleBody("a", settingsJSON("A", false, `{"type":"script"}`), "Work"), 422, "invalid_schedule"},
		"encoded path":     {"GET", "/api/schedules/..%2Finbox", "", 404, "not_found"},
		"unsafe ID":        {"GET", "/api/schedules/..", "", 400, "invalid_request"},
		"unknown action":   {"POST", "/api/schedules/a/launch", "{}", 404, "not_found"},
		"wrong method":     {"DELETE", "/api/schedules/a", "{}", 405, "method_not_allowed"},
		"missing schedule": {"GET", "/api/schedules/absent", "", 404, "not_found"},
		"missing history":  {"GET", "/api/schedules/absent/runs", "", 404, "not_found"},
		"bad limit":        {"GET", "/api/schedules?limit=201", "", 400, "invalid_request"},
		"bad state":        {"GET", "/api/schedules?state=lost", "", 400, "invalid_request"},
		"bad type":         {"GET", "/api/schedules?type=lost", "", 400, "invalid_request"},
		"bad cursor":       {"GET", "/api/schedules?cursor=%21", "", 400, "invalid_request"},
		"stale cursor":     {"GET", "/api/schedules?cursor=Z29uZQ", "", 409, "list_changed"},
		"bad status limit": {"GET", "/api/status?limit=0", "", 400, "invalid_request"},
		"missing run":      {"GET", "/api/runs/absent", "", 404, ""},
	} {
		t.Run(name, func(t *testing.T) {
			client := *c
			client.t = t
			client.want(client.send(test.method, test.path, test.body), test.status, test.code)
		})
	}
	if entries, err := os.ReadDir(c.root); err != nil || len(entries) > 1 {
		t.Fatalf("a refused request wrote files: %v %v", entries, err)
	}
	if allow := c.send("DELETE", "/api/schedules/a", "{}").Header().Values("Allow"); len(allow) != 2 {
		t.Fatalf("Allow: %v", allow)
	}
	c.want(c.send("POST", "/api/schedules", "{}", "Content-Type", "text/plain"), 415, "")
	c.want(c.send("POST", "/api/schedules", "{}", "Sec-Fetch-Site", "cross-site"), 403, "")
}

func TestRecurringAPIStorageFailure(t *testing.T) {
	c := apiFor(t, nil)
	tag := c.want(c.send("POST", "/api/schedules", scheduleBody("review", settingsJSON("Review", true, farInterval), "Before")), 201, "").Header().Get("ETag")
	edit := scheduleBody("review", settingsJSON("Review", true, farInterval), "After")
	// A file in place of the staging folder makes every save fail.
	blocker := filepath.Join(c.root, transactionsFolder)
	must(t, os.RemoveAll(blocker))
	write(t, blocker, "")
	failed := c.want(c.send("PUT", "/api/schedules/review", edit, "If-Match", tag), 503, "storage_unavailable")
	if failed.body["retryable"] != true || strings.Contains(failed.Body.String(), c.root) {
		t.Fatalf("a storage error must be retryable and hide paths: %s", failed.Body)
	}
	if read := c.want(c.send("GET", "/api/schedules/review", ""), 200, ""); read.body["prompt"] != "Before" {
		t.Fatalf("a failed save changed the files: %s", read.Body)
	}
	must(t, os.Remove(blocker))
	c.want(c.send("PUT", "/api/schedules/review", edit, "If-Match", tag), 200, "")
}

func TestRecurringAPISuspended(t *testing.T) {
	c := apiFor(t, func(c config) { c["recurring"]["enabled"] = false })
	c.want(c.send("POST", "/api/schedules", scheduleBody("review", settingsJSON("Review", true, farInterval), "Work")), 201, "")
	status := c.want(c.send("GET", "/api/schedules/review/status", ""), 200, "")
	if issue, _ := status.body["issue"].(map[string]any); status.body["state"] != "suspended" || issue["code"] != "scheduling_disabled" || status.body["next_at"] != nil {
		t.Fatalf("a schedule looks armed while the feature is off: %s", status.Body)
	}
	preview := c.want(c.send("POST", "/api/schedules/preview", `{"timezone":"UTC","schedule":`+farInterval+`,"count":1}`), 200, "")
	if !strings.Contains(preview.Body.String(), "scheduling_disabled") {
		t.Fatalf("the preview does not say that scheduling is off: %s", preview.Body)
	}
}

func TestRecurringAPIConcurrentSaves(t *testing.T) {
	c := apiFor(t, nil)
	created := c.want(c.send("POST", "/api/schedules", scheduleBody("review", settingsJSON("Start", false, dailyRule), "Start")), 201, "")
	var group sync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			name := fmt.Sprintf("Writer %d", i)
			codes[i] = c.send("PUT", "/api/schedules/review", scheduleBody("review", settingsJSON(name, false, dailyRule), name), "If-Match", created.Header().Get("ETag")).Code
		}(i)
	}
	group.Wait()
	winners := 0
	for _, code := range codes {
		if code == 200 {
			winners++
		} else if code != 412 {
			t.Fatalf("codes: %v", codes)
		}
	}
	d := readBack(t, c.root, "review")
	if winners != 1 || d.Settings.Name != string(d.Files.Prompt) {
		t.Fatalf("%d winners, stored %q with %q", winners, d.Settings.Name, d.Files.Prompt)
	}
}

func TestRecurringAPIRepair(t *testing.T) {
	c := apiFor(t, nil)
	broken := filesFor("{ broken", "Work")
	writeSchedule(t, c.root, "broken", broken)
	writeSchedule(t, c.root, "future", filesFor(strings.Replace(settingsJSON("Future", true, dailyRule), `"version":1`, `"version":9`, 1), "Work"))
	writeSchedule(t, c.root, "extra", filesFor(settingsJSON("Extra", false, dailyRule), "Work"))
	write(t, filepath.Join(c.root, "extra", "notes.txt"), "Keep me")
	read := c.want(c.send("GET", "/api/schedules/broken", ""), 200, "")
	if read.body["settings"] != nil || read.body["raw_settings"] != "{ broken" || len(read.body["issues"].([]any)) != 1 {
		t.Fatalf("broken: %s", read.Body)
	}
	repaired := scheduleBody("broken", settingsJSON("Fixed", false, dailyRule), "Work")
	c.want(c.send("PUT", "/api/schedules/broken", repaired, "If-Match", read.Header().Get("ETag")), 200, "")
	for id, code := range map[string]string{"future": "unsupported_version", "extra": "unsafe_definition"} {
		read = c.want(c.send("GET", "/api/schedules/"+id, ""), 200, "")
		if read.body["protected"] == nil {
			t.Fatalf("%s: %s", id, read.Body)
		}
		c.want(c.send("PUT", "/api/schedules/"+id, scheduleBody(id, settingsJSON("New", false, dailyRule), "New"), "If-Match", read.Header().Get("ETag")), 409, code)
	}
	if string(readBack(t, c.root, "future").Files.Prompt) != "Work" {
		t.Fatal("a future version was overwritten")
	}
}

func TestRecurringAPIListAndHistory(t *testing.T) {
	c := apiFor(t, nil)
	for id, settings := range map[string]string{
		"b-later": settingsJSON("Later", true, `{"type":"interval","every":"1d","anchor":"2091-01-01T00:00:00Z"}`),
		"a-off":   settingsJSON("Off", false, dailyRule),
		"c-soon":  settingsJSON("Soon", true, farInterval),
		"d-tie":   settingsJSON("Tie", true, farInterval),
	} {
		c.want(c.send("POST", "/api/schedules", scheduleBody(id, settings, "Private prompt text")), 201, "")
	}
	writeSchedule(t, c.root, "e-broken", filesFor("{", "Private prompt text"))
	writeSchedule(t, c.root, "Bad Name", scheduleFiles{})
	list := func(query string) (string, apiResponse) {
		response := c.want(c.send("GET", "/api/schedules"+query, ""), 200, "")
		var ids []string
		for _, item := range response.body["items"].([]any) {
			ids = append(ids, item.(map[string]any)["id"].(string))
		}
		return strings.Join(ids, " "), response
	}
	c.eventually("the broken folder is listed", func() bool { ids, _ := list("?state=problem"); return ids == "e-broken" })
	for query, want := range map[string]string{
		"": "c-soon d-tie b-later a-off e-broken", "?state=scheduled": "c-soon d-tie b-later", "?state=disabled": "a-off",
		"?type=daily": "a-off", "?q=LAT": "b-later", "?q=tie&type=interval": "d-tie", "?q=nothing": "",
	} {
		if got, _ := list(query); got != want {
			t.Errorf("%s: got %s, want %s", query, got, want)
		}
	}
	seen, cursor := []string{}, ""
	for {
		ids, response := list("?limit=2" + cursor)
		seen = append(seen, ids)
		if response.body["next_cursor"] == nil {
			break
		}
		cursor = "&cursor=" + response.body["next_cursor"].(string)
	}
	if strings.Join(seen, "|") != "c-soon d-tie|b-later a-off|e-broken" {
		t.Fatalf("pages: %v", seen)
	}
	_, all := list("")
	if strings.Contains(all.Body.String(), "Private prompt text") || !strings.Contains(all.Body.String(), "Bad Name") {
		t.Fatalf("list: %s", all.Body)
	}

	// Add finished runs directly, the newest first as the engine keeps them.
	c.e.mu.Lock()
	due := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		at := due.Add(time.Duration(i) * time.Hour)
		source := newOrigin(c.e.recurring.items["c-soon"].definition, at, at)
		source.ScheduleID = map[bool]string{true: "c-soon", false: "retired"}[i < 2]
		c.e.runs = append([]*run{{ID: fmt.Sprintf("run-%d", i), Started: at, Finished: at.Add(time.Minute), Origin: source, Steps: []*step{{Name: schedulePromptFile, Status: "done", Started: at, Finished: at.Add(time.Minute)}}}}, c.e.runs...)
	}
	c.e.mu.Unlock()
	history := c.want(c.send("GET", "/api/schedules/c-soon/runs?limit=1", ""), 200, "")
	entry := history.body["items"].([]any)[0].(map[string]any)
	if entry["id"] != "run-1" || entry["scheduled_for"] != "2026-12-21T10:00:00Z" || history.body["next_cursor"] == nil {
		t.Fatalf("history: %s", history.Body)
	}
	c.want(c.send("GET", "/api/schedules/retired/runs", ""), 200, "")
	status := c.send("GET", "/api/schedules/c-soon/status", "")
	if status.body["last_run"].(map[string]any)["id"] != "run-1" || status.body["active_run"] != nil {
		t.Fatalf("status: %s", status.Body)
	}
	if recent := c.send("GET", "/api/status?limit=1", ""); len(recent.body["runs"].([]any)) != 1 {
		t.Fatalf("limited status: %s", recent.Body)
	}
	if full := c.send("GET", "/api/status", ""); len(full.body["runs"].([]any)) != 3 || full.body["recurring"].(map[string]any)["problem_count"] != 1.0 {
		t.Fatalf("status: %s", full.Body)
	}
	if runs := c.send("GET", "/api/runs?limit=2", ""); len(runs.body["items"].([]any)) != 2 || runs.body["next_cursor"] == nil {
		t.Fatalf("runs: %s", runs.Body)
	}
	if one := c.want(c.send("GET", "/api/runs/run-0", ""), 200, ""); one.body["id"] != "run-0" {
		t.Fatalf("run: %s", one.Body)
	}
}

// A browser on a dead connection must not stop the runs.
func TestRecurringAPIRunsDoNotHoldTheLock(t *testing.T) {
	e, id, _ := pageFixture(t, "")
	for _, path := range []string{"/api/runs", "/api/runs/" + id} {
		w := stalledWriter{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
		done := make(chan struct{})
		go func() {
			defer close(done)
			e.handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		}()
		<-w.writing
		if e.mu.TryLock() {
			e.mu.Unlock()
		} else {
			t.Errorf("%s writes while it holds the engine lock", path)
		}
		close(w.release)
		<-done
	}
}

func TestRecurringAPIListNeverSkips(t *testing.T) {
	c := apiFor(t, nil)
	for i, id := range []string{"a", "b", "c", "d"} {
		rule := fmt.Sprintf(`{"type":"interval","every":"1d","anchor":"2090-01-0%dT00:00:00Z"}`, i+1)
		c.want(c.send("POST", "/api/schedules", scheduleBody(id, settingsJSON(id, true, rule), "Work")), 201, "")
	}
	first := c.want(c.send("GET", "/api/schedules?limit=2", ""), 200, "")
	next := "/api/schedules?limit=2&cursor=" + first.body["next_cursor"].(string)
	if second := c.want(c.send("GET", next, ""), 200, ""); len(second.body["items"].([]any)) != 2 {
		t.Fatalf("second page: %s", second.Body)
	}
	// b runs and moves behind the schedules that this client has not seen yet.
	c.e.mu.Lock()
	item := c.e.recurring.items["b"]
	item.record.Next = item.record.Next.AddDate(1, 0, 0)
	c.e.mu.Unlock()
	c.want(c.send("GET", next, ""), 409, "list_changed")
}

func TestRecurringAPIPreview(t *testing.T) {
	c := apiFor(t, func(c config) { c["schedule"]["stop_after"] = "09:00" })
	preview := func(body string) apiResponse { return c.send("POST", "/api/schedules/preview", body) }
	monday := preview(`{"timezone":"Asia/Jerusalem","schedule":{"type":"weekly","days":["Monday"],"at":"09:00"},"after":"2026-12-18T08:00:00Z","count":2}`)
	c.want(monday, 200, "")
	if got, _ := json.Marshal(monday.body["occurrences"]); string(got) != `[{"at":"2026-12-21T07:00:00Z","local":"2026-12-21T09:00:00+02:00"},{"at":"2026-12-28T07:00:00Z","local":"2026-12-28T09:00:00+02:00"}]` {
		t.Fatalf("occurrences: %s", got)
	}
	for name, test := range map[string]struct{ body, warning string }{
		"clock change":   {`{"timezone":"America/New_York","schedule":{"type":"daily","at":"02:30"},"after":"2026-03-08T00:00:00Z"}`, "clock_change"},
		"window closing": {`{"timezone":"UTC","schedule":{"type":"daily","at":"09:00"}}`, "window_closing"},
		"high frequency": {`{"timezone":"UTC","schedule":{"type":"interval","every":"1s","anchor":"2026-12-18T08:00:00Z"}}`, "high_frequency"},
		"script":         {`{"timezone":"UTC","schedule":{"type":"script"},"script":"console.log(new Date(Date.parse(process.env.AFTER)+60000).toISOString())"}`, "punctual_start_assumed"},
	} {
		if response := c.want(preview(test.body), 200, ""); !strings.Contains(response.Body.String(), test.warning) || len(response.body["occurrences"].([]any)) != maxPreviewDates {
			t.Errorf("%s: %s", name, response.Body)
		}
	}
	for body, code := range map[string]string{
		`{"timezone":"UTC","schedule":{"type":"daily","at":"9:00"}}`:                                                                              "invalid_schedule",
		`{"timezone":"UTC","schedule":{"type":"script"}}`:                                                                                         "invalid_schedule",
		`{"timezone":"UTC","schedule":{"type":"daily","at":"09:00"},"script":"1"}`:                                                                "invalid_schedule",
		`{"timezone":"UTC","schedule":{"type":"daily","at":"09:00"},"count":6}`:                                                                   "invalid_request",
		`{"timezone":"UTC","schedule":{"type":"daily","at":"09:00"},"after":"tomorrow"}`:                                                          "invalid_request",
		`{"timezone":"UTC","schedule":{"type":"script"},"script":"console.log('2030-01-01T00:00:00Z')","after":"2029-12-31T00:00:00Z","count":2}`: "script_output",
	} {
		if response := preview(body); response.body["code"] != code {
			t.Errorf("%s: got %s, want %s", body, response.Body, code)
		}
	}
	if failed := preview(`{"timezone":"UTC","schedule":{"type":"script"},"script":"console.log('2030-01-01T00:00:00Z')","after":"2029-12-31T00:00:00Z"}`); !strings.HasPrefix(failed.body["error"].(string), "Occurrence 2: ") {
		t.Fatalf("failure has no index: %s", failed.Body)
	}
	if entries, err := os.ReadDir(c.root); err != nil || len(entries) > 1 {
		t.Fatalf("preview wrote files: %v", entries)
	}
}

func TestRecurringAPIScripts(t *testing.T) {
	c := apiFor(t, func(c config) { c["recurring"]["scripts_enabled"] = false })
	body := func(enabled bool, source string) string {
		b, _ := json.Marshal(source)
		return strings.TrimSuffix(scheduleBody("adaptive", settingsJSON("Adaptive", enabled, `{"type":"script"}`), "Work"), "}") + `,"script":` + string(b) + "}"
	}
	c.want(c.send("POST", "/api/schedules", body(true, fridayScript)), 403, "scripts_disabled")
	c.want(c.send("POST", "/api/schedules/preview", `{"timezone":"UTC","schedule":{"type":"script"},"script":"1"}`), 403, "scripts_disabled")
	c.want(c.send("POST", "/api/schedules", body(false, "for (")), 422, "script_syntax")
	// A disabled draft is parsed and never run.
	created := c.want(c.send("POST", "/api/schedules", body(false, "for (;;) {}")), 201, "")

	c.e.mu.Lock()
	c.e.s.values["recurring"]["scripts_enabled"] = true
	c.e.mu.Unlock()
	path := "/api/schedules/adaptive"
	restoreTimeout := shortenScriptTimeout(t)
	c.want(c.send("PUT", path, body(true, "for (;;) {}"), "If-Match", created.Header().Get("ETag")), 422, "script_timeout")
	restoreTimeout()
	tomorrow := `console.log(new Date(Date.parse(process.env.AFTER) + 86400000).toISOString())`
	saved := c.want(c.send("PUT", path, body(true, tomorrow), "If-Match", created.Header().Get("ETag")), 200, "")
	tag := saved.Header().Get("ETag")
	if status := c.send("GET", path+"/status", ""); status.body["state"] != "scheduled" {
		t.Fatalf("the first date was not stored with the save: %s", status.Body)
	}
	c.want(c.send("POST", path+"/recalculate", "{}", "If-Match", tag), 409, "not_blocked")
	c.e.mu.Lock()
	item := c.e.recurring.items["adaptive"]
	c.e.recurring.update(item, item.record.recalculate(time.Now()).calculated(time.Time{}, scriptError("script_timeout", "Too slow.")))
	c.e.mu.Unlock()
	if status := c.send("GET", path+"/status", ""); status.body["state"] != "blocked" {
		t.Fatalf("status: %s", status.Body)
	}
	c.want(c.send("POST", path+"/recalculate", "{}"), 428, "precondition_required")
	c.want(c.send("POST", path+"/recalculate", "{}", "If-Match", `"stale"`), 412, "revision_changed")
	c.want(c.send("POST", path+"/recalculate", "{}", "If-Match", tag), 200, "")
	c.eventually("the date is calculated again", func() bool { return c.send("GET", path+"/status", "").body["state"] == "scheduled" })
}

func TestRecurringAPISettingsSwitches(t *testing.T) {
	c := apiFor(t, func(c config) { c["recurring"]["enabled"] = false })
	c.want(c.send("POST", "/api/schedules", scheduleBody("review", settingsJSON("Review", true, farInterval), "Work")), 201, "")
	state := func() any { return c.send("GET", "/api/schedules/review/status", "").body["state"] }
	if state() != "suspended" {
		t.Fatalf("state with scheduling off: %v", state())
	}
	c.want(c.send("PUT", "/api/settings", `{"recurring":{"scripts_enabled":false}}`), 400, "")
	c.want(c.send("PUT", "/api/settings", `{"recurring":{"enabled":true,"scripts_enabled":true}}`), 200, "")
	c.eventually("scheduling starts", func() bool { return state() == "scheduled" })
	c.want(c.send("PUT", "/api/settings", `{"recurring":{"enabled":false}}`), 200, "")
	if status := c.send("GET", "/api/schedules/review/status", ""); status.body["state"] != "suspended" || status.body["next_at"] != nil {
		t.Fatalf("turning scheduling off kept the date: %s", status.Body)
	}
}

func TestRecurringAPIRunsAndReports(t *testing.T) {
	c := apiFor(t, func(c config) { c["report"]["url"] = "http://fake.internal" })
	start := time.Now().Add(1500 * time.Millisecond).UTC().Truncate(time.Second).Format(time.RFC3339)
	c.want(c.send("POST", "/api/schedules", scheduleBody("once", settingsJSON("Once", true, `{"type":"interval","every":"1d","anchor":"`+start+`"}`), "Work")), 201, "")
	var id string
	c.eventually("the report is ready", func() bool {
		history := c.send("GET", "/api/schedules/once/runs", "")
		items, _ := history.body["items"].([]any)
		if len(items) == 0 {
			return false
		}
		entry := items[0].(map[string]any)
		id = entry["id"].(string)
		return entry["status"] == "done" && entry["report"] == "ready"
	})
	c.want(c.send("GET", "/responses/"+id+"/prompt.html", ""), 200, "")
	c.want(c.send("GET", "/results/"+id+"/prompt.md", ""), 200, "")
	c.want(c.send("GET", "/results/"+id+"/settings.json", ""), 404, "")
	run := c.send("GET", "/api/runs/"+id, "")
	if source := run.body["origin"].(map[string]any); source["schedule_id"] != "once" || source["scheduled_for"] != start {
		t.Fatalf("origin: %v", source)
	}
	// An operator can rerun the archived prompt. The schedule does not move.
	before := c.send("GET", "/api/schedules/once/status", "").body["next_at"]
	c.want(c.send("POST", "/api/runs/"+id+"/prompt.md/rerun", "{}"), 200, "")
	c.eventually("the rerun finishes", func() bool {
		return c.send("GET", "/api/schedules/once/status", "").body["active_run"] == nil
	})
	if after := c.send("GET", "/api/schedules/once/status", "").body["next_at"]; after != before || before == nil {
		t.Fatalf("a rerun moved the schedule from %v to %v", before, after)
	}
}

func TestRecurringAPIWithoutService(t *testing.T) {
	s := recurringSettings(t, nil)
	e := engineFor(t, s)
	defer e.close()
	c := &apiClient{t, e, e.handler(), s.folder("scheduled")}
	c.want(c.send("GET", "/api/schedules", ""), 503, "runtime_unavailable")
	if status := c.want(c.send("GET", "/api/status", ""), 200, ""); status.body["recurring"].(map[string]any)["enabled"] != false {
		t.Fatalf("status: %s", status.Body)
	}
}

func TestRecurringAPISendsTheRule(t *testing.T) {
	c := apiFor(t, nil)
	rules := map[string]string{
		"a-daily":    `{"type":"daily","at":"23:00"}`,
		"b-weekly":   `{"type":"weekly","days":["Friday","Monday","Wednesday"],"at":"11:00"}`,
		"c-cron":     `{"type":"cron","expression":"*/15 9-17 * * MON-FRI"}`,
		"d-interval": `{"type":"interval","every":"6h","anchor":"2027-01-02T09:00:00Z"}`,
		"e-script":   `{"type":"script"}`,
		"f-badcron":  `{"type":"cron","expression":"0 25 * * *"}`,
	}
	for id, rule := range rules {
		writeSchedule(t, c.root, id, scheduleFiles{Prompt: []byte("Work"), Settings: []byte(settingsJSON(id, true, rule)), Script: []byte("export default () => null;")})
	}
	writeSchedule(t, c.root, "g-broken", filesFor("{", "Work"))
	c.eventually("every folder is read", func() bool {
		for id := range rules {
			if c.send("GET", "/api/schedules/"+id+"/status", "").body["state"] == "calculating" {
				return false
			}
		}
		return c.send("GET", "/api/schedules/g-broken/status", "").body["state"] == "invalid"
	})
	rules["b-weekly"] = `{"type":"weekly","days":["Monday","Wednesday","Friday"],"at":"11:00"}` // The server keeps weekdays in week order.
	for id, rule := range rules {
		var want any
		if err := json.Unmarshal([]byte(rule), &want); err != nil {
			t.Fatal(err)
		}
		list := c.want(c.send("GET", "/api/schedules?q="+id, ""), 200, "")
		item := list.body["items"].([]any)[0].(map[string]any)
		status := c.want(c.send("GET", "/api/schedules/"+id+"/status", ""), 200, "").body
		for where, got := range map[string]any{"list": item["schedule"], "status": status["schedule"]} {
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s of %s: got %v, want %v", where, id, got, want)
			}
		}
	}
	bad := c.send("GET", "/api/schedules/f-badcron/status", "").body
	if bad["state"] != "invalid" || bad["issue"] == nil {
		t.Errorf("a refused rule is sent with its issue: %v", bad)
	}
	broken := c.want(c.send("GET", "/api/schedules/g-broken/status", ""), 200, "")
	list := c.want(c.send("GET", "/api/schedules?q=g-broken", ""), 200, "")
	for where, body := range map[string]string{"status": broken.Body.String(), "list": list.Body.String()} {
		if !strings.Contains(body, `"schedule":null`) {
			t.Errorf("%s of a broken settings.json has no null rule: %s", where, body)
		}
	}
}
