package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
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
func TestChunkingAndReportSchema(t *testing.T) {
	source := "Blue sky.\n\nAn evening over ירושלים.\n\nAnother section with enough words."
	chunks, err := chunk(source, 24, func(value string) int { return len(value) })
	must(t, err)
	if strings.Join(chunks, "") != source || len(chunks) < 2 {
		t.Fatal("chunking lost text")
	}
	for _, part := range chunks {
		if len(part) > 24 {
			t.Fatalf("chunk is too large: %q", part)
		}
	}
	if _, err = parseSummary(testSummary); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{}`, `null`, `{"title":null}`, testSummary + ` {}`, strings.Replace(testSummary, `"why":"Verified behavior"`, `"why":3`, 1)} {
		if _, err = parseSummary(bad); err == nil {
			t.Fatalf("invalid JSON accepted: %s", bad)
		}
	}
	s := testSettings(t, nil)
	model := fakeModel(s, true)
	result, err := model.summarize(context.Background(), strings.Repeat("A report example with enough characters to split.\n\n", 300))
	must(t, err)
	if model.calls < 4 || result.Title != "Step summary" || result.TLDR == "" {
		t.Fatalf("fallback or long-input mapping failed: %+v (%d calls)", result, model.calls)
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
func TestCrashRecovery(t *testing.T) {
	if file := os.Getenv("NIGHTAGENT_CRASH_TEST_CONFIG"); file != "" {
		s, err := loadSettings(file)
		must(t, err)
		e := engineFor(t, s)
		defer e.close()
		startTest(t, e)
		time.Sleep(20 * time.Second)
		return
	}
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-recover.md": "---\nskip_report: true\n---\n[SLEEP:2s] Resume after recovery"})
	config, err := yaml.Marshal(s.stored)
	must(t, err)
	must(t, atomic(s.file, config, 0600))
	executable, err := os.Executable()
	must(t, err)
	child := exec.Command(executable, "-test.run=^TestCrashRecovery$")
	child.Env = append(os.Environ(), "NIGHTAGENT_CRASH_TEST_CONFIG="+s.file)
	must(t, child.Start())
	collected := false
	defer func() {
		if !collected {
			child.Process.Kill()
			child.Wait()
		}
	}()
	var persisted run
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := filepath.Glob(filepath.Join(s.folder("results"), "*", ".state", "run.json"))
		if len(entries) == 1 {
			b, _ := os.ReadFile(entries[0])
			if json.Unmarshal(b, &persisted) == nil && len(persisted.Steps) == 1 && persisted.Steps[0].Status == "running" && persisted.Steps[0].Session != "" {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(persisted.Steps) != 1 || persisted.Steps[0].Session == "" {
		t.Fatal("child did not persist an active session")
	}
	must(t, child.Process.Kill())
	if err = child.Wait(); err == nil {
		t.Fatal("child did not crash")
	}
	collected = true
	e := engineFor(t, s)
	defer e.close()
	r := finish(t, e, persisted.ID, func(r *run) bool { return !r.Finished.IsZero() })
	p := r.Steps[0]
	if p.Status != "done" || p.Attempts != 2 || p.Session != persisted.Steps[0].Session {
		t.Fatalf("recovery did not resume: %+v", p)
	}
}

func TestProcessTimeout(t *testing.T) {
	s := testSettings(t, nil)
	args, err := commandArgs(s, prompt{Body: "[HANG]"}, "")
	must(t, err)
	// macOS takes a moment to check a program that was just built.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := execute(ctx, args, s.path("."), os.Environ(), func(string) {}, func(string) {})
	if !errors.Is(result.err, context.DeadlineExceeded) || result.session == "" {
		t.Fatalf("expected an interrupted session, got %+v", result)
	}
}

func TestStopAfterAndRetry(t *testing.T) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-working.md": "---\nskip_report: true\n---\n[SLEEP:350ms] First", "2a-after.md": "---\nskip_report: true\n---\nSecond"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Status == "running" })
	e.mu.Lock()
	r := e.getRun(id)
	r.Stop = time.Now().Add(-time.Second)
	e.mu.Unlock()
	result := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	if result.Steps[0].Status != "done" || result.Steps[1].Status != "not_started" {
		t.Fatalf("stop time applied incorrectly: %+v", result)
	}
	e.mu.Lock()
	err := e.control(r, r.Steps[1], "retry")
	e.mu.Unlock()
	must(t, err)
	result = finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	if result.Steps[1].Status != "done" {
		t.Fatal("stopped step did not requeue")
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
	for _, test := range []struct {
		path string
		auth bool
		code int
	}{
		{"/healthz", false, 200}, {"/night/", false, 401}, {"/night/", true, 200},
		{"/night/style.css", true, 200}, {"/night/fonts/inter.woff2", true, 200},
		{"/night/app.js", true, 200}, {"/night/settings-help.js", true, 200}, {"/outside", true, 404},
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
	for _, path := range []string{"web/index.html", "web/style.css", "web/app.js", "web/settings-help.js", "templates/report.html"} {
		b, err := os.ReadFile(path)
		must(t, err)
		if regexp.MustCompile(`(?:src|href)\s*=\s*["']https?://|@import|url\(["']?https?://`).Match(b) {
			t.Fatalf("external asset reference in %s", path)
		}
	}
	response := httptest.NewRecorder()
	respond(response, map[string]string{"message": "test"})
	b, err := io.ReadAll(response.Result().Body)
	must(t, err)
	if !strings.Contains(string(b), "test") {
		t.Fatal("missing JSON")
	}
}

func TestReportInputAndPullRequests(t *testing.T) {
	source := "Health endpoint verified.\n\n```diff\n+ internal patch\n```\n\nStaging approval pending."
	clean := reportText(source)
	if strings.Contains(clean, "internal patch") || !strings.Contains(clean, "Staging approval pending") {
		t.Fatalf("report filter changed the wrong content: %q", clean)
	}
	pr := "https://github.com/example/nightagent/pull/42"
	got := pullRequests(strings.Join([]string{pr, pr, "https://github.com.example/example/nightagent/pull/88", "https://github.com/example/nightagent/issues/99"}, "\n"))
	if len(got) != 1 || got[0] != pr {
		t.Fatalf("unexpected pull request links: %v", got)
	}
	s := testSettings(t, nil)
	model := fakeModel(s, false)
	result, err := model.summarize(context.Background(), clean)
	must(t, err)
	if model.calls != 1 || result.Title != "Worked through the night" {
		t.Fatalf("short report should go directly to final JSON: %d calls, %+v", model.calls, result)
	}
}

func TestStopAfterClosesRetryWindow(t *testing.T) {
	s := testSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["budget"]["retry_minutes"] = 1.0
		c["budget"]["max_retries"] = 1
		c["budget"]["backoff"] = "1m"
	})
	prompts(t, s, map[string]string{
		"1a-budget.md": "[BUDGET:1] Wait for quota",
		"1b-failed.md": "[FAIL] Retry after failure",
	})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool {
		return r.Steps[0].Status == "waiting_for_budget" && r.Steps[1].Status == "retrying"
	})
	e.mu.Lock()
	r := e.getRun(id)
	r.Stop = time.Now().Add(-time.Second)
	e.mu.Unlock()
	result := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	for _, p := range result.Steps {
		if p.Attempts != 1 || p.Status != "failed" || !strings.Contains(p.Events[len(p.Events)-1].Note, "Execution window closed") {
			t.Fatalf("retry escaped the execution window: %+v", p)
		}
	}
}

// TestModelError keeps the status and the words of the model server in the
// error, for reports, the connection test and the chat alike.
func TestModelError(t *testing.T) {
	long := strings.Repeat("too long ", 100)
	prefix := "model endpoint /v1/chat/completions returned HTTP 400"
	for _, c := range []struct{ name, kind, body, want string }{
		{"message", "application/json", `{"object":"error","message":"KV cache full","type":"BadRequestError","code":400}`, prefix + ": KV cache full"},
		{"error", "application/json", `{"error":{"message":"Invalid API key","code":400}}`, prefix + ": Invalid API key"},
		{"detail", "application/json", `{"detail":"Not Found"}`, prefix + ": Not Found"},
		{"html", "text/html", "<html><head><title>400 Bad Request</title></head>\n<body><h1>400 Bad Request</h1><hr>nginx &amp; more</body></html>", prefix + ": 400 Bad Request 400 Bad Request nginx & more"},
		{"nothing", "", "", prefix},
		{"long", "application/json", `{"message":"` + long + `"}`, prefix + ": too long too long"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.kind != "" {
				w.Header().Set("Content-Type", c.kind)
			}
			w.WriteHeader(400)
			io.WriteString(w, c.body)
		}))
		s := testSettings(t, func(settings config) { settings["report"]["url"] = server.URL })
		_, err := newReportModel(s).send(context.Background(), modelCall{purpose: "test", input: map[string]any{"model": "test-model"}})
		_, tested := testModel(context.Background(), s)
		server.Close()
		var failure *modelError
		if !errors.As(err, &failure) || failure.Status != 400 {
			t.Fatalf("%s: %v", c.name, err)
		}
		if text := err.Error(); !strings.HasPrefix(text, c.want) || c.name != "long" && text != c.want || utf8.RuneCountInString(text) > 300 {
			t.Errorf("%s: %q", c.name, text)
		}
		if tested == nil || tested.Error() != err.Error() {
			t.Errorf("%s: the connection test said %v", c.name, tested)
		}
	}
}

// serve takes the lock and opens the log before it listens. When its context
// ends it stops the web server, then the engine, and gives the lock back.
func TestServeStops(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	lockPath := filepath.Join(s.folder("results"), ".nightagent.lock")
	free := func() bool {
		lock, err := lockFile(lockPath)
		if err == nil {
			lock.Close()
		}
		return err == nil
	}
	addresses := make(chan string, 1)
	listen := func(network, address string) (net.Listener, error) {
		if free() {
			t.Error("serve listens before it holds the lock")
		}
		listener, err := net.Listen(network, "127.0.0.1:0")
		if err == nil {
			addresses <- listener.Addr().String()
		}
		return listener, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, s, listen) }()
	address := <-addresses
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if response, err := http.Get("http://" + address + "/healthz"); err == nil {
			response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the service did not answer")
		}
	}
	cancel()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not end")
	}
	if !free() {
		t.Error("the lock was not given back")
	}
	if stopped := got.named("service.stopped"); len(stopped) != 1 || stopped[0].Data["mode"] != "serve" || stopped[0].Data["reason"] != "signal" {
		t.Errorf("stopped: %+v", stopped)
	}
	// A port that cannot be had ends the start, and the lock is free again.
	refused := errors.New("address already in use")
	if err := serve(context.Background(), s, func(string, string) (net.Listener, error) { return nil, refused }); !errors.Is(err, refused) {
		t.Fatalf("serve gave %v", err)
	}
	if failed := got.named("service.failed"); len(failed) != 1 || failed[0].Data["phase"] != "start" || !free() || len(got.named("service.stopped")) != 1 {
		t.Errorf("failed: %+v", failed)
	}
	// So does a share that cannot be used, before any port is asked for.
	must(t, os.RemoveAll(s.folder("archive")))
	write(t, s.folder("archive"), "a file in place of the archive")
	if err := serve(context.Background(), s, func(string, string) (net.Listener, error) { t.Error("listened without a share"); return nil, refused }); err == nil {
		t.Fatal("serve started without a share")
	}
}

// run-now starts the inbox, waits for its run and stops.
func TestRunNowFinishes(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	output := captureOutput(t, func() { must(t, runNow(context.Background(), s)) })
	if !strings.Contains(output, "Started ") || !strings.Contains(output, "Finished ") {
		t.Fatalf("output: %q", output)
	}
	if stopped := got.named("service.stopped"); len(stopped) != 1 || stopped[0].Data["mode"] != "run-now" || stopped[0].Data["reason"] != "finished" {
		t.Errorf("stopped: %+v", stopped)
	}
	if err := runNow(context.Background(), s); err == nil || !strings.Contains(err.Error(), "no runnable prompts") {
		t.Fatalf("an empty inbox gave %v", err)
	}
	lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
	must(t, err)
	lock.Close()
	// A signal stops the run and the process, and the step runs again at the next start.
	prompts(t, s, map[string]string{"1a-sleep.md": "[SLEEP:5s] Work slowly"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(500*time.Millisecond, cancel)
	output = captureOutput(t, func() {
		if err := runNow(ctx, s); !errors.Is(err, context.Canceled) {
			t.Errorf("a signal gave %v", err)
		}
	})
	if stopped := got.named("service.stopped"); len(stopped) != 3 || stopped[2].Data["reason"] != "signal" || strings.Contains(output, "Finished") {
		t.Errorf("stopped: %+v, output %q", stopped, output)
	}
	// A share that cannot be used ends it before the lock.
	broken := testSettings(t, nil)
	must(t, os.RemoveAll(broken.folder("inbox")))
	write(t, broken.folder("inbox"), "a file in place of the inbox")
	if err := runNow(context.Background(), broken); err == nil {
		t.Fatal("a broken share was accepted")
	}
}

// run-now hands its start to the service that owns the share.
func TestRunNowAsksService(t *testing.T) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" })
	e := engineFor(t, s)
	defer e.close()
	server := httptest.NewServer(e.handler())
	defer server.Close()
	_, text, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	must(t, err)
	port, err := strconv.Atoi(text)
	must(t, err)
	e.mu.Lock()
	s.values["server"]["bind"], s.values["server"]["port"] = "0.0.0.0", port
	e.mu.Unlock()
	if err := runNow(context.Background(), s); err == nil || !strings.Contains(err.Error(), "server rejected run request: 409") {
		t.Fatalf("an empty inbox gave %v", err)
	}
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	if output := captureOutput(t, func() { must(t, runNow(context.Background(), s)) }); !strings.Contains(output, "Run queued in the NightAgent service") {
		t.Fatalf("output: %q", output)
	}
}

// newEngine takes the lock, opens the log and recovers the runs, in this order.
// A run.json that cannot be read ends it in service.failed, and the lock is free.
func TestEngineRecoveryFails(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, nil)
	state := filepath.Join(s.folder("results"), "2026-12-18_1700", ".state")
	must(t, os.MkdirAll(state, 0750))
	write(t, filepath.Join(state, "run.json"), "{")
	if _, err := newEngine(s); err == nil {
		t.Fatal("a damaged run.json was accepted")
	}
	if failed := got.named("service.failed"); len(failed) != 1 || failed[0].Data["phase"] != "start" {
		t.Errorf("failed: %+v", failed)
	}
	lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
	must(t, err)
	lock.Close()
}

// TestModelCall: send passes the reasoning effort in both forms, streams an
// answer part by part, and closes the connection when its caller gives up.
func TestModelCall(t *testing.T) {
	t.Run("reasoning_effort", func(t *testing.T) {
		var body map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewDecoder(r.Body).Decode(&body)
			respond(w, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "NIGHTAGENT_OK"}}}})
		}))
		defer server.Close()
		s := testSettings(t, func(c config) {
			c["report"]["url"] = server.URL
			c["report"]["reasoning_effort"] = "high"
		})
		_, err := newReportModel(s).ask(context.Background(), "test", "Reply")
		must(t, err)
		if fmt.Sprint(body["reasoning"]) != "map[effort:high]" || body["reasoning_effort"] != "high" {
			t.Fatalf("body: %v", body)
		}
	})
	t.Run("streamed", func(t *testing.T) {
		received := make(chan string, 4)
		var body map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
			w.(http.Flusher).Flush()
			if part := <-received; part != "Hel" { // the first part arrived before the second was sent
				t.Errorf("first part: %q", part)
			}
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"},\"finish_reason\":\"stop\"}]}\n\n")
			io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n")
		}))
		defer server.Close()
		s := testSettings(t, func(c config) { c["report"]["url"] = server.URL })
		var parts []string
		reply, err := newReportModel(s).send(context.Background(), modelCall{purpose: "chat", input: map[string]any{"model": "test-model"}, onText: func(part string) {
			parts = append(parts, part)
			received <- part
		}})
		must(t, err)
		if strings.Join(parts, "|") != "Hel|lo" || reply.text != "Hello" || reply.finish != "stop" || reply.usage.PromptTokens != 5 || reply.usage.CompletionTokens != 2 || body["stream"] != true {
			t.Fatalf("parts %q, reply %+v, body %v", parts, reply, body)
		}
	})
	t.Run("the caller gives up", func(t *testing.T) {
		closed := make(chan time.Time, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			closed <- time.Now()
		}))
		defer server.Close()
		s := testSettings(t, func(c config) { c["report"]["url"] = server.URL })
		ctx, cancel := context.WithCancel(context.Background())
		var gaveUp time.Time
		_, err := newReportModel(s).send(ctx, modelCall{purpose: "chat", input: map[string]any{"model": "test-model"}, onText: func(string) {
			gaveUp = time.Now()
			cancel()
		}})
		if err == nil || time.Since(gaveUp) > time.Second {
			t.Fatalf("send went on: %v", err)
		}
		select {
		case at := <-closed:
			if at.Sub(gaveUp) > time.Second {
				t.Fatalf("the connection was closed after %s", at.Sub(gaveUp))
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the connection stayed open")
		}
	})
}
