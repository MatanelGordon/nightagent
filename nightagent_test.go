package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func write(t *testing.T, path, contents string) {
	t.Helper()
	must(t, os.WriteFile(path, []byte(contents), 0600))
}
func testSettings(t *testing.T, extra func(config)) *settings {
	t.Helper()
	cwd, err := os.Getwd()
	must(t, err)
	dir := t.TempDir()
	c := defaults()
	c["schedule"]["days"] = []string{}
	c["schedule"]["stop_after"] = ""
	c["budget"]["retry_minutes"] = 0.004
	c["budget"]["backoff"] = "20ms"
	c["budget"]["max_retries"] = 1
	c["harness"]["command"] = []string{filepath.Join(cwd, "build", "fake-claude"), "-p", "{prompt}", "--append-system-prompt", "{night_note}"}
	c["harness"]["workdir"] = dir
	c["harness"]["timeout"] = "8s"
	c["report"]["url"] = "http://fake.internal"
	c["report"]["model"] = "test-model"
	c["report"]["context_window"] = 3000
	c["report"]["reserved_output"] = 350
	c["report"]["retry_interval"] = "50ms"
	for _, section := range []string{"harness", "claude", "report"} {
		for key, value := range c[section] {
			if name, ok := value.(string); ok && strings.HasPrefix(name, "templates/") {
				c[section][key] = filepath.Join(cwd, name)
			}
		}
	}
	if extra != nil {
		extra(c)
	}
	s, err := effective(filepath.Join(dir, "nightagent.yaml"), c)
	must(t, err)
	must(t, s.dirs())
	t.Setenv("FAKE_CLAUDE_STATE", dir)
	return s
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

const testSummary = `{"title":"Worked through the night","tldr":"The simulated result is ready.","decisions":[{"what":"Updated tests","why":"Verified behavior"}],"needs_attention":[],"left_undone":[],"notes":"<script>alert(0)</script>"}`

func fakeModel(s *settings, invalid bool) *reportModel {
	m := newReportModel(s)
	m.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "fake.internal" {
			return nil, fmt.Errorf("unexpected model host %s", req.URL.Host)
		}
		var payload struct {
			Prompt   string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			return nil, err
		}
		response := httptest.NewRecorder()
		if req.URL.Path == "/tokenize" {
			respond(response, map[string]int{"count": (len(payload.Prompt) + 2) / 3})
		} else if req.URL.Path == "/v1/chat/completions" {
			question := payload.Messages[0].Content
			text := "Short summary of the completed work."
			if strings.Contains(question, "Return only a JSON object") {
				text = testSummary
				if invalid {
					text = "Malformed result."
				}
			}
			respond(response, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}}}})
		} else {
			return nil, errors.New("unexpected endpoint")
		}
		return response.Result(), nil
	})
	return m
}
func engineFor(t *testing.T, s *settings) *engine {
	t.Helper()
	e, err := openEngine(s)
	must(t, err)
	e.mu.Lock()
	e.model = func(s *settings) *reportModel { return fakeModel(s, false) }
	e.mu.Unlock()
	return e
}
func finish(t *testing.T, e *engine, id string, ready func(*run) bool) run {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		r := e.getRun(id)
		ok := r != nil && ready(r)
		b, _ := json.Marshal(r)
		e.mu.Unlock()
		if ok {
			var result run
			must(t, json.Unmarshal(b, &result))
			return result
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	b, _ := json.MarshalIndent(e.getRun(id), "", "  ")
	t.Fatalf("timed out waiting for %s: %s", id, b)
	return run{}
}
func startTest(t *testing.T, e *engine) string {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.trigger("manual", time.Now())
	must(t, err)
	return r.ID
}
func prompts(t *testing.T, s *settings, files map[string]string) {
	t.Helper()
	for name, body := range files {
		write(t, filepath.Join(s.folder("inbox"), name), body)
	}
}

func TestPromptValidation(t *testing.T) {
	s := testSettings(t, nil)
	prompts(t, s, map[string]string{"1a-plan.md": "---\nmodel: test\nmax_retries: 0\nextra_args: [--test]\n---\nPlan updates.", "01a-duplicate.md": "Body", "2a-next.md": "Next", "3b-invalid.md": "---\nextra_arg: bad\n---\nBad", "notes.md": "Ignored", "2b-valid.md": "---\r\nskip_report: true\r\n---\r\nExample"})
	items, err := scanPrompts(s, s.folder("inbox"))
	must(t, err)
	byName := map[string]prompt{}
	for _, p := range items {
		byName[p.Name] = p
	}
	if p := byName["1a-plan.md"]; p.Chain != "a" || p.Order != 1 || p.Body != "Plan updates." || p.Options.Model != "test" || p.Options.MaxRetries == nil || *p.Options.MaxRetries != 0 || !strings.Contains(p.Issue, "Duplicate") {
		t.Fatalf("parsed prompt: %+v", p)
	}
	if !byName["notes.md"].Ignored || byName["3b-invalid.md"].Issue == "" || !byName["2b-valid.md"].Options.SkipReport {
		t.Fatalf("wrong validation result: %+v", byName)
	}
	if items[1].Order != 1 || items[2].Order != 1 || items[3].Order != 2 {
		t.Fatal("chain ordering is incorrect")
	}
}
func TestScheduleDSTAndMidnight(t *testing.T) {
	s := testSettings(t, func(c config) {
		c["schedule"]["timezone"] = "America/New_York"
		c["schedule"]["days"] = []string{"Sunday"}
		c["schedule"]["start"] = "02:30"
	})
	spring := time.Date(2026, 3, 8, 0, 0, 0, 0, s.zone)
	if got := s.next(spring).Format("15:04 MST"); got != "03:00 EDT" {
		t.Fatalf("DST gap: %s", got)
	}
	fall := time.Date(2026, 11, 1, 0, 0, 0, 0, s.zone)
	if got := wall(fall, "01:30").Format("15:04 MST"); got != "01:30 EDT" {
		t.Fatalf("DST fold: %s", got)
	}
	s.values["schedule"]["start"] = "17:00"
	start := time.Date(2026, 12, 13, 18, 0, 0, 0, s.zone)
	if got := s.deadline(start, "07:30"); got.Day() != 14 || got.Hour() != 7 || got.Minute() != 30 {
		t.Fatalf("overnight cutoff: %s", got)
	}
	manual := time.Date(2026, 12, 13, 9, 0, 0, 0, s.zone)
	if got := s.deadline(manual, "07:30"); got.Day() != 14 || got.Hour() != 7 || got.Minute() != 30 {
		t.Fatalf("manual run after yesterday's cutoff should use the next cutoff: %s", got)
	}
}
func TestConfigurationAndEnvironment(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, "server:\n  port: 9091\nreport:\n  token: from-yaml\n")
	t.Setenv("NIGHTAGENT_REPORT_TOKEN", "from-prefixed-env")
	t.Setenv("VLLM_TOKEN", "from-vllm-env")
	t.Setenv("NIGHTAGENT_SERVER_PORT", "9092")
	t.Setenv("NIGHTAGENT_SCHEDULE_DAYS", "[]")
	s, err := loadSettings(file)
	must(t, err)
	if s.integer("server", "port") != 9092 || s.str("report", "token") != "from-vllm-env" || s.env["report.token"] != "VLLM_TOKEN" || len(s.list("schedule", "days")) != 0 {
		t.Fatal("environment precedence wrong")
	}
	if settingsView(s)["values"].(config)["report"]["token"] == "from-vllm-env" {
		t.Fatal("settings leaked token")
	}
	write(t, file, "server:\n  unsupported: true\n")
	if _, err = loadSettings(file); err == nil {
		t.Fatal("unknown config key accepted")
	}
}
func TestBudgetClassificationAndBackoff(t *testing.T) {
	s := testSettings(t, func(c config) { c["budget"]["exit_codes"] = []int{77} })
	for _, test := range []struct {
		name     string
		o        outcome
		expected bool
	}{
		{"stderr", outcome{err: errors.New("exit status 1"), diagnostics: "Usage limit reached"}, true},
		{"subtype", outcome{err: errors.New("the harness reported: error_rate_limit"), reason: "error_rate_limit"}, true},
		{"the harness gives another reason", outcome{err: errors.New("exit status 1"), reason: "context window exceeded", diagnostics: "429, retrying\ncontext window exceeded"}, false},
		{"NightAgent's own error", outcome{err: errors.New("git worktree: dubious ownership in repository at '/srv/budget-api'")}, false},
		{"code", outcome{err: errors.New("exit status 77"), code: 77}, true},
		{"successful", outcome{answer: "The budget is 50 dollars"}, false},
		{"ordinary", outcome{err: errors.New("invalid flag")}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if isBudget(s, test.o) != test.expected {
				t.Fatal("wrong classification")
			}
		})
	}
	if retryDelay(time.Second, 1) != time.Second || retryDelay(time.Second, 3) != 4*time.Second || retryDelay(time.Second, 20) != 64*time.Second {
		t.Fatal("wrong backoff")
	}
}
func TestFullNight(t *testing.T) {
	s := testSettings(t, nil)
	prompts(t, s, map[string]string{
		"1a-budget.md": "[BUDGET:2] Wait twice", "2a-next.md": "Then continue",
		"1b-fail.md": "[FAIL] Simulate ordinary failure", "2b-skipped.md": "Do not launch",
		"1c-long.md": "[LONG] Create a large stream",
	})
	if _, err := os.Stat(s.list("harness", "command")[0]); err != nil {
		t.Fatal("build the fake with make test")
	}
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	r := finish(t, e, id, func(r *run) bool {
		return !r.Finished.IsZero() && r.getStep("1c-long.md").Report == "ready" && r.getStep("2a-next.md").Report == "ready" && r.getStep("1b-fail.md").Report == "ready"
	})
	budget, fail, next := r.getStep("1a-budget.md"), r.getStep("1b-fail.md"), r.getStep("2a-next.md")
	if budget.Attempts != 3 || budget.Waits != 2 || budget.Session == "" || budget.Status != "done" || fail.Attempts != 2 || fail.Status != "failed" || r.getStep("2b-skipped.md").Status != "skipped" || next.Started.Before(budget.Finished) {
		t.Fatalf("incorrect run: %+v, %+v, %+v", budget, fail, next)
	}
	if fail.Started.After(budget.Finished) {
		t.Fatal("chains did not run in parallel")
	}
	log, err := os.ReadFile(filepath.Join(s.folder("results"), id, ".state", budget.Name+".log"))
	must(t, err)
	if strings.Count(string(log), "resuming: true") != 2 {
		t.Fatal("resume was not used twice")
	}
	b, err := os.ReadFile(filepath.Join(s.folder("responses"), id, "1c-long.html"))
	must(t, err)
	for _, expected := range []string{"Worked through the night", "Execution timeline", "&lt;script&gt;", "data:font/woff2;base64,"} {
		if !strings.Contains(string(b), expected) {
			t.Fatalf("report missing %q", expected)
		}
	}
	index, err := os.ReadFile(filepath.Join(s.folder("responses"), id, "index.html"))
	must(t, err)
	if !strings.Contains(string(index), "1c-long.html") {
		t.Fatal("run index missing linked report")
	}
	if _, err = os.Stat(filepath.Join(s.folder("inbox"), budget.Name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("move mode left prompt in inbox")
	}
}
func TestWorktrees(t *testing.T) {
	s := testSettings(t, nil)
	repo := filepath.Join(filepath.Dir(s.file), "repo")
	must(t, os.Mkdir(repo, 0750))
	for _, args := range [][]string{{"init"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "Initial"}} {
		command := exec.Command("git", args...)
		command.Dir = repo
		if b, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	ctx := context.Background()
	a, branch, _, err := prepareWorktree(ctx, s, "night", "a", overrides{Repo: repo})
	must(t, err)
	b, other, _, err := prepareWorktree(ctx, s, "night", "b", overrides{Repo: repo})
	must(t, err)
	again, _, _, err := prepareWorktree(ctx, s, "night", "a", overrides{Repo: repo})
	must(t, err)
	current, err := git(ctx, s, a, "branch", "--show-current")
	must(t, err)
	if a != again || a == b || branch == other || current != branch {
		t.Fatalf("worktrees: %s %s %s %s", a, b, branch, current)
	}
}
func TestHTTPWorkflow(t *testing.T) {
	s := testSettings(t, func(c config) {
		c["server"]["base_path"] = "/night"
		c["server"]["username"] = "user"
		c["server"]["password"] = "secret"
	})
	e := engineFor(t, s)
	defer e.close()
	handler := e.handler()
	request := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.SetBasicAuth("user", "secret")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	styles, err := fs.Glob(assets, "web/dist/assets/index-*.css")
	must(t, err)
	scripts, err := fs.Glob(assets, "web/dist/assets/index-*.js")
	must(t, err)
	if len(styles) != 1 || len(scripts) != 1 {
		t.Fatalf("UI entry assets: styles %v, scripts %v", styles, scripts)
	}
	for _, test := range []struct {
		path string
		auth bool
		code int
	}{
		{"/healthz", false, 200}, {"/night/", false, 401}, {"/night/", true, 200},
		{"/night/" + strings.TrimPrefix(styles[0], "web/dist/"), true, 200},
		{"/night/" + strings.TrimPrefix(scripts[0], "web/dist/"), true, 200},
		{"/night/favicon.svg", false, 200}, {"/night/app.js", true, 404}, {"/outside", true, 404},
	} {
		if response := request("GET", test.path, "", test.auth); response.Code != test.code {
			t.Fatalf("%s returned %d", test.path, response.Code)
		}
	}
	for _, name := range []string{"1a-first.md", "2a-second.md"} {
		response := request("PUT", "/night/api/prompts/"+name, fmt.Sprintf(`{"content":"Work %s"}`, name), true)
		if response.Code != 200 {
			t.Fatal(response.Body.String())
		}
	}
	response := request("POST", "/night/api/prompts/reorder", `{"first":"1a-first.md","second":"2a-second.md"}`, true)
	if response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	response = request("GET", "/night/api/prompts/1a-second.md", "", true)
	if !strings.Contains(response.Body.String(), "Work 2a-second.md") {
		t.Fatal("wrong reordered content")
	}
	response = request("PUT", "/night/api/settings", `{"server":{"port":9099,"password":"••••••••"}}`, true)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"restart_required":true`) {
		t.Fatal(response.Body.String())
	}
	response = request("PUT", "/night/api/settings", `{"budget":{"max_retries":4}}`, true)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"port":9099`) {
		t.Fatal("pending port lost on subsequent save")
	}
	response = request("POST", "/night/api/runs", "{}", true)
	if response.Code != 201 {
		t.Fatal(response.Body.String())
	}
	var r run
	must(t, json.Unmarshal(response.Body.Bytes(), &r))
	finish(t, e, r.ID, func(r *run) bool { return !r.Finished.IsZero() && r.Steps[0].Report == "ready" })
	response = request("GET", "/night/responses/"+r.ID+"/1a-second.html", "", true)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "Worked through the night") {
		t.Fatal("report was not served")
	}
	response = request("GET", "/night/results/"+r.ID+"/1a-second.md", "", true)
	if response.Code != 200 || !strings.Contains(response.Header().Get("Content-Type"), "text/plain") {
		t.Fatal("raw output served with wrong content type")
	}
}

type streamRecorder struct {
	*httptest.ResponseRecorder
	messages chan string
}

func (r streamRecorder) Flush() { r.messages <- r.Body.String() }
func TestLiveLogSSE(t *testing.T) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-live.md": "[SLEEP:600ms] Stream output while running"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	r := streamRecorder{httptest.NewRecorder(), make(chan string, 40)}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req := httptest.NewRequest("GET", "/api/log/"+id+"/1a-live.md/stream", nil).WithContext(ctx)
	done := make(chan struct{})
	handler := e.handler()
	go func() { defer close(done); handler.ServeHTTP(r, req) }()
	observed := false
	for !observed {
		select {
		case data := <-r.messages:
			observed = strings.Contains(data, "Fake Claude started")
		case <-ctx.Done():
			t.Fatal("no live log")
		}
	}
	cancel()
	<-done
	if r.Header().Get("Content-Type") != "text/event-stream" || !strings.Contains(r.Body.String(), "id: ") {
		t.Fatal("invalid SSE stream")
	}
}
func TestLocalAssetsAndRegex(t *testing.T) {
	external := regexp.MustCompile(`(?:src|href)\s*=\s*["']https?://|@import\s+["']?https?://|url\(["']?https?://`)
	must(t, fs.WalkDir(assets, "web/dist", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		switch path.Ext(name) {
		case ".css", ".html", ".js":
			b, err := assets.ReadFile(name)
			if err != nil {
				return err
			}
			if external.Match(b) {
				t.Errorf("external asset reference in %s", name)
			}
		}
		return nil
	}))
	b, err := os.ReadFile("templates/report.html")
	must(t, err)
	if external.Match(b) {
		t.Fatal("external asset reference in templates/report.html")
	}
	response := httptest.NewRecorder()
	respond(response, map[string]string{"message": "test"})
	b, err = io.ReadAll(response.Result().Body)
	must(t, err)
	if !strings.Contains(string(b), "test") {
		t.Fatal("missing JSON")
	}
}

func TestFavicon(t *testing.T) {
	t.Run("link in HTML", func(t *testing.T) {
		b, err := os.ReadFile("web/index.html")
		must(t, err)
		if !strings.Contains(string(b), `<link rel="icon" href="favicon.svg" type="image/svg+xml">`) {
			t.Fatal("missing favicon link in index.html")
		}
	})
	t.Run("served without password", func(t *testing.T) {
		s := testSettings(t, func(c config) {
			c["server"]["username"] = "user"
			c["server"]["password"] = "secret"
		})
		e := engineFor(t, s)
		defer e.close()
		handler := e.handler()
		for _, path := range []string{"/favicon.svg", "/favicon.ico"} {
			req := httptest.NewRequest("GET", path, nil)
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			if resp.Code != 200 {
				t.Fatalf("%s returned %d", path, resp.Code)
			}
			if ct := resp.Header().Get("Content-Type"); ct != "image/svg+xml" {
				t.Fatalf("%s Content-Type = %q", path, ct)
			}
		}
	})
	t.Run("served under base path without password", func(t *testing.T) {
		s := testSettings(t, func(c config) {
			c["server"]["base_path"] = "/night"
			c["server"]["username"] = "user"
			c["server"]["password"] = "secret"
		})
		e := engineFor(t, s)
		defer e.close()
		handler := e.handler()
		for _, path := range []string{"/night/favicon.svg", "/night/favicon.ico"} {
			req := httptest.NewRequest("GET", path, nil)
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			if resp.Code != 200 {
				t.Fatalf("%s returned %d", path, resp.Code)
			}
			if ct := resp.Header().Get("Content-Type"); ct != "image/svg+xml" {
				t.Fatalf("%s Content-Type = %q", path, ct)
			}
		}
	})
	t.Run("served with auth", func(t *testing.T) {
		s := testSettings(t, func(c config) {
			c["server"]["username"] = "user"
			c["server"]["password"] = "secret"
		})
		e := engineFor(t, s)
		defer e.close()
		handler := e.handler()
		for _, path := range []string{"/favicon.svg", "/favicon.ico"} {
			req := httptest.NewRequest("GET", path, nil)
			req.SetBasicAuth("user", "secret")
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			if resp.Code != 200 {
				t.Fatalf("%s returned %d", path, resp.Code)
			}
		}
	})
}
