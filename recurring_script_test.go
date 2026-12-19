package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

const fridayScript = `const after = Date.parse(input.after)
const hours = new Date(after).getUTCDay() === 5 ? 3 : 1.5
print(new Date(after + hours * 3600000).toISOString())`

func scriptRunnerFor(t *testing.T) *scriptRunner {
	t.Helper()
	runner, err := newScriptRunner()
	must(t, err)
	return runner
}

func TestRecurringScriptResults(t *testing.T) {
	runner := scriptRunnerFor(t)
	after := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct{ source, want string }{
		"plan example":        {fridayScript, "2026-12-18T11:00:00Z"},
		"explicit offset":     {`print("2026-12-18T12:00:00+02:00")`, "2026-12-18T10:00:00Z"},
		"final newline":       {`print("2026-12-18T10:00:00Z\n")`, "2026-12-18T10:00:00Z"},
		"one second later":    {`print("2026-12-18T08:00:01Z")`, "2026-12-18T08:00:01Z"},
		"clock reads input":   {`print(new Date(Date.now() + 3600000).toISOString())`, "2026-12-18T09:00:00Z"},
		"local time is UTC":   {`const d = new Date(input.after); d.setHours(12); print(d.toISOString())`, "2026-12-18T12:00:00Z"},
		"randomness is fixed": {`print(new Date(Date.now() + 1000 + Math.random() * 1e6).toISOString())`, "2026-12-18T08:00:01Z"},
		"zone is available":   {`print(input.timezone === "Asia/Jerusalem" ? "2026-12-18T10:00:00Z" : "")`, "2026-12-18T10:00:00Z"},
		"input is read-only":  {`input.after = "x"; input = null; print(new Date(Date.parse(input.after) + 1000).toISOString())`, "2026-12-18T08:00:01Z"},
		"no host access":      {`print([typeof require, typeof process, typeof fetch, typeof console].join() === "undefined,undefined,undefined,undefined" ? "2026-12-18T10:00:00Z" : "")`, "2026-12-18T10:00:00Z"},
	} {
		test := test
		t.Run(name, func(t *testing.T) {
			got, err := runner.next(context.Background(), runner.live, []byte(test.source), "Asia/Jerusalem", after)
			must(t, err)
			if got.Format(time.RFC3339) != test.want {
				t.Fatalf("got %s, want %s", got, test.want)
			}
		})
	}
}

func TestRecurringScriptFailures(t *testing.T) {
	runner := scriptRunnerFor(t)
	after := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	valid := `print("2026-12-18T10:00:00Z")`
	for name, test := range map[string]struct{ source, code, message string }{
		"syntax error":      {"const a =\n)", "script_syntax", "Line 2:1"},
		"duplicate const":   {"const a = 1\nconst a = 2", "script_syntax", "Line 2"},
		"control character": {"/(?<=\x1b[31m/", "script_syntax", ""},
		"thrown after":      {valid + "\nthrow new TypeError('private text')", "script_error", "TypeError on line 2"},
		"reference error":   {"missing()", "script_error", "ReferenceError"},
		"nothing printed":   {"1", "script_output", ""},
		"two lines":         {valid + ";" + valid, "script_output", ""},
		"blank line":        {valid + `;print("")`, "script_output", ""},
		"no offset":         {`print("2026-12-18T10:00:00")`, "script_output", ""},
		"not a string":      {`print(5)`, "script_error", "TypeError"},
		"invalid date":      {`print(new Date(NaN).toISOString())`, "script_error", "RangeError"},
		"equal to after":    {`print(input.after)`, "script_output", "at least one second"},
		"too far ahead":     {`print("2037-12-18T10:00:00Z")`, "script_output", "3650 days"},
		"too much output":   {`for (;;) print("x".repeat(100))`, "script_error", ""},
		"endless loop":      {`for (;;) {}`, "script_timeout", "2s"},
		"memory pressure":   {`let text = "x"; for (;;) text += text`, "script_limit", "64 MiB"},
		"one huge buffer":   {`new ArrayBuffer(1 << 30); ` + valid, "script_limit", ""},
		"endless recursion": {`const f = () => [1].map(f); f()`, "script_limit", ""},
	} {
		test := test
		t.Run(name, func(t *testing.T) {
			_, err := runner.next(context.Background(), runner.live, []byte(test.source), "UTC", after)
			issue := wantCode(t, err, test.code)
			if !strings.Contains(issue.Message, test.message) || strings.Contains(issue.Message, "private text") || strings.ContainsAny(issue.Message, "\x1b\n") {
				t.Fatalf("message: %s", issue.Message)
			}
		})
	}
}

// The child normally evaluates in its own process. This runs it here.
func TestRecurringScriptEvaluation(t *testing.T) {
	for name, test := range map[string]struct {
		request      scriptRequest
		output, code string
	}{
		"prints":            {scriptRequest{Source: `print(input.after + input.timezone)`}, "2026-12-18T08:00:00ZUTC\n", ""},
		"syntax check only": {scriptRequest{Source: `print(1)`, CheckOnly: true}, "", ""},
		"syntax error":      {scriptRequest{Source: `const a = 1; const a = 2`}, "", "script_syntax"},
		"parser error":      {scriptRequest{Source: `const`}, "", "script_syntax"},
		"exception":         {scriptRequest{Source: `null.x`}, "", "script_error"},
		"thrown value":      {scriptRequest{Source: `throw 5`}, "", "script_error"},
		"print type":        {scriptRequest{Source: `print(1)`}, "", "script_error"},
		"too much output":   {scriptRequest{Source: `print("x".repeat(2000))`}, "", "script_error"},
	} {
		test := test
		t.Run(name, func(t *testing.T) {
			test.request.After, test.request.Timezone = "2026-12-18T08:00:00Z", "UTC"
			output, issue := evaluateScript(test.request)
			if output != test.output || (issue == nil) != (test.code == "") || issue != nil && issue.Code != test.code {
				t.Fatalf("got %q, %+v", output, issue)
			}
		})
	}
	if _, issue := evaluateScript(scriptRequest{Source: `1`, After: "never"}); issue == nil {
		t.Fatal("an invalid reference time was accepted")
	}
}

func TestRecurringScriptCheckDoesNotRun(t *testing.T) {
	runner := scriptRunnerFor(t)
	must(t, runner.check(context.Background(), []byte("for (;;) {}")))
	wantCode(t, runner.check(context.Background(), []byte("for (")), "script_syntax")
}

func TestRecurringScriptSlots(t *testing.T) {
	runner := scriptRunnerFor(t)
	after := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	runner.preview <- struct{}{} // A running preview.
	waiting := make(chan error, 1)
	go func() {
		_, err := runner.next(ctx, runner.preview, []byte(fridayScript), "UTC", after)
		waiting <- err
	}()
	// Live calculations have their own slot.
	if _, err := runner.next(context.Background(), runner.live, []byte(fridayScript), "UTC", after); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-waiting; err != context.Canceled {
		t.Fatalf("a canceled preview returned %v", err)
	}
	for i := 0; i < maxQueuedPreviews; i++ {
		runner.queued <- struct{}{}
	}
	_, err := runner.next(context.Background(), runner.preview, []byte(fridayScript), "UTC", after)
	if issue := wantCode(t, err, "preview_busy"); !issue.Retryable {
		t.Fatal("a busy preview should be retryable")
	}
	runner.executable = "/nonexistent"
	_, err = runner.next(context.Background(), runner.live, []byte(fridayScript), "UTC", after)
	wantCode(t, err, "runtime_unavailable")
}
