package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fridayScript = `const after = Date.parse(process.env.AFTER)
const hours = new Date(after).getDay() === 5 ? 3 : 1.5
console.log(new Date(after + hours * 3600000).toISOString())`

func shortenScriptTimeout(t *testing.T) func() {
	t.Helper()
	previous := scriptTimeout
	scriptTimeout = 250 * time.Millisecond
	restored := false
	restore := func() {
		if !restored {
			scriptTimeout = previous
			restored = true
		}
	}
	t.Cleanup(restore)
	return restore
}

func TestRecurringScriptResults(t *testing.T) {
	t.Setenv("NIGHTAGENT_SERVER_PASSWORD", "secret")
	runner := newScriptRunner()
	after := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct{ source, want string }{
		"example":               {fridayScript, "2026-12-18T11:00:00Z"},
		"explicit offset":       {`console.log("2026-12-18T12:00:00+02:00")`, "2026-12-18T10:00:00Z"},
		"one second later":      {`console.log("2026-12-18T08:00:01Z")`, "2026-12-18T08:00:01Z"},
		"only the last line":    {`console.log("looking"); console.log("2026-12-18T09:00:00Z"); console.log("2026-12-18T10:00:00Z\n")`, "2026-12-18T10:00:00Z"},
		"warnings are ignored":  {`console.error("careful"); console.log("2026-12-18T10:00:00Z")`, "2026-12-18T10:00:00Z"},
		"local time of the job": {`const d = new Date(process.env.AFTER); d.setHours(12); console.log(d.toISOString())`, "2026-12-18T10:00:00Z"},
		"modules of Node":       {`console.log("2026-12-18T10:00:00Z" + require("node:os").EOL)`, "2026-12-18T10:00:00Z"},
		"program left behind":   {`require("node:child_process").execSync("sleep 3 &", {stdio: "inherit"}); console.log("2026-12-18T10:00:00Z")`, "2026-12-18T10:00:00Z"},
		"no service variables":  {`console.log(process.env.NIGHTAGENT_SERVER_PASSWORD ? "" : "2026-12-18T10:00:00Z")`, "2026-12-18T10:00:00Z"},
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
	runner := newScriptRunner()
	after := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	valid := `console.log("2026-12-18T10:00:00Z")`
	for name, test := range map[string]struct{ source, code, message string }{
		"syntax error":      {"const a =\n)", "script_syntax", "SyntaxError: Unexpected token ')' on line 2."},
		"control character": {"/(?<=\x1b[31m/", "script_syntax", "on line 1."},
		"thrown after":      {valid + "\nthrow new TypeError('private text')", "script_error", "The script threw a TypeError on line 2."},
		"thrown while read": {"JSON.parse('private text')", "script_error", "The script threw a SyntaxError on line 1."},
		"thrown later":      {"Promise.resolve('private text').then(JSON.parse)", "script_error", "The script threw a SyntaxError."},
		"thrown value":      {"throw 'private text'", "script_error", "The script failed on line 1."},
		"rejected promise":  {"Promise.reject(new RangeError('private text'))", "script_error", "The script threw a RangeError on line 1."},
		"exit code":         {valid + "; process.exit(3)", "script_error", "The script failed."},
		"nothing printed":   {"1", "script_output", "last line"},
		"last line is text": {valid + `;console.log("done")`, "script_output", "last line"},
		"no offset":         {`console.log("2026-12-18T10:00:00")`, "script_output", "last line"},
		"equal to after":    {`console.log(process.env.AFTER)`, "script_output", "at least one second"},
		"too far ahead":     {`console.log("2037-12-18T10:00:00Z")`, "script_output", "3650 days"},
		"too much output":   {`console.log("x".repeat(70 << 10));` + valid, "script_output", "64 KiB"},
		"too many warnings": {`console.error("x".repeat(70 << 10));` + valid, "script_output", "64 KiB"},
		"memory pressure":   {`const a = []; for (;;) a.push(new Array(1000).fill(a.length))`, "script_limit", "64 MiB"},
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

// A script that prints without end is stopped by the output limit, or by the
// memory limit when Node keeps what the pipe cannot take yet: which one comes
// first depends on how soon NightAgent reads.
func TestRecurringScriptPrintsForever(t *testing.T) {
	runner := newScriptRunner()
	after := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	for _, stream := range []string{"log", "error"} {
		_, err := runner.next(context.Background(), runner.live, []byte(`for (;;) console.`+stream+`("x".repeat(1000))`), "UTC", after)
		var issue *scheduleError
		if !errors.As(err, &issue) || issue.Code != "script_output" && issue.Code != "script_limit" {
			t.Fatalf("console.%s: expected script_output or script_limit, got %v", stream, err)
		}
	}
}

// The time limit also ends what the script has started.
func TestRecurringScriptTimeout(t *testing.T) {
	if defaultScriptTimeout != 5*time.Second {
		t.Fatalf("the product script limit is %s, want 5s", defaultScriptTimeout)
	}
	dir := t.TempDir()
	pidFile, ready, gone := filepath.Join(dir, "pid"), filepath.Join(dir, "ready"), filepath.Join(dir, "gone")
	must(t, syscall.Mkfifo(ready, 0600))
	must(t, syscall.Mkfifo(gone, 0600))
	goneDone := make(chan error, 1)
	go func() {
		f, err := os.Open(gone)
		if err == nil {
			_, err = io.Copy(io.Discard, f)
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		}
		goneDone <- err
	}()
	previous := scriptTimeoutStarted
	seamDone := make(chan error, 1)
	scriptTimeoutStarted = func(cancel context.CancelFunc) {
		go func() {
			_, err := os.ReadFile(ready)
			seamDone <- err
			cancel()
		}()
	}
	t.Cleanup(func() { scriptTimeoutStarted = previous })
	hold := `exec 3>"$1"; printf ready >"$2"; sleep 30`
	source := `const fs = require("node:fs"); fs.writeFileSync(` + strconv.Quote(pidFile) + `, String(process.pid)); require("node:child_process").spawn("sh", ["-c", ` + strconv.Quote(hold) + `, "holder", ` + strconv.Quote(gone) + `, ` + strconv.Quote(ready) + `], {stdio: "inherit"}); for (;;) {}`
	runner, started := newScriptRunner(), time.Now()
	_, err := runner.next(context.Background(), runner.live, []byte(source), "UTC", started)
	if signalErr := <-seamDone; signalErr != nil {
		t.Fatalf("timeout event: %v", signalErr)
	}
	if issue := wantCode(t, err, "script_timeout"); !strings.Contains(issue.Message, "5s") {
		t.Fatalf("message: %s", issue.Message)
	}
	select {
	case err := <-goneDone:
		if err != nil {
			t.Fatalf("wait for script process group: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the script process group kept the FIFO open")
	}
}

func TestRecurringScriptCheckDoesNotRun(t *testing.T) {
	runner := newScriptRunner()
	must(t, runner.check(context.Background(), []byte("for (;;) {}")))
	wantCode(t, runner.check(context.Background(), []byte("for (")), "script_syntax")
}

// The installer puts a Node next to NightAgent only when the one on the PATH does not work.
func TestRecurringScriptFindsNode(t *testing.T) {
	onPath, err := findNode(t.TempDir())
	must(t, err)
	if filepath.Base(onPath) != "node" {
		t.Fatalf("got %s instead of the one on the PATH", onPath)
	}
	beside := t.TempDir()
	must(t, os.Symlink(onPath, filepath.Join(beside, "nightagent-node")))
	if got, err := findNode(beside); err != nil || got != filepath.Join(beside, "nightagent-node") {
		t.Fatalf("got %s, %v", got, err)
	}
	t.Setenv("PATH", t.TempDir())
	runner := newScriptRunner()
	_, err = runner.next(context.Background(), runner.live, []byte(fridayScript), "UTC", time.Now())
	if issue := wantCode(t, err, "runtime_unavailable"); !strings.Contains(issue.Message, "Node.js") {
		t.Fatalf("message: %s", issue.Message)
	}
	// A draft can be saved without Node. Nothing runs it.
	must(t, runner.check(context.Background(), []byte("for (")))
}

// Anyone on the host can leave files in the shared temporary folder.
func TestRecurringScriptIgnoresSharedFolder(t *testing.T) {
	shared := t.TempDir()
	t.Setenv("TMPDIR", shared)
	for _, content := range []string{"{broken", `{"type":"module"}`} {
		must(t, os.WriteFile(filepath.Join(shared, "package.json"), []byte(content), 0600))
		runner := newScriptRunner()
		_, err := runner.next(context.Background(), runner.live, []byte(`require("node:os"); `+fridayScript), "UTC", time.Now())
		must(t, err)
	}
}

func TestRecurringScriptSlots(t *testing.T) {
	runner := newScriptRunner()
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
}
