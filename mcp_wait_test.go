package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// nightWait calls night_wait and decodes its result, which must be no error.
func nightWait(t *testing.T, e *engine, token string, args map[string]any) map[string]any {
	t.Helper()
	text, failed := callTool(t, e, token, "night_wait", args)
	if failed {
		t.Fatalf("night_wait %v: %s", args, text)
	}
	return decodedObject(t, text)
}

// quickHeartbeat lets streams show in milliseconds that they are alive.
func quickHeartbeat(t *testing.T) {
	t.Helper()
	was := mcpHeartbeat
	mcpHeartbeat = 40 * time.Millisecond
	t.Cleanup(func() { mcpHeartbeat = was })
}

// openRun adds a run with one running step and one queued behind it.
func openRun(t *testing.T, e *engine, id string) *run {
	t.Helper()
	r := &run{ID: id, Started: time.Now(), Trigger: "manual", Paused: true, Steps: []*step{
		{Name: "1a-plan.md", Chain: "1", Slug: "plan", Status: "running", Attempts: 1, Started: time.Now()},
		{Name: "1b-build.md", Chain: "1", Slug: "build", Status: "queued", After: []string{"1a-plan.md"}},
	}}
	e.mu.Lock()
	e.runs = append([]*run{r}, e.runs...)
	e.mu.Unlock()
	return r
}

// endStep ends a step as the engine does: the state and its record under e.mu.
func endStep(e *engine, r *run, name, state, event string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := r.getStep(name)
	p.Status, p.Finished = state, time.Now()
	events.feed.take(feedRecord(event, r.ID, name, nil))
}

func TestWaitReturnsWhatAlreadyHappened(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	openRun(t, e, "r2")
	tests := []struct {
		args map[string]any
		want string // of "now", or "" when the time is up
	}{
		{map[string]any{"run": "r1"}, "state:finished"},
		{map[string]any{"run": "r1", "step": "1a-plan"}, "state:done"},
		{map[string]any{"run": "r1", "step": "1b-build", "events": []string{"step_done"}}, "why:exit status 1"},
		{map[string]any{"run": "r1", "step": "1a-plan", "events": []string{"report_ready"}}, "report:ready"},
		{map[string]any{"run": "r1", "step": "1b-build", "events": []string{"report_ready"}}, ""},
		{map[string]any{"run": "r1", "events": []string{"report_ready"}}, ""},
		{map[string]any{"run": "r1", "step": "1b-build", "events": []string{"step_done", "report_ready"}}, ""},
		{map[string]any{"run": "r1", "step": "1b-build", "events": []string{"step_failed", "report_ready"}}, "why:exit status 1"},
		{map[string]any{"run": "r1", "events": []string{"run_finished", "report_ready"}}, "state:finished"},
		{map[string]any{"run": "latest", "events": []string{"run_started"}}, "run:r2"},
		{map[string]any{"run": "r2"}, ""},
		{map[string]any{"run": "r2", "step": "1a-plan"}, ""},
		{map[string]any{}, ""},
	}
	for _, test := range tests {
		test.args["seconds"] = 0
		got := nightWait(t, e, read, test.args)
		if test.want == "" && (got["timed_out"] != true || got["now"] != nil || !strings.Contains(fmt.Sprint(got["active"]), "run:r2")) || !strings.Contains(fmt.Sprint(got["now"]), test.want) {
			t.Errorf("%v gave %v, want now %q", test.args, got, test.want)
		}
		if got["cursor"] == "" || got["cursor"] == nil {
			t.Errorf("%v gave no cursor", test.args)
		}
	}
}

func TestWaitWakesUp(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	r := openRun(t, e, "wake")
	type result struct{ got map[string]any }
	done := make(chan result, 1)
	before := events.feed.cursor()
	go func() {
		text, _ := callTool(t, e, read, "night_wait", map[string]any{"run": "wake", "events": []string{"step_finished"}, "seconds": 30})
		done <- result{decodedObject(t, text)}
	}()
	time.Sleep(20 * time.Millisecond) // either order is right; this one is the usual
	endStep(e, r, "1a-plan.md", "done", "step.done")
	select {
	case r := <-done:
		if got := fmt.Sprint(r.got["events"]); !strings.Contains(got, "step:1a-plan.md") || !strings.Contains(got, "status:done") {
			t.Fatalf("result: %v", r.got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("not woken")
	}
	// Going on from a cursor gives what came after it, also long after.
	again := nightWait(t, e, read, map[string]any{"run": "wake", "cursor": before, "seconds": 0})
	if len(again["events"].([]any)) != 1 {
		t.Errorf("from the cursor before: %v", again)
	}
	if later := nightWait(t, e, read, map[string]any{"run": "wake", "cursor": again["cursor"], "seconds": 0}); later["timed_out"] != true {
		t.Errorf("from the cursor after: %v", later)
	}
}

// A step that ends otherwise than waited for ends the wait too, or it would
// last until its time is up.
func TestWaitForTheOtherEnd(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	r := openRun(t, e, "other")
	done := make(chan string, 1)
	go func() {
		text, _ := callTool(t, e, read, "night_wait", map[string]any{"run": "other", "step": "1a-plan", "events": []string{"step_done"}, "seconds": 30})
		done <- text
	}()
	time.Sleep(20 * time.Millisecond)
	endStep(e, r, "1a-plan.md", "failed", "step.failed")
	select {
	case text := <-done:
		if !strings.Contains(text, `"now":`) || !strings.Contains(text, `"state":"failed"`) {
			t.Fatal(text)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting")
	}
}

func TestWaitRefuses(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	for want, args := range map[string]map[string]any{
		"step needs run":          {"step": "1a-plan"},
		"not_found":               {"run": "nowhere"},
		"bad_cursor":              {"cursor": "yesterday"},
		"events[0] must be one":   {"events": []string{"step.done"}},
		"seconds must be from 0":  {"seconds": -1},
		"no argument timeout":     {"timeout": 5},
		"status must be one of":   {"status": "ready"},
		"events must be a list":   {"events": "step_done"},
		"may have at most 8 item": {"events": []string{"step_done", "step_done", "step_done", "step_done", "step_done", "step_done", "step_done", "step_done", "step_done"}},
	} {
		if text, failed := callTool(t, e, read, "night_wait", args); !failed || !strings.Contains(text, want) {
			t.Errorf("%v: %s lacks %q", args, text, want)
		}
	}
}

func TestWaitAfterARestart(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	got := nightWait(t, e, read, map[string]any{"run": "r1", "cursor": newEventFeed().cursor(), "seconds": 0})
	if got["gap"] != true || got["note"] == "" || !strings.Contains(fmt.Sprint(got["now"]), "state:finished") {
		t.Errorf("result: %v", got)
	}
}

// Only a client that asked for progress may wait longer than the default, and
// it is told every so often that the wait goes on.
func TestWaitShowsProgress(t *testing.T) {
	quickHeartbeat(t)
	e, read, _ := mcpTestEngine(t, nil)
	r := openRun(t, e, "long")
	server := httptest.NewServer(e.handler())
	defer server.Close()
	params := map[string]any{"name": "night_wait", "arguments": map[string]any{"run": "long", "step": "1a-plan", "seconds": 3600}, "_meta": map[string]any{"progressToken": "tok"}}
	messages, stop := openMCP(t, server, read, "tools/call", params)
	defer stop()
	last := 0.0
	for range 3 {
		note := nextMCP(t, messages)
		p, _ := note["params"].(map[string]any)
		if note["method"] != "notifications/progress" || p["progressToken"] != "tok" || p["progress"].(float64) <= last || !strings.Contains(p["message"].(string), "1 running") {
			t.Fatalf("message: %v", note)
		}
		last = p["progress"].(float64)
	}
	endStep(e, r, "1a-plan.md", "done", "step.done")
	for {
		message := nextMCP(t, messages)
		if message["method"] == "notifications/progress" {
			continue
		}
		if text := fmt.Sprint(message["result"]); !strings.Contains(text, "1a-plan.md") || message["id"] != float64(7) {
			t.Fatalf("result: %v", message)
		}
		break
	}
}

// A wait ends when its token is taken back.
func TestWaitEndsWithTheToken(t *testing.T) {
	quickHeartbeat(t)
	e, read, _ := mcpTestEngine(t, nil)
	openRun(t, e, "revoked")
	server := httptest.NewServer(e.handler())
	defer server.Close()
	params := map[string]any{"name": "night_wait", "arguments": map[string]any{"seconds": 3600}, "_meta": map[string]any{"progressToken": 1}}
	messages, stop := openMCP(t, server, read, "tools/call", params)
	defer stop()
	nextMCP(t, messages)
	swapSettings(t, e, func(c config) { c["mcp"]["read_token_sha256"] = "" })
	for {
		message := nextMCP(t, messages)
		if message["method"] != nil {
			continue
		}
		if text := fmt.Sprint(message["result"]); !strings.Contains(text, "revoked") {
			t.Fatalf("result: %v", message)
		}
		break
	}
	if got := send(e, "POST", "/mcp", oldBody("ping", ""), bearer(read)).Code; got != 401 {
		t.Errorf("the old token: %d", got)
	}
}

// swapSettings puts other settings in use, without the file.
func swapSettings(t *testing.T, e *engine, change func(config)) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	copied := *e.s
	copied.values = cloneConfig(e.s.values)
	change(copied.values)
	must(t, copied.prepareModels())
	must(t, copied.validateModels())
	e.s = &copied
}

// A token that was taken back while the body of its request was on the way, or
// while its call was at work, gets nothing any more.
func TestTokenTakenBackInTheMiddle(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	plan := planned(t, e, write, map[string]any{"action": "add", "name": "late.md", "content": "text"})
	params := map[string]any{"name": "night_confirm", "arguments": map[string]any{"plan": plan["plan"]}}
	body, sending := io.Pipe()
	answer := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		request := httptest.NewRequest("POST", "/mcp", body)
		modernHeaders(request, write, "tools/call", params)
		e.handler().ServeHTTP(answer, request)
	}()
	text := modernBody("tools/call", params)
	_, err := io.WriteString(sending, text[:10]) // It returns when the service reads, so the token was let in.
	must(t, err)
	swapSettings(t, e, func(c config) { c["mcp"]["write_token_sha256"] = "" })
	_, err = io.WriteString(sending, text[10:])
	must(t, err)
	must(t, sending.Close())
	<-done
	if answer.Code != http.StatusUnauthorized || queueNames(e) != "" {
		t.Errorf("answer %d %s, queue %q", answer.Code, answer.Body, queueNames(e))
	}
}

// The progress line says the time as the pages and the report do.
func TestWaitMessageSaysTheTimeAsThePagesDo(t *testing.T) {
	e, _, _ := mcpTestEngine(t, nil)
	if got, want := e.waitMessage(84*time.Second), "Waiting for 1 m 24 s. No run is active."; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}
