package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hookReceiver is an address that keeps what it is told.
type hookReceiver struct {
	*httptest.Server
	got chan map[string]any
}

func newHookReceiver(t *testing.T, status int) *hookReceiver {
	t.Helper()
	receiver := &hookReceiver{got: make(chan map[string]any, 64)}
	receiver.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("a POST that is no JSON: %v", err)
		}
		if status == http.StatusFound {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(status)
		receiver.got <- body
	}))
	t.Cleanup(receiver.Close)
	return receiver
}

func (r *hookReceiver) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case body := <-r.got:
		return body
	case <-time.After(10 * time.Second):
		t.Fatal("the hook was not called")
	}
	return nil
}

// hookEngine is a service with these hooks, whose worker runs.
func hookEngine(t *testing.T, commands bool, hooks ...hookConfig) *engine {
	t.Helper()
	e, _, _ := mcpTestEngine(t, func(c config) { c["mcp"]["hooks"], c["mcp"]["hook_commands"] = hooks, commands })
	cursor := events.feed.cursor()
	e.tasks.Go(func() { e.followHooks(cursor) }) // The end of the engine waits for it.
	return e
}

// hookScript is a command that writes what it was given to a file.
func hookScript(t *testing.T, more string) (script, out string) {
	t.Helper()
	folder := t.TempDir()
	script, out = filepath.Join(folder, "hook.sh"), filepath.Join(folder, "out")
	text := "#!/bin/sh\n{ for a in \"$@\"; do echo \"arg $a\"; done; env; echo \"body $(cat)\"; } > '" + out + ".part'\nmv '" + out + ".part' '" + out + "'\n" + more
	must(t, os.WriteFile(script, []byte(text), 0700))
	return script, out
}

func TestHookPostsAnEvent(t *testing.T) {
	receiver, other := newHookReceiver(t, http.StatusNoContent), newHookReceiver(t, http.StatusOK)
	got := captureEvents(t)
	hookEngine(t, false,
		hookConfig{ID: "all", Events: []string{"step_failed", "run_finished"}, URL: receiver.URL + "/secret-path"},
		hookConfig{ID: "one", Events: []string{"step_finished"}, Run: "hook-2", Step: "1b-build.md", URL: other.URL},
		hookConfig{ID: "off", Off: true, Events: []string{"run_finished"}, URL: other.URL})
	for _, r := range []record{
		feedRecord("step.done", "hook-1", "1a-plan.md", nil),
		feedRecord("step.failed", "hook-1", "1b-build.md", fields{"last_lines": []string{"private output"}}),
		feedRecord("step.done", "hook-2", "1b-build.md", nil),
		feedRecord("run.finished", "hook-1", "", fields{"done": 1, "failed": 1}),
	} {
		events.feed.take(r)
	}
	first := receiver.next(t)
	if first["event"] != "step_finished" || first["status"] != "failed" || first["run"] != "hook-1" || first["step"] != "1b-build.md" || first["hook"] != "all" || first["message"] != "Step 1b-build.md of run hook-1 ended: failed." || strings.Contains(fmt.Sprint(first), "private") {
		t.Errorf("first: %v", first)
	}
	if second := receiver.next(t); second["message"] != "Run hook-1 finished: 1 done, 1 failed." {
		t.Errorf("second: %v", second)
	}
	if only := other.next(t); only["run"] != "hook-2" || len(other.got) != 0 {
		t.Errorf("only: %v, and %d more", only, len(other.got))
	}
	waitForEvents(t, got, "hook.delivered", 3)
	records := got.named("hook.delivered")
	if records[0].Data["status"] != 204 || strings.Contains(fmt.Sprint(records), "secret-path") {
		t.Errorf("records: %+v", records)
	}
}

func waitForEvents(t *testing.T, got *capturedEvents, name string, count int) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); len(got.named(name)) < count; time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("%d records of %s, want %d", len(got.named(name)), name, count)
		}
	}
}

func TestHookRunsACommand(t *testing.T) {
	t.Setenv("NIGHTAGENT_SERVER_PASSWORD_FOR_TEST", "service-secret")
	script, out := hookScript(t, "")
	got := captureEvents(t)
	hookEngine(t, true, hookConfig{ID: "tell", Events: []string{"step_done"}, Command: []string{script, "send", "claude", "{message} Look at {run}/{step}; $(id) `id`"}})
	events.feed.take(feedRecord("step.done", "hook-3", "1a-plan.md", nil))
	waitForEvents(t, got, "hook.delivered", 1)
	raw, err := os.ReadFile(out)
	must(t, err)
	text := string(raw)
	for _, want := range []string{
		"arg send\narg claude\narg Step 1a-plan.md of run hook-3 ended: done. Look at hook-3/1a-plan.md; $(id) `id`\n",
		"NIGHTAGENT_EVENT=step_finished\n", "NIGHTAGENT_RUN=hook-3\n", "NIGHTAGENT_STEP=1a-plan.md\n", "NIGHTAGENT_STATUS=done\n", "NIGHTAGENT_MESSAGE=Step 1a", `"hook":"tell"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not in %s", want, text)
		}
	}
	if strings.Contains(text, "service-secret") {
		t.Error("the command got the variables of the service")
	}
}

func TestHookFailures(t *testing.T) {
	failing, _ := hookScript(t, "echo 'a word of the script'\nexit 3\n")
	slow := filepath.Join(t.TempDir(), "slow.sh")
	must(t, os.WriteFile(slow, []byte("#!/bin/sh\nsleep 30\n"), 0700))
	// Not the port of a server that was closed: the next server can be given that one.
	const nobody = "http://127.0.0.1:1"
	sample := feedEvent{At: time.Now(), Event: "step_finished", Run: "r1", Step: "-rf.md", Status: "done"}
	on := []string{"step_finished"}
	for _, test := range []struct {
		name  string
		hook  hookConfig
		off   bool
		kind  string
		words string
	}{
		{"exit status", hookConfig{Events: on, Command: []string{failing}}, false, "exit_status", "exit status 3"},
		{"no program", hookConfig{Events: on, Command: []string{"/no/such/program"}}, false, "not_started", "could not be started"},
		{"too slow", hookConfig{Events: on, Command: []string{slow}, Timeout: "1s"}, false, "timeout", "longer than 1s"},
		{"switched off", hookConfig{Events: on, Command: []string{failing}}, true, "commands_off", "mcp.hook_commands"},
		{"an option", hookConfig{Events: on, Command: []string{failing, "{step}"}}, false, "bad_argument", "begins with -"},
		{"nobody there", hookConfig{Events: on, URL: nobody + "/secret-path"}, false, "unreachable", "could not be reached"},
		{"refused", hookConfig{Events: on, URL: newHookReceiver(t, http.StatusForbidden).URL}, false, "http_status", "answered 403"},
		{"a redirect", hookConfig{Events: on, URL: newHookReceiver(t, http.StatusFound).URL}, false, "http_status", "answered 302"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := captureEvents(t)
			test.hook.ID = "broken"
			s := quietSettings(t, func(c config) { c["mcp"]["hook_commands"] = !test.off })
			runner := newHookRunner()
			outcome := runner.deliver(t.Context(), s, test.hook, sample, false)
			if outcome.OK || outcome.Kind != test.kind || !strings.Contains(outcome.Text, test.words) {
				t.Errorf("outcome: %+v", outcome)
			}
			if last := runner.lastOf("broken"); last == nil || last.Kind != test.kind {
				t.Errorf("last: %+v", last)
			}
			records := got.named("hook.failed")
			if len(records) != 1 || records[0].Data["kind"] != test.kind || strings.Contains(fmt.Sprint(records), "secret-path") || strings.Contains(fmt.Sprint(records), "a word") {
				t.Errorf("records: %+v", records)
			}
		})
	}
}

func TestHookLimit(t *testing.T) {
	got := captureEvents(t)
	runner, hook := newHookRunner(), hookConfig{ID: "busy", Events: []string{"step_finished"}, URL: "http://127.0.0.1"}
	free := 0
	for range hookEachMinute + 5 {
		if runner.room(hook, feedEvent{Event: "step_finished"}) {
			free++
		}
	}
	if records := got.named("hook.failed"); free != hookEachMinute || len(records) != 1 || records[0].Data["kind"] != "rate_limit" {
		t.Errorf("%d deliveries, records %+v", free, records)
	}
	runner.recent["busy"][0] = time.Now().Add(-time.Minute)
	if !runner.room(hook, feedEvent{}) {
		t.Error("no room after a minute")
	}
}

func TestHookSettings(t *testing.T) {
	good := hookConfig{ID: "a", Events: []string{"step_done"}, URL: "https://example.com/x"}
	must(t, validateHooks([]hookConfig{good, {ID: "b", Events: feedNames, Command: []string{"/usr/bin/tell", "{message}"}, Timeout: "30s"}}))
	change := func(edit func(*hookConfig)) []hookConfig { hook := good; edit(&hook); return []hookConfig{hook} }
	many := make([]hookConfig, hooksMost+1)
	for i := range many {
		many[i] = good
		many[i].ID = fmt.Sprintf("h%d", i)
	}
	for want, hooks := range map[string][]hookConfig{
		"at most 8":           many,
		"id must match":       change(func(h *hookConfig) { h.ID = "A b" }),
		"has a twice":         {good, good},
		"must name its event": change(func(h *hookConfig) { h.Events = nil }),
		`no event "step"`:     change(func(h *hookConfig) { h.Events = []string{"step"} }),
		"from 1s to 30s":      change(func(h *hookConfig) { h.Timeout = "31s" }),
		"timeout from":        change(func(h *hookConfig) { h.Timeout = "soon" }),
		"either a command or": change(func(h *hookConfig) { h.Command = []string{"x"} }),
		"needs either":        change(func(h *hookConfig) { h.URL = "" }),
		"http or https":       change(func(h *hookConfig) { h.URL = "file:///etc/passwd" }),
		"name its program":    change(func(h *hookConfig) { h.URL, h.Command = "", []string{"{step}"} }),
		"at most 30":          change(func(h *hookConfig) { h.URL, h.Command = "", make([]string, 31) }),
	} {
		if err := validateHooks(hooks); err == nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "mcp.hooks") {
			t.Errorf("%v, want %q", err, want)
		}
	}
	if _, err := hookList([]byte("- id: a\n  shell: true\n")); err == nil || !strings.Contains(err.Error(), "shell") {
		t.Errorf("an unknown field: %v", err)
	}
}

// Hooks come from the file or the environment and survive saving another setting.
func TestHooksRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	must(t, os.WriteFile(file, []byte("schedule:\n  start: \"17:00\"\nmcp:\n  hook_commands: true\n  hooks:\n    - id: tell\n      events: [step_done, run_finished]\n      command: [/usr/bin/tell, \"{message}\"]\n      timeout: 5s\n"), 0600))
	s, err := loadSettings(file)
	must(t, err)
	must(t, writeSettingsFile(file, s.stored, nil))
	again, err := loadSettings(file)
	must(t, err)
	if hooks := again.hooks(); len(hooks) != 1 || fmt.Sprint(hooks[0]) != "{tell false [step_done run_finished]   [/usr/bin/tell {message}]  5s}" || hooks[0].limit() != 5*time.Second {
		t.Errorf("hooks: %+v", hooks)
	}
	t.Setenv("NIGHTAGENT_MCP_HOOKS", `[{"id":"env","events":["run_finished"],"url":"https://example.com"}]`)
	s, err = loadSettings(file)
	must(t, err)
	if hooks := s.hooks(); len(hooks) != 1 || hooks[0].ID != "env" || s.env["mcp.hooks"] != "NIGHTAGENT_MCP_HOOKS" {
		t.Errorf("hooks of the environment: %+v", hooks)
	}
}

// An event that comes just before the service stops is still told.
func TestHookAtTheEnd(t *testing.T) {
	receiver := newHookReceiver(t, http.StatusOK)
	e, _, _ := mcpTestEngine(t, func(c config) {
		c["mcp"]["hooks"] = []hookConfig{{ID: "last", Events: []string{"run_finished"}, URL: receiver.URL}}
	})
	cursor := events.feed.cursor()
	events.feed.take(feedRecord("run.finished", "hook-9", "", nil))
	close(e.stop)
	e.followHooks(cursor)
	if len(receiver.got) != 1 {
		t.Error("the last event was not told")
	}
	e.stop = make(chan struct{}) // for the end of the test engine
}

var _ = registerEventLines(
	"hook.delivered info hook type for test? status? duration_ms",
	"hook.failed warn hook type for test? kind status? duration_ms",
)

var _ = addEventCases(
	eventCase{event: "hook.delivered", cause: func(t *testing.T, _ *capturedEvents) {
		hook := hookConfig{ID: "case", Events: []string{"step_done"}, URL: newHookReceiver(t, http.StatusOK).URL}
		newHookRunner().deliver(t.Context(), quietSettings(t, nil), hook, hookSample(hook), true)
	}},
	eventCase{event: "hook.failed", cause: func(t *testing.T, _ *capturedEvents) {
		hook := hookConfig{ID: "case", Events: []string{"step_done"}, URL: newHookReceiver(t, http.StatusNotFound).URL}
		newHookRunner().deliver(t.Context(), quietSettings(t, nil), hook, hookSample(hook), true)
	}},
)

// Hooks that are slow while much is still to be told do not hold the stop up.
func TestHooksDoNotHoldTheStopUp(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // Only then does the server notice that the caller is gone.
		<-r.Context().Done()
	}))
	t.Cleanup(slow.Close)
	e, _, _ := mcpTestEngine(t, func(c config) {
		c["mcp"]["hooks"] = []hookConfig{{ID: "slow", Events: []string{"run_finished"}, URL: slow.URL}}
	})
	e.hooks.stopWithin = 200 * time.Millisecond
	cursor := events.feed.cursor()
	for i := range 20 {
		events.feed.take(feedRecord("run.finished", fmt.Sprintf("slow-%d", i), "", nil))
	}
	began := time.Now()
	close(e.stop)
	e.followHooks(cursor)
	e.stop = make(chan struct{})                         // for the end of the test engine
	if took := time.Since(began); took > 5*time.Second { // One hook alone would take its 10 seconds.
		t.Errorf("the stop took %s", took)
	}
}

// Events that the feed dropped are named as lost and not passed over.
func TestHookGapIsNoted(t *testing.T) {
	e := hookEngine(t, false, hookConfig{ID: "busy", Events: []string{"step_done"}, URL: "http://127.0.0.1:9"}, hookConfig{ID: "off", Off: true, Events: []string{"step_done"}, URL: "http://127.0.0.1:9"})
	got := captureEvents(t)
	e.tellHooks(context.Background(), "00000000-1")
	missed := 0
	for _, r := range got.named("hook.failed") {
		if r.Data["kind"] == "too_many" {
			missed++
		}
	}
	if missed != 1 {
		t.Errorf("records: %v", got.named("hook.failed"))
	}
}
