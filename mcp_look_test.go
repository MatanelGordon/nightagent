package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lookAt calls night_look and decodes its result, which must be no error.
func lookAt(t *testing.T, e *engine, token string, args map[string]any) map[string]any {
	t.Helper()
	text, failed := callTool(t, e, token, "night_look", args)
	if failed {
		t.Fatalf("night_look %v: %s", args, text)
	}
	return decodedObject(t, text)
}

func decodedObject(t *testing.T, text string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return value
}

// lookSecret looks like a key, and is put together so that no scan takes it for one.
var lookSecret = "sk-ant-" + strings.Repeat("x1", 15)

// pastRun adds a finished run whose first step is done and whose second failed.
func pastRun(t *testing.T, e *engine, id string) {
	t.Helper()
	at := time.Date(2026, 1, 1, 22, 0, 0, 0, time.UTC)
	for _, folder := range []string{"results", "responses", "archive"} {
		must(t, os.MkdirAll(filepath.Join(e.s.folder(folder), id), 0755))
	}
	write(t, filepath.Join(e.s.folder("archive"), id, "1a-plan.md"), "# Plan the work\n\nList the parts.\n")
	write(t, filepath.Join(e.s.folder("archive"), id, "1b-build.md"), "# Build it\n")
	write(t, filepath.Join(e.s.folder("results"), id, "1a-plan.md"), "The answer.\nIt has two lines and a key "+lookSecret+".\n")
	write(t, filepath.Join(e.s.folder("responses"), id, "1a-plan.html"), `<html><head><style>p{}</style></head><body><main class="document"><section><h2>What happened</h2><div><h3>All parts &amp; more</h3><p>It went well.</p></div><ol><li><h3>First</h3><p>why</p></li></ol><div class="actions"><a href="x">Raw output</a></div></section></main></body></html>`)
	r := &run{ID: id, Started: at, Finished: at.Add(time.Hour), Trigger: "manual", Steps: []*step{
		{Name: "1a-plan.md", Chain: "1", Slug: "plan", Status: "done", Attempts: 1, Started: at, Finished: at.Add(time.Minute), Report: "ready"},
		{Name: "1b-build.md", Chain: "1", Slug: "build", Status: "failed", Attempts: 2, After: []string{"1a-plan.md"}, Started: at, Finished: at.Add(time.Hour), Report: "queued",
			Events: []event{{At: at, Status: "running"}, {At: at.Add(time.Hour), Status: "failed", Note: "exit status 1"}, {At: at.Add(time.Hour), Status: "report_error", Note: "the model is away"}}},
	}}
	e.mu.Lock()
	e.runs = append([]*run{r}, e.runs...)
	e.mu.Unlock()
}

func TestLookRuns(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "2026-12-24_2200")
	events.feed.take(feedRecord("step.failed", "2026-12-24_2200", "1b-build.md", fields{"last_lines": []string{"cannot find package"}}))

	status := lookAt(t, e, read, nil)
	if status["healthy"] != true || status["start"] != "nothing_scheduled" || status["cursor"] == "" || status["last"].(map[string]any)["run"] != "2026-12-24_2200" || status["active"] != nil {
		t.Errorf("status: %v", status)
	}
	runs := lookAt(t, e, read, map[string]any{"what": "runs", "limit": 1})
	if got := fmt.Sprint(runs["runs"]); !strings.Contains(got, "counts:map[done:1 failed:1]") || !strings.Contains(got, "state:finished") || strings.Contains(got, "1a-plan") {
		t.Errorf("runs: %v", runs)
	}
	run := lookAt(t, e, read, map[string]any{"what": "run", "run": "latest"})
	steps := run["steps"].([]any)
	if len(steps) != 2 || steps[1].(map[string]any)["why"] != "exit status 1" || steps[0].(map[string]any)["report"] != "ready" || run["cursor"] == nil {
		t.Errorf("run: %v", run)
	}
	step := lookAt(t, e, read, map[string]any{"what": "step", "run": "latest", "step": "1b-build"})
	if step["why"] != "exit status 1" || fmt.Sprint(step["last_lines"]) != "[cannot find package]" || fmt.Sprint(step["after"]) != "[1a-plan.md]" || step["run"] != "2026-12-24_2200" {
		t.Errorf("step: %v", step)
	}
}

func TestLookTexts(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	answer := lookAt(t, e, read, map[string]any{"what": "answer", "run": "r1", "step": "1a-plan.md"})
	if text := answer["text"].(string); !strings.HasPrefix(text, "The answer.\nIt has two lines") || strings.Contains(text, lookSecret) || answer["next_offset"] != nil {
		t.Errorf("answer: %v", answer)
	}
	first := lookAt(t, e, read, map[string]any{"what": "answer", "run": "r1", "step": "1a-plan.md", "max_chars": 5})
	rest := lookAt(t, e, read, map[string]any{"what": "answer", "run": "r1", "step": "1a-plan.md", "offset": first["next_offset"]})
	if first["text"].(string)+rest["text"].(string) != answer["text"] || first["text"] != "The a" {
		t.Errorf("pages: %v and %v", first, rest)
	}
	report := lookAt(t, e, read, map[string]any{"what": "report", "run": "r1", "step": "1a-plan"})
	if want := "## What happened\n\n## All parts & more\n\nIt went well.\n\n- First\n\nwhy"; report["text"] != want {
		t.Errorf("report:\n got %q\nwant %q", report["text"], want)
	}
	prompt := lookAt(t, e, read, map[string]any{"what": "prompt", "run": "r1", "step": "1a-plan"})
	if prompt["text"] != "# Plan the work\n\nList the parts.\n" || prompt["prompt"] != "1a-plan.md" {
		t.Errorf("prompt: %v", prompt)
	}
	history := lookAt(t, e, read, map[string]any{"what": "history", "status": "failed"})
	if got := fmt.Sprint(history["prompts"]); !strings.Contains(got, "title:Build it") || strings.Contains(got, "1a-plan") {
		t.Errorf("history: %v", history)
	}
}

func TestLookQueueAndSources(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	prompts(t, e.s, map[string]string{"1a-first.md": "# First\n\ndo it\n", "notes.md": "# Notes\n"})
	waiting := lookAt(t, e, read, map[string]any{"what": "waiting"})
	if got := fmt.Sprint(waiting); !strings.Contains(got, "file:1a-first.md") || !strings.Contains(got, "title:First") || waiting["source"] != "default" {
		t.Errorf("waiting: %v", waiting)
	}
	sources := lookAt(t, e, read, map[string]any{"what": "sources"})
	if got := fmt.Sprint(sources); !strings.Contains(got, "source:default") || !strings.Contains(got, "taken_by_name:true") {
		t.Errorf("sources: %v", sources)
	}
	if got := queueCall(t, e, "POST", "/api/queue", `{"name":"later.md","content":"# Later\n\ntext\n","new_chain":true}`); got.Code != 201 {
		t.Fatalf("queue: %d %s", got.Code, got.Body)
	}
	queue := lookAt(t, e, read, map[string]any{"what": "queue"})
	entries := queue["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["title"] != "Later" || !strings.Contains(fmt.Sprint(queue["also_taken"]), "default") {
		t.Fatalf("queue: %v", queue)
	}
	prompt := lookAt(t, e, read, map[string]any{"what": "prompt", "entry": entries[0].(map[string]any)["entry"]})
	if prompt["text"] != "# Later\n\ntext\n" {
		t.Errorf("queued prompt: %v", prompt)
	}
	prompt = lookAt(t, e, read, map[string]any{"what": "prompt", "source": "default", "file": "notes.md"})
	if prompt["text"] != "# Notes\n" {
		t.Errorf("waiting prompt: %v", prompt)
	}
}

func TestLookRefuses(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	tests := []struct {
		args map[string]any
		want []string
	}{
		{map[string]any{"what": "logs"}, []string{"bad_argument", "what must be one of status, runs"}},
		{map[string]any{"wat": "run"}, []string{"There is no argument wat"}},
		{map[string]any{"what": "run"}, []string{"run is missing", "latest"}},
		{map[string]any{"what": "run", "run": "r9"}, []string{"not_found", `no run \"r9\"`, "what=runs"}},
		{map[string]any{"what": "step", "run": "r1", "step": "2a-none"}, []string{"not_found", "1a-plan.md, 1b-build.md"}},
		{map[string]any{"what": "step", "run": "r1"}, []string{"step is missing", "1a-plan.md"}},
		{map[string]any{"what": "queue", "run": "r1"}, []string{"what=queue takes no run"}},
		{map[string]any{"what": "answer", "run": "r1", "step": "1b-build"}, []string{"no_answer", "state: failed"}},
		{map[string]any{"what": "report", "run": "r1", "step": "1b-build"}, []string{"no_report", "report: queued", "night_wait"}},
		{map[string]any{"what": "answer", "run": "../r1", "step": "1a-plan"}, []string{"not_found"}},
		{map[string]any{"what": "prompt", "run": "r1", "step": "1a-plan", "entry": "x"}, []string{"Say which prompt"}},
		{map[string]any{"what": "prompt", "file": "../secret.md"}, []string{"invalid_request"}},
		{map[string]any{"what": "waiting", "source": "nowhere"}, []string{"source"}},
		{map[string]any{"what": "runs", "limit": 51}, []string{"limit must be from 1 to 50"}},
		{map[string]any{"what": "runs", "limit": "ten"}, []string{"limit must be a whole number"}},
		{map[string]any{"what": "runs", "limit": 1.5}, []string{"limit must be a whole number"}},
		{map[string]any{"what": "runs", "cursor": "x"}, []string{"cursor"}},
	}
	for _, test := range tests {
		text, failed := callTool(t, e, read, "night_look", test.args)
		if !failed {
			t.Errorf("%v was accepted: %s", test.args, text)
		}
		for _, part := range test.want {
			if !strings.Contains(text, part) {
				t.Errorf("%v: %s lacks %q", test.args, text, part)
			}
		}
	}
	// null counts as left out.
	lookAt(t, e, read, map[string]any{"what": "status", "run": nil, "limit": nil})
}

func TestMCPUnknownTool(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	if status, answer := askMCP(t, e, read, "tools/call", map[string]any{"name": "night_dance"}); status != 400 || answer.Error.Code != mcpInvalidParams {
		t.Errorf("%d %+v", status, answer.Error)
	}
}

// A step that waits for its next attempt says why the last one ended.
func TestLookStepSaysWhyItWaits(t *testing.T) {
	made := func(status, note string, next time.Time) *step {
		return &step{Name: "1a-fix.md", Status: status, Attempts: 1, Next: next, Events: []event{{Status: "running"}, {Status: status, Note: note}}}
	}
	soon := time.Now().Add(time.Minute)
	for _, c := range []struct {
		step *step
		want string
	}{
		{made("retrying", "the harness reported: tests failed", soon), "the harness reported: tests failed"},
		{made("waiting_for_budget", "Provider limit reached", soon), "Provider limit reached"},
		{made("queued", "added", time.Time{}), ""},
		{made("done", "all well", time.Time{}), ""},
	} {
		if view := stepLookOf(c.step); view.Why != c.want {
			t.Errorf("a step that is %s says why %q, want %q", c.step.Status, view.Why, c.want)
		}
	}
}

// 1a-x.md.md and 1a-x.md can be in one run. A full name is taken as it is.
func TestLookedUpStepTakesTheExactName(t *testing.T) {
	e, _, _ := mcpTestEngine(t, nil)
	r := openRun(t, e, "r1")
	r.Steps[0].Name, r.Steps[1].Name = "1a-x.md.md", "1a-x.md"
	for name, want := range map[string]string{"1a-x.md": "1a-x.md", "1a-x": "1a-x.md", "1a-x.md.md": "1a-x.md.md"} {
		if _, p, err := e.lookedUpStep("r1", name); err != nil || p.Name != want {
			t.Errorf("%s found %+v, %v", name, p, err)
		}
	}
}

// Half of a JSON text is none, so a result that is too large says so.
func TestToolValueTooLarge(t *testing.T) {
	text := toolValue(map[string]any{"list": strings.Repeat("x", mcpResultChars)})
	if view := decodedObject(t, text); view["error"].(map[string]any)["code"] != "too_large" {
		t.Errorf("value: %.200s", text)
	}
}
