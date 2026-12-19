package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

const (
	logsTestRun  = "2026-12-18_1700"
	logsTestStep = "02a-refactor.md"
)

// logsFixture is a service with one finished run of two steps, and a way to ask it.
func logsFixture(t *testing.T, base string, extra func(config)) (*engine, *settings, func(method, target string) *httptest.ResponseRecorder) {
	t.Helper()
	s := testSettings(t, func(c config) {
		c["server"]["base_path"] = base
		if extra != nil {
			extra(c)
		}
	})
	r := run{ID: logsTestRun, Started: time.Now().Add(-time.Hour), Finished: time.Now()}
	for _, name := range []string{"01a-tests.md", logsTestStep} {
		r.Steps = append(r.Steps, &step{Name: name, Chain: "a", Slug: strings.TrimSuffix(name, ".md"), Status: "done"})
	}
	must(t, os.MkdirAll(filepath.Join(s.folder("results"), logsTestRun, ".state"), 0750))
	writer := &engine{s: s}
	must(t, writer.persist(&r))
	e := engineFor(t, s)
	t.Cleanup(e.close)
	handler := e.handler()
	return e, s, func(method, target string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(method, base+target, strings.NewReader("{}"))
		request.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(response, request)
		return response
	}
}

// shareFiles lists every file and folder under the share with its size and time.
func shareFiles(t *testing.T, s *settings) map[string]string {
	t.Helper()
	found := map[string]string{}
	must(t, filepath.WalkDir(s.path(s.str("folders", "share")), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			found[name] = fmt.Sprint(info.ModTime(), info.Size(), info.Mode())
		} else {
			found[name] = "folder"
		}
		return nil
	}))
	return found
}

// TestLogsAPIParameters refuses every parameter that is wrong, by its name, and
// touches nothing on the disk while it does.
func TestLogsAPIParameters(t *testing.T) {
	e, s, ask := logsFixture(t, "", nil)
	before := shareFiles(t, s)
	known := "step=" + logsTestRun + "/" + logsTestStep
	ok := []string{
		"/api/logs", "/api/logs/", "/api/logs/events",
		"/api/logs/size?from=2026-12-18T17:00&app=1", "/api/logs/size?from=2026-12-18T17:00:00Z&to=2026-12-19T08:00:00%2B02:00&app=1&" + known,
		"/api/logs/range?from=2026-12-18T17:00&steps=all", "/api/logs/range?from=2026-12-18T17:00&to=2026-12-18T18:00&app=1&" + known + "&max_rows=10&max_bytes=1000",
		"/api/logs/range?from=2026-12-18T17:00&app=1&" + known + "&after=a:20261218T170000.123Z:48211&after=s:" + logsTestRun + "/" + logsTestStep + ":12:0",
		"/api/logs/range?from=2026-12-18T17:00&steps=all&after=s:" + logsTestRun + "/01a-tests.md:0:3",
		"/api/logs/range?from=2026-12-18T17:00&app=0&" + known + "&after=s:" + logsTestRun + "%2F" + logsTestStep + ":12:0",
		"/api/logs/size?from=2026-10-25T01:30&app=1",
	}
	for _, target := range ok {
		if response := ask("GET", target); response.Code != 200 {
			t.Errorf("%s: %d %s", target, response.Code, response.Body)
		}
	}
	for target, name := range map[string]string{
		"/api/logs/size?app=1":                                                                                   "from",
		"/api/logs/size?from=yesterday&app=1":                                                                    "from",
		"/api/logs/size?from=2026-12-18&app=1":                                                                   "from",
		"/api/logs/size?from=2026-12-18T25:00&app=1":                                                             "from",
		"/api/logs/size?from=..&app=1":                                                                           "from",
		"/api/logs/size?from=2026-12-18T17:00%00&app=1":                                                          "from",
		"/api/logs/size?from=2026-12-18T17%2f00&app=1":                                                           "from",
		"/api/logs/size?from=2026-12-18T17:00&to=..&app=1":                                                       "to",
		"/api/logs/size?from=2026-12-18T17:00&app=%00":                                                           "app",
		"/api/logs/size?from=2026-12-18T17:00&steps=..":                                                          "steps",
		"/api/logs/size?from=2026-12-18T17:00&from=2026-12-18T18:00&app=1":                                       "from",
		"/api/logs/size?from=2026-12-18T18:00&to=2026-12-18T17:00&app=1":                                         "to",
		"/api/logs/size?from=2026-12-18T18:00&to=2026-12-18T18:00&app=1":                                         "to",
		"/api/logs/size?from=2026-12-18T17:00&to=soon&app=1":                                                     "to",
		"/api/logs/size?from=2026-12-18T17:00":                                                                   "source",
		"/api/logs/size?from=2026-12-18T17:00&app=yes":                                                           "app",
		"/api/logs/size?from=2026-12-18T17:00&steps=some":                                                        "steps",
		"/api/logs/size?from=2026-12-18T17:00&step=" + logsTestRun:                                               "step",
		"/api/logs/size?from=2026-12-18T17:00&step=2026-12-19_1700/01a-tests.md":                                 "step",
		"/api/logs/size?from=2026-12-18T17:00&step=" + logsTestRun + "/03a-docs.md":                              "step",
		"/api/logs/size?from=2026-12-18T17:00&step=" + logsTestRun + "/..":                                       "step",
		"/api/logs/size?from=2026-12-18T17:00&step=../" + logsTestStep:                                           "step",
		"/api/logs/size?from=2026-12-18T17:00&step=" + logsTestRun + "/%00":                                      "step",
		"/api/logs/size?from=2026-12-18T17:00&step=" + logsTestRun + "/a%2f" + logsTestStep:                      "step",
		"/api/logs/size?from=2026-12-18T17:00&app=1&max_rows=10":                                                 "max_rows",
		"/api/logs/size?from=2026-12-18T17:00&app=1&colour=red":                                                  "colour",
		"/api/logs/size?from=2026-12-18T17:00&app=1&%zz":                                                         "address",
		"/api/logs/range?from=2026-12-18T17:00&app=1&max_rows=0":                                                 "max_rows",
		"/api/logs/range?from=2026-12-18T17:00&app=1&max_rows=200001":                                            "max_rows",
		"/api/logs/range?from=2026-12-18T17:00&app=1&max_rows=ten":                                               "max_rows",
		"/api/logs/range?from=2026-12-18T17:00&app=1&max_bytes=104857601":                                        "max_bytes",
		"/api/logs/range?from=2026-12-18T17:00&app=1&max_bytes=-1":                                               "max_bytes",
		"/api/logs/range?from=2026-12-18T17:00&app=1&after=x":                                                    "after",
		"/api/logs/range?from=2026-12-18T17:00&app=1&after=a:..:0":                                               "after",
		"/api/logs/range?from=2026-12-18T17:00&app=1&after=a:20261218T170000.123Z:-1":                            "after",
		"/api/logs/range?from=2026-12-18T17:00&app=1&after=a:20261218T170000.123Z%00:5":                          "after",
		"/api/logs/range?from=2026-12-18T17:00&app=1&after=s:" + logsTestRun + "/" + logsTestStep + ":12:0":      "after",
		"/api/logs/range?from=2026-12-18T17:00&" + known + "&after=a:20261218T170000.123Z:5":                     "after",
		"/api/logs/range?from=2026-12-18T17:00&steps=all&after=s:" + logsTestRun + "/../x:12:0":                  "after",
		"/api/logs/range?from=2026-12-18T17:00&steps=all&after=s:../" + logsTestStep + ":12:0":                   "after",
		"/api/logs/range?from=2026-12-18T17:00&steps=all&after=s:" + logsTestRun + "%2f" + logsTestStep + ":x:0": "after",
		"/api/logs/raw":             "ref",
		"/api/logs/raw?ref=nothing": "ref",
		"/api/logs/raw?ref=a:20261218T170000.123Z:5&view=html":                  "view",
		"/api/logs/raw?ref=a:20261218T170000.123Z:5&offset=-1":                  "offset",
		"/api/logs/raw?ref=a:20261218T170000.123Z:5&length=0":                   "length",
		"/api/logs/raw?ref=a:20261218T170000.123Z:5&length=262145":              "length",
		"/api/logs/raw?ref=a:20261218T170000.123Z:5&download=yes":               "download",
		"/api/logs/raw?ref=s:" + logsTestRun + "/03a-docs.md:0:0":               "ref",
		"/api/logs/raw?ref=s:%2e%2e/" + logsTestStep + ":0:0":                   "ref",
		"/api/logs/download?run=2026-12-19_1700":                                "run",
		"/api/logs/download?run=..":                                             "run",
		"/api/logs/download?run=%00":                                            "run",
		"/api/logs/download?from=2026-12-18T17:00&app=1&format=..":              "format",
		"/api/logs/download?from=2026-12-18T17:00&app=1&format=jsonl%2f":        "format",
		"/api/logs/raw?ref=a:20261218T170000.123Z:5&view=..":                    "view",
		"/api/logs/raw?ref=a:20261218T170000.123Z:5&view=%00":                   "view",
		"/api/logs/raw?ref=a:20261218T170000.123Z%2f..:5":                       "ref",
		"/api/logs/raw?ref=s:" + logsTestRun + "/" + logsTestStep + "%2f..:0:0": "ref",
		"/api/logs/download?run=" + logsTestRun + "%2f..":                       "run",
		"/api/logs/download?run=" + logsTestRun + "&format=jsonl":               "run",
		"/api/logs/download?from=2026-12-18T17:00&app=1":                        "format",
		"/api/logs/download?from=2026-12-18T17:00&app=1&format=csv":             "format",
		"/api/logs/events?from=2026-12-18T17:00":                                "from",
	} {
		response := ask("GET", target)
		var answer struct{ Error string }
		_ = json.Unmarshal(response.Body.Bytes(), &answer)
		if response.Code != 400 || !strings.HasPrefix(answer.Error, name+" ") {
			t.Errorf("%s: %d %q, want 400 that begins with %q", target, response.Code, answer.Error, name)
		}
	}
	for _, kind := range []string{`{"kind":"tools"}`, `{"kind":"../action"}`, `{"kind":"action\u0000"}`, `{"kind":"answer%2f"}`, `{"kind":"answer/.."}`, `{}`, `[]`, `{"kind":`} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest("POST", "/api/logs/chat", strings.NewReader(kind))
		request.Header.Set("Content-Type", "application/json")
		e.handler().ServeHTTP(response, request)
		var answer struct{ Error string }
		_ = json.Unmarshal(response.Body.Bytes(), &answer)
		if response.Code != 400 || !strings.HasPrefix(answer.Error, "kind ") {
			t.Errorf("chat with %s: %d %q", kind, response.Code, answer.Error)
		}
	}
	// A ref whose file is gone is the only 404 of a path that exists.
	if response := ask("GET", "/api/logs/raw?ref=a:20261218T170000.123Z:5"); response.Code != 404 {
		t.Errorf("a removed file gave %d", response.Code)
	}
	for _, target := range []string{"/api/logs/nothing", "/api/logs/size/more", "/api/logs/..", "/api/logs/%2e%2e"} {
		if response := ask("GET", target); response.Code != 404 {
			t.Errorf("%s: %d", target, response.Code)
		}
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"} {
		for _, path := range []string{"/api/logs", "/api/logs/events", "/api/logs/size?from=2026-12-18T17:00&app=1", "/api/logs/range?from=2026-12-18T17:00&app=1", "/api/logs/raw?ref=a:20261218T170000.123Z:5", "/api/logs/download?run=" + logsTestRun} {
			if response := ask(method, path); response.Code != 405 || !strings.Contains(response.Header().Get("Allow"), "GET") {
				t.Errorf("%s %s: %d", method, path, response.Code)
			}
		}
		if method != "POST" {
			if response := ask(method, "/api/logs/chat"); response.Code != 405 || response.Header().Get("Allow") != "POST" {
				t.Errorf("%s chat: %d", method, response.Code)
			}
		}
	}
	if after := shareFiles(t, s); !reflect.DeepEqual(before, after) {
		t.Errorf("the requests changed the share:\n%v\n%v", before, after)
	}
}

// TestLogsAPIQuery reads the times and sources of a range as the specification says.
func TestLogsAPIQuery(t *testing.T) {
	e, s, _ := logsFixture(t, "", nil)
	zone := s.zone
	query := func(text string) logQuery {
		t.Helper()
		values, err := url.ParseQuery(text)
		must(t, err)
		q, err := e.logsQuery(values, s, "range")
		must(t, err)
		return q
	}
	for text, want := range map[string]time.Time{
		"from=2026-12-18T17:00":              time.Date(2026, 12, 18, 17, 0, 0, 0, zone),
		"from=2026-12-18T17:00:05":           time.Date(2026, 12, 18, 17, 0, 5, 0, zone),
		"from=2026-12-18T17:00:05.250":       time.Date(2026, 12, 18, 17, 0, 5, 250e6, zone),
		"from=2026-12-18T15:00:00Z":          time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC),
		"from=2026-12-18T17:00:00.5%2B02:00": time.Date(2026, 12, 18, 15, 0, 0, 500e6, time.UTC),
		// The hour that exists twice: its first time, as the schedule reads it.
		"from=2026-10-25T01:30": time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC),
		"from=2026-10-25T00:30": time.Date(2026, 10, 24, 21, 30, 0, 0, time.UTC),
		"from=2026-10-25T02:30": time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC),
	} {
		if q := query(text + "&app=1"); !q.From.Equal(want) || !q.To.IsZero() || !q.App {
			t.Errorf("%s gave %v to %v", text, q.From.UTC(), q.To)
		}
	}
	q := query("from=2026-12-18T17:00&to=2026-12-19T08:00&app=1&steps=all&step=" + logsTestRun + "/" + logsTestStep + "&after=a:20261218T170000.123Z-2:7&after=s:" + logsTestRun + "/" + logsTestStep + ":12:3&max_rows=5&max_bytes=9")
	want := logQuery{From: time.Date(2026, 12, 18, 17, 0, 0, 0, zone), To: time.Date(2026, 12, 19, 8, 0, 0, 0, zone), App: true, AllSteps: true,
		Steps: []where{{Run: logsTestRun, Step: logsTestStep}}, MaxRows: 5, MaxBytes: 9,
		After: []logRef{{File: "20261218T170000.123Z-2", Offset: 7}, {Run: logsTestRun, Step: logsTestStep, Offset: 12, Part: 3}}}
	if !q.From.Equal(want.From) || !q.To.Equal(want.To) {
		t.Errorf("the range is %v to %v", q.From, q.To)
	}
	q.From, q.To, want.From, want.To = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	if !reflect.DeepEqual(q, want) {
		t.Errorf("the query is\n%+v, want\n%+v", q, want)
	}
	if got := query("from=2026-12-18T17:00&app=1"); got.MaxRows != logsMaxRows || got.MaxBytes != logsMaxBytes {
		t.Errorf("a range without limits gets %d rows and %d bytes", got.MaxRows, got.MaxBytes)
	}
	for _, ref := range []string{"a:20261218T170000.123Z:48211", "a:20261218T170000.123Z-12:0", "s:" + logsTestRun + "/" + logsTestStep + ":0:0", "s:2026-12-18_17:00/0:1a.md:5:12"} {
		parsed, err := parseLogRef(ref)
		if err != nil || parsed.String() != ref {
			t.Errorf("%s came back as %q: %v", ref, parsed.String(), err)
		}
	}
	if parsed, _ := parseLogRef("s:2026-12-18_17:00/0:1a.md:5:12"); parsed.Run != "2026-12-18_17:00" || parsed.Step != "0:1a.md" || parsed.Offset != 5 || parsed.Part != 12 {
		t.Errorf("a name with colons was read as %+v", parsed)
	}
}

// blockedWriter keeps a response waiting until the test lets it go.
type blockedWriter struct {
	header  http.Header
	code    int
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockedWriter) Header() http.Header { return b.header }
func (b *blockedWriter) WriteHeader(code int) {
	if b.code == 0 {
		b.code = code
	}
}
func (b *blockedWriter) Write(p []byte) (int, error) {
	b.WriteHeader(200)
	b.once.Do(func() { close(b.started) })
	<-b.release
	return len(p), nil
}

// TestLogsAPILimit lets four range, download or ZIP requests run at once, not five.
func TestLogsAPILimit(t *testing.T) {
	e, _, ask := logsFixture(t, "", nil)
	handler := e.handler()
	target := "/api/logs/range?from=2026-12-18T17:00&app=1"
	var waiting []*blockedWriter
	done := make(chan struct{}, logsSlots)
	for i := 0; i < logsSlots; i++ {
		w := &blockedWriter{header: http.Header{}, started: make(chan struct{}), release: make(chan struct{})}
		waiting = append(waiting, w)
		go func() {
			handler.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
			done <- struct{}{}
		}()
		select {
		case <-w.started:
		case <-time.After(5 * time.Second):
			t.Fatal("a range request did not begin to answer")
		}
	}
	for _, path := range []string{target, "/api/logs/download?run=" + logsTestRun, "/api/logs/download?from=2026-12-18T17:00&app=1&format=jsonl"} {
		response := ask("GET", path)
		var answer struct{ Error string }
		_ = json.Unmarshal(response.Body.Bytes(), &answer)
		if response.Code != 429 || answer.Error == "" {
			t.Errorf("a fifth request %s gave %d %q", path, response.Code, answer.Error)
		}
	}
	for _, path := range []string{"/api/logs", "/api/logs/events", "/api/logs/size?from=2026-12-18T17:00&app=1"} {
		if response := ask("GET", path); response.Code != 200 {
			t.Errorf("%s waits for the long requests: %d", path, response.Code)
		}
	}
	close(waiting[0].release)
	<-done
	if response := ask("GET", target); response.Code != 200 || !strings.Contains(response.Body.String(), `"end":true`) {
		t.Errorf("after one ended: %d %s", response.Code, response.Body)
	}
	for _, w := range waiting[1:] {
		close(w.release)
		<-done
	}
	if len(logsBusy) != 0 {
		t.Errorf("%d places are still taken", len(logsBusy))
	}
}

// TestLogsAPIInfo says how the log and the chat are, and why the chat is not ready.
func TestLogsAPIInfo(t *testing.T) {
	health := logsHealth
	t.Cleanup(func() { logsHealth = health })
	template := filepath.Join(t.TempDir(), "logs-chat.txt")
	text, err := os.ReadFile("templates/logs-chat.txt")
	must(t, err)
	write(t, template, string(text))
	since := time.Date(2026, 12, 18, 19, 4, 0, 0, time.UTC)
	oldest := time.Date(2026, 11, 18, 17, 0, 0, 123e6, time.UTC)
	for _, c := range []struct {
		name   string
		health logHealth
		config func(c config)
		ready  bool
		reason string
	}{
		{"works", logHealth{Writable: true, Oldest: oldest, Newest: since}, nil, true, ""},
		{"log fails", logHealth{Writable: false, Error: "write logs/nightagent-20261218T170000.000Z.jsonl: no space left on device", Since: since, Oldest: oldest, Newest: since}, nil, true, ""},
		{"no model", logHealth{Writable: true}, func(c config) { c["report"]["url"] = "" }, false, "No report model is set"},
		{"no model name", logHealth{Writable: true}, func(c config) { c["report"]["model"] = "" }, false, "No report model is set"},
		{"small window", logHealth{Writable: true}, func(c config) { c["report"]["context_window"] = 7999 }, false, "8,000"},
		{"small limit", logHealth{Writable: true}, func(c config) {
			c["logs"]["chat_context"] = 8000
			c["report"]["context_window"] = 6000
			c["report"]["reserved_output"] = 1000
		}, false, "6,000"},
		{"no template", logHealth{Writable: true}, func(c config) { c["logs"]["chat_template"] = filepath.Join(filepath.Dir(template), "missing.txt") }, false, "missing.txt"},
		{"no results", logHealth{Writable: true}, func(c config) {
			write(t, template, strings.Replace(string(text), "{results}", "", 1))
		}, false, "{results}"},
	} {
		write(t, template, string(text))
		logsHealth = func() logHealth { return c.health }
		_, s, ask := logsFixture(t, "", func(config config) {
			config["report"]["url"] = "http://vllm.example:8000"
			config["report"]["context_window"] = 64000
			config["report"]["reserved_output"] = 4096
			config["logs"]["chat_template"] = template
			config["schedule"]["timezone"] = "Asia/Jerusalem"
			if c.config != nil {
				c.config(config)
			}
		})
		response := ask("GET", "/api/logs")
		var info struct {
			Now, Timezone, Level string
			Log                  map[string]any
			Chat                 map[string]any
			Limits               map[string]float64
		}
		must(t, json.Unmarshal(response.Body.Bytes(), &info))
		now, err := time.Parse(time.RFC3339Nano, info.Now)
		if response.Code != 200 || err != nil || time.Since(now) > time.Minute || info.Timezone != "Asia/Jerusalem" || info.Level != "info" {
			t.Errorf("%s: %d %s", c.name, response.Code, response.Body)
		}
		wantLog := map[string]any{"writable": c.health.Writable}
		for key, at := range map[string]time.Time{"since": c.health.Since, "oldest": c.health.Oldest, "newest": c.health.Newest} {
			if !at.IsZero() {
				wantLog[key] = at.Format("2006-01-02T15:04:05.000Z")
			}
		}
		if c.health.Error != "" {
			wantLog["error"] = c.health.Error
		}
		if !reflect.DeepEqual(info.Log, wantLog) {
			t.Errorf("%s: the log is %v, want %v", c.name, info.Log, wantLog)
		}
		if info.Chat["ready"] != c.ready || !strings.Contains(fieldText(info.Chat["reason"]), c.reason) || c.ready != (info.Chat["reason"] == nil) {
			t.Errorf("%s: the chat is %v", c.name, info.Chat)
		}
		if c.ready && (info.Chat["host"] != "vllm.example:8000" || info.Chat["model"] != s.str("report", "model") || info.Chat["context"] != 16000.0 || info.Chat["reply"] != 4000.0 ||
			info.Chat["limit"] != 11800.0 || info.Chat["rounds"] != 8.0 || info.Chat["calls"] != 16.0 || info.Chat["chars_per_token"] != 3.0) {
			t.Errorf("%s: the chat is %v", c.name, info.Chat)
		}
		if info.Limits["rows"] != logsMaxRows || info.Limits["bytes"] != logsMaxBytes {
			t.Errorf("%s: the limits are %v", c.name, info.Limits)
		}
	}
}

// sessionEventNames are section 9 of events.md: name and level.
const sessionEventNames = `session.attempt info
session.note info
session.started info
session.said info
session.tool_called info
session.tool_failed warn
session.tool_result debug
session.thought debug
session.compacted info
session.problem warn
session.finished info
session.failed error
session.stderr warn
session.output info
session.other debug`

// TestLogsAPIEvents gives the whole registry with the session rows, as it is in the code.
func TestLogsAPIEvents(t *testing.T) {
	var sessions []string
	for _, d := range sessionEvents {
		sessions = append(sessions, d.Name+" "+d.Level)
		if d.Meaning == "" || len(d.Fields) == 0 || d.Fields[0].Name != "attempt" || d.Fields[0].Optional || d.Hint != "" || d.has("err") || eventNamed(d.Name) != nil {
			t.Errorf("%s: %+v", d.Name, d)
		}
		for _, f := range d.Fields[1:] {
			if !f.Optional || f.Meaning == "" {
				t.Errorf("%s.%s is not an optional field with a meaning", d.Name, f.Name)
			}
		}
	}
	if strings.Join(sessions, "\n") != sessionEventNames {
		t.Errorf("the session events are\n%s", strings.Join(sessions, "\n"))
	}
	_, _, ask := logsFixture(t, "", nil)
	response := ask("GET", "/api/logs/events")
	var answer struct {
		Events []struct {
			Name, Level, Area, Meaning, Hint string
			Hints                            map[string]string
			Fields                           []struct {
				Name, Meaning string
				Optional      bool
			}
			Folds, Retired bool
		}
	}
	must(t, json.Unmarshal(response.Body.Bytes(), &answer))
	all := append(append([]*eventDef{}, eventList...), sessionEvents...)
	if response.Code != 200 || len(answer.Events) != len(all) {
		t.Fatalf("%d with %d events, want %d", response.Code, len(answer.Events), len(all))
	}
	for i, d := range all {
		got := answer.Events[i]
		area, _, _ := strings.Cut(d.Name, ".")
		if got.Name != d.Name || got.Level != d.Level || got.Area != area || got.Meaning != d.Meaning || got.Hint != d.Hint || got.Folds != d.Folds || got.Retired != d.Retired || len(got.Fields) != len(d.Fields) {
			t.Errorf("%s came as %+v", d.Name, got)
			continue
		}
		if len(d.Hints) > 0 && !reflect.DeepEqual(got.Hints, d.Hints) {
			t.Errorf("%s has the hints %v", d.Name, got.Hints)
		}
		for j, f := range d.Fields {
			if got.Fields[j].Name != f.Name || got.Fields[j].Meaning != f.Meaning || got.Fields[j].Optional != f.Optional {
				t.Errorf("%s.%s came as %+v", d.Name, f.Name, got.Fields[j])
			}
		}
	}
}

// TestLogsAPILogin keeps every path of the log behind the login, also under a base path.
func TestLogsAPILogin(t *testing.T) {
	for _, base := range []string{"", "/night"} {
		e, _, _ := logsFixture(t, base, func(c config) {
			c["server"]["username"] = "operator"
			c["server"]["password"] = "a long password"
		})
		handler := e.handler()
		for _, path := range []string{"/api/logs", "/api/logs/events", "/api/logs/size?from=2026-12-18T17:00&app=1", "/api/logs/range?from=2026-12-18T17:00&app=1",
			"/api/logs/raw?ref=a:20261218T170000.123Z:5", "/api/logs/download?run=" + logsTestRun, "/api/logs/chat"} {
			method := "GET"
			if strings.HasSuffix(path, "/chat") {
				method = "POST"
			}
			for _, login := range []bool{false, true} {
				request := httptest.NewRequest(method, base+path, strings.NewReader(`{"kind":"action"}`))
				request.Header.Set("Content-Type", "application/json")
				if login {
					request.SetBasicAuth("operator", "a long password")
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				if !login && (response.Code != 401 || strings.Contains(response.Body.String(), `"`)) {
					t.Errorf("%s%s without the login: %d %s", base, path, response.Code, response.Body)
				}
				if login && (response.Code == 401 || response.Code == 404 && !strings.Contains(path, "raw")) {
					t.Errorf("%s%s with the login: %d %s", base, path, response.Code, response.Body)
				}
			}
			if base != "" {
				request := httptest.NewRequest(method, path, strings.NewReader(`{"kind":"action"}`))
				request.Header.Set("Content-Type", "application/json")
				request.SetBasicAuth("operator", "a long password")
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				if response.Code != 404 {
					t.Errorf("%s answers outside the base path: %d", path, response.Code)
				}
			}
		}
	}
}

// TestLogsAPIAnswers sends on what the reader gives: a range in parts with its
// state first and its end last, a range cut off when the reader fails, and the
// full text of a row in parts or as a file.
func TestLogsAPIAnswers(t *testing.T) {
	got := captureEvents(t)
	ranged := func(rows int, fail error) logsReader {
		return func(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error) {
			if err := each(logRow{State: &logRangeState{Runs: []logRunState{{Run: logsTestRun}}, Steps: []logStepState{}}}); err != nil {
				return logEnd{}, err
			}
			for i := 0; i < rows; i++ {
				if err := each(logRow{Ref: fmt.Sprintf("a:20261218T170000.000Z:%d", i), TS: int64(i), Event: "step.done", Message: strings.Repeat("x", 300)}); err != nil {
					return logEnd{}, err
				}
			}
			if fail != nil {
				return logEnd{}, fail
			}
			return logEnd{End: true, Rows: rows, Last: []string{fmt.Sprintf("a:20261218T170000.000Z:%d", rows-1)}}, nil
		}
	}
	request := httptest.NewRequest("GET", "/api/logs/range?from=2026-12-18T17:00&app=1", nil)
	response := httptest.NewRecorder()
	logsStreamRange(response, request, logQuery{}, ranged(1000, nil))
	lines := strings.Split(strings.TrimSuffix(response.Body.String(), "\n"), "\n")
	if response.Code != 200 || len(lines) != 1002 || !strings.HasPrefix(lines[0], `{"state":{"runs":[{"run":"`+logsTestRun) ||
		lines[1001] != `{"end":true,"rows":1000,"damaged":0,"last":["a:20261218T170000.000Z:999"]}` || !response.Flushed ||
		response.Header().Get("Content-Type") != "application/x-ndjson; charset=utf-8" {
		t.Fatalf("%d with %d lines, flushed %t: %.200s … %s", response.Code, len(lines), response.Flushed, lines[0], lines[len(lines)-1])
	}
	if lines[1] != `{"ref":"a:20261218T170000.000Z:0","event":"step.done","message":"`+strings.Repeat("x", 300)+`"}` {
		t.Errorf("a row is %s", lines[1])
	}
	// The reader fails after the answer began: it ends without its end line.
	response = httptest.NewRecorder()
	logsStreamRange(response, request, logQuery{}, ranged(1000, errors.New("the share is gone")))
	lines = strings.Split(strings.TrimSuffix(response.Body.String(), "\n"), "\n")
	if response.Code != 200 || len(lines) != 1001 || strings.Contains(lines[1000], `"end"`) {
		t.Errorf("a range that failed in its middle: %d with %d lines, the last %.80s", response.Code, len(lines), lines[len(lines)-1])
	}
	// It fails before: an answer with the status of the error.
	for _, c := range []struct {
		err    error
		status int
	}{{logsMistake("after names a file that is not a log file"), 400}, {errLogGone, 404}, {errors.New("read logs: input/output error"), 500}} {
		response = httptest.NewRecorder()
		logsStreamRange(response, request, logQuery{}, ranged(3, c.err))
		var answer struct{ Error string }
		if json.Unmarshal(response.Body.Bytes(), &answer); response.Code != c.status || answer.Error != c.err.Error() {
			t.Errorf("%v gave %d %s", c.err, response.Code, response.Body)
		}
	}
	if failed := got.named("request.failed"); len(failed) != 1 || failed[0].Data["status"] != 500 || failed[0].Data["path"] != "/api/logs/range" || failed[0].Data["method"] != "GET" {
		t.Errorf("request.failed came as %+v", failed)
	}
	// The full text of a row, by characters, in parts or as a file.
	text := []rune(strings.Repeat("שורה ארוכה 🌙 ", 30000))
	parts := 0
	read := func(fail int) logsTexts {
		return func(ref, view string, offset, length int) (logText, error) {
			parts++
			if parts == fail {
				return logText{}, errLogGone
			}
			end := min(offset+length, len(text))
			next := end
			if end == len(text) {
				next = 0
			}
			return logText{Text: string(text[offset:end]), Next: next, Total: len(text)}, nil
		}
	}
	raw := httptest.NewRequest("GET", "/api/logs/raw?ref=a:20261218T170000.000Z:5", nil)
	response = httptest.NewRecorder()
	logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "text", offset: 6000, length: 6000}, read(0))
	var part logText
	if json.Unmarshal(response.Body.Bytes(), &part); response.Code != 200 || part.Text != string(text[6000:12000]) || part.Next != 12000 || part.Total != len(text) {
		t.Errorf("a part: %d, next %d of %d", response.Code, part.Next, part.Total)
	}
	parts = 0
	response = httptest.NewRecorder()
	logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "line", length: 6000, download: true}, read(0))
	if response.Code != 200 || response.Body.String() != string(text) || parts != 2 || response.Header().Get("Content-Disposition") != `attachment; filename="nightagent-line.txt"` {
		t.Errorf("the download: %d, %d of %d characters in %d parts, %q", response.Code, utf8.RuneCount(response.Body.Bytes()), len(text), parts, response.Header().Get("Content-Disposition"))
	}
	for fail, want := range map[int]int{1: 404, 2: 200} {
		parts = 0
		response = httptest.NewRecorder()
		logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "text", length: 6000, download: true}, read(fail))
		if response.Code != want || fail == 2 && utf8.RuneCount(response.Body.Bytes()) != logsRawMax {
			t.Errorf("a download whose part %d is gone: %d with %d characters", fail, response.Code, utf8.RuneCount(response.Body.Bytes()))
		}
	}
	parts = 0
	response = httptest.NewRecorder()
	logsRawAnswer(response, raw, logsRawAsk{ref: "a:20261218T170000.000Z:5", view: "text", length: 6000}, read(1))
	if response.Code != 404 {
		t.Errorf("a row whose file is gone: %d", response.Code)
	}
}
