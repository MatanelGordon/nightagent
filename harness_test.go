package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

func presetNamed(t *testing.T, name string) harnessPreset {
	t.Helper()
	for _, preset := range harnessPresets() {
		if preset.Name == name {
			return preset
		}
	}
	t.Fatalf("no preset named %s", name)
	return harnessPreset{}
}

func usePreset(t *testing.T, c config, name string) {
	t.Helper()
	preset := presetNamed(t, name)
	c["harness"]["command"] = preset.Command
	c["harness"]["resume_command"] = preset.ResumeCommand
	c["harness"]["resume_args"] = preset.ResumeArgs
}

func TestHarnessCommand(t *testing.T) {
	const note, flag, session = "NOTE", "--dangerously-skip-permissions", "session-1"
	for _, test := range []struct {
		name, preset, session string
		want                  []string
	}{
		{"claude starts", "Claude Code", "", []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--append-system-prompt", note, flag, "--model", "m", "--step", "--", "BODY"}},
		{"claude resumes", "Claude Code", session, []string{"claude", "-p", "--output-format", "stream-json", "--verbose", "--append-system-prompt", note, flag, "--model", "m", "--step", "--resume", session, "--", "CONTINUE"}},
		{"codex starts", "Codex", "", []string{"codex", "exec", "--json", "--skip-git-repo-check", flag, "--model", "m", "--step", "--", note + "\n\nBODY"}},
		{"codex resumes", "Codex", session, []string{"codex", "exec", flag, "--model", "m", "--step", "resume", "--json", "--skip-git-repo-check", "--", session, "CONTINUE"}},
		{"copilot resumes", "Copilot", session, []string{"copilot", "-p", note + "\n\nCONTINUE", "--output-format", "json", "--stream", "off", "--no-ask-user", "--no-auto-update", flag, "--model", "m", "--step", "--resume=" + session}},
		{"pi resumes", "Pi", session, []string{"pi", "--print", "--mode", "json", "--append-system-prompt", note, flag, "--model", "m", "--step", "--session", session, "--", "CONTINUE"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := testSettings(t, func(c config) {
				usePreset(t, c, test.preset)
				c["harness"]["extra_args"] = []string{flag}
				c["harness"]["model"] = "ignored"
			})
			write(t, s.path("note.txt"), note+"\n")
			write(t, s.path("continue.txt"), "CONTINUE\n")
			s.values["harness"]["night_note"] = "note.txt"
			s.values["harness"]["continue_prompt"] = "continue.txt"
			before := slices.Clone(s.list("harness", "command"))
			got, err := commandArgs(s, prompt{Body: "BODY", Options: overrides{Model: "m", ExtraArgs: []string{"--step"}}}, test.session)
			must(t, err)
			if !slices.Equal(got, test.want) {
				t.Fatalf("got  %q\nwant %q", got, test.want)
			}
			if !slices.Equal(before, s.list("harness", "command")) {
				t.Fatal("building a command changed the settings")
			}
		})
	}
	t.Run("a command without the slot keeps the order of earlier releases", func(t *testing.T) {
		s := testSettings(t, func(c config) {
			c["harness"]["command"] = []string{"claude", "-p", "{prompt}"}
			c["harness"]["extra_args"] = []string{flag}
		})
		write(t, s.path("continue.txt"), "CONTINUE\n")
		s.values["harness"]["continue_prompt"] = "continue.txt"
		got, err := commandArgs(s, prompt{Options: overrides{Model: "m", ExtraArgs: []string{"--step"}}}, session)
		must(t, err)
		if !slices.Equal(got, []string{"claude", "-p", "CONTINUE", flag, "--model", "m", "--step", "--resume", session}) {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("a wrapper from an earlier release still gets its flags after the double dash", func(t *testing.T) {
		s := testSettings(t, func(c config) {
			c["harness"]["command"] = []string{"bash", "-c", `exec claude -p "$@"`, "--", "{prompt}"}
			c["harness"]["extra_args"] = []string{flag}
		})
		got, err := commandArgs(s, prompt{Body: "BODY"}, "")
		must(t, err)
		if !slices.Equal(got, []string{"bash", "-c", `exec claude -p "$@"`, "--", "BODY", flag}) {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("a prompt that names a placeholder stays text", func(t *testing.T) {
		s := testSettings(t, func(c config) {
			c["harness"]["command"] = []string{"tool", "{extra_args}", "{prompt}"}
			c["harness"]["extra_args"] = []string{"--flag"}
		})
		got, err := commandArgs(s, prompt{Body: "{extra_args} {session_id}"}, "")
		must(t, err)
		if !slices.Equal(got, []string{"tool", "--flag", "{extra_args} {session_id}"}) {
			t.Fatalf("got %q", got)
		}
	})
}

// replay runs a stand-in harness that prints a recorded stream and exits.
func replay(t *testing.T, stdout, stderr string, code string) outcome {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "out"), stdout)
	write(t, filepath.Join(dir, "err"), stderr)
	script := `cat "$0/out"; cat "$0/err" >&2; exit "$1"`
	return execute(context.Background(), []string{"sh", "-c", script, dir, code}, dir, os.Environ(), func(string) {}, func(string) {})
}

func recorded(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "harness", name))
	must(t, err)
	return string(b)
}

func TestHarnessOutput(t *testing.T) {
	s := testSettings(t, nil)
	for _, test := range []struct {
		name, stdout, stderr, code string
		session, answer            string // answer is a substring, empty means no answer
		fails, budget, lost, final bool
	}{
		{name: "claude", stdout: recorded(t, "claude.jsonl"), code: "0", session: "2837cdbe-4b84-475d-a81d-14cd605e0a41", answer: "Mock answer from mock-model"},
		{name: "codex", stdout: recorded(t, "codex.jsonl"), code: "0", session: "01a28a10-c31e-7a81-aef6-e7b9989b59e8", answer: "Mock answer from mock-model"},
		{name: "copilot", stdout: recorded(t, "copilot.jsonl"), code: "0", session: "c251c0f2-1505-4d39-ab5f-b97caf3fd847", answer: "Mock answer from mock-model"},
		{name: "pi", stdout: recorded(t, "pi.jsonl"), code: "0", session: "01a28a10-c3c6-74df-b260-4f53df2f7d01", answer: "Mock answer from mock-model"},
		{name: "claude limit", stdout: recorded(t, "claude-limit.jsonl"), code: "1", session: "04765aab-3936-467c-8903-e2eca927a30c", answer: "hit your 5-hour limit", fails: true, budget: true},
		{name: "claude limit printed as plain text", stdout: "You've hit your weekly limit · resets 9:58pm (Asia/Jerusalem)\n", code: "1", answer: "weekly limit", fails: true, budget: true},
		{name: "claude leaves the reason to stderr", stdout: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s"}`, stderr: "Usage limit reached\n", code: "1", session: "s", fails: true, budget: true},
		{name: "claude stops at the user's own spending cap", stdout: `{"type":"result","subtype":"error_max_budget_usd","is_error":true,"session_id":"s","errors":["Reached maximum budget ($0.5)"]}`, code: "1", session: "s", fails: true, final: true},
		{name: "copilot names a quota only in its error code", stdout: `{"type":"session.error","data":{"errorType":"query","providerErrorCode":"quota_exceeded","message":"402 refused","statusCode":402}}` + "\n" + `{"type":"result","sessionId":"c","exitCode":1}`, code: "1", session: "c", fails: true, budget: true},
		// Copilot before 1.0.128 has no session.start line.
		{name: "older copilot", stdout: `{"type":"assistant.message","data":{"content":"The answer"}}` + "\n" + `{"type":"result","sessionId":"c","exitCode":0}`, code: "0", session: "c", answer: "The answer"},
		{name: "a crash with a stack trace", stderr: "Error: 429 Too Many Requests\n" + strings.Repeat("    at call (file.js:1:1)\n", 12) + "\nNode.js v24.0.0\n", code: "1", fails: true, budget: true},
		{name: "codex limit", stdout: recorded(t, "codex-limit.jsonl"), code: "1", session: "01a28a10-cea8-7183-bd92-02956cd48b8b", fails: true, budget: true},
		// Pi reports a provider error in its stream and still exits 0.
		{name: "pi limit with exit code 0", stdout: recorded(t, "pi-limit.jsonl"), code: "0", session: "01a28a10-cf69-77b9-a79e-a65609f44752", fails: true, budget: true},
		{name: "pi recovers from its own retry", stdout: recorded(t, "pi-limit.jsonl") + recorded(t, "pi.jsonl"), code: "0", session: "01a28a10-c3c6-74df-b260-4f53df2f7d01", answer: "Mock answer"},
		{name: "copilot limit", stdout: recorded(t, "copilot-limit.jsonl"), code: "1", session: "7a750e09-dfa1-4072-8f40-d03e21514e6b", fails: true, budget: true},
		{name: "plain text", stdout: "Working\n\n## Summary\n\nAll done.\n", code: "0", answer: "Working\n\n## Summary\n\nAll done."},
		{name: "plain text limit", stdout: "Usage limit reached\n", code: "1", answer: "Usage limit reached", fails: true, budget: true},
		{name: "unknown JSON is text", stdout: `{"answer":42}`, code: "0", answer: `{"answer":42}`},
		{name: "plain text failure that mentions a budget earlier", stdout: "Reviewed budget.go and the quota table.\nError: compile failed\n", code: "1", answer: "compile failed", fails: true},
		{name: "plain text limit after long progress", stderr: strings.Repeat("reading another file\n", 20000) + "ERROR: You have hit your usage limit\n", code: "1", fails: true, budget: true},
		{name: "plain text with a JSON event in it", stdout: "Found this line:\n" + `{"type":"error","message":"boom"}` + "\n## Summary", code: "0", answer: "## Summary"},
		{name: "plain text with a sample result in it", stdout: "The API returns\n" + `{"type":"result","result":"sample"}` + "\n## Summary", code: "0", answer: "## Summary"},
		{name: "plain text with a session in it", stdout: `{"session_id":"abc","ok":true}` + "\n## Summary", code: "0", answer: "## Summary"},
		{name: "a stream NightAgent does not know", stdout: `{"type":"init","session_id":"g"}` + "\n" + `{"type":"message","content":"Hi"}` + "\n" + `{"type":"result","status":"success"}`, code: "0", session: "g", answer: "Hi"},
		{name: "pi recovers from a limit and then fails", stdout: recorded(t, "pi-limit.jsonl") + recorded(t, "pi.jsonl") + `{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"error","errorMessage":"400: prompt is too long"}}`, code: "0", session: "01a28a10-c3c6-74df-b260-4f53df2f7d01", fails: true},
		{name: "codex reconnects and then fails", stdout: `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"error","message":"Reconnecting after 429"}` + "\n" + `{"type":"turn.failed","error":{"message":"context window exceeded"}}`, code: "1", session: "t", fails: true},
		{name: "codex works on after a limit and then crashes", stdout: `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"error","message":"Reconnecting after 429"}` + "\n" + `{"type":"item.completed","item":{"type":"command_execution"}}`, stderr: "panic: index out of range\n", code: "101", session: "t", fails: true},
		{name: "copilot works on after a limit and then fails", stdout: `{"type":"session.start","data":{"sessionId":"c"}}` + "\n" + `{"type":"session.error","data":{"message":"429 rate limit"}}` + "\n" + `{"type":"assistant.message","data":{"content":"Back"}}` + "\n" + `{"type":"result","sessionId":"c","exitCode":1}`, code: "1", session: "c", fails: true},
		{name: "codex fails for its own reason after an old limit on stderr", stdout: `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"turn.failed","error":{"message":"context window exceeded"}}`, stderr: "429, retrying\n", code: "1", session: "t", fails: true},
		{name: "claude names a lost session on stderr only", stdout: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s"}`, stderr: "No conversation found with session ID: s\n", code: "1", session: "s", fails: true, lost: true},
		{name: "claude names a lost session in its result", stdout: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s","errors":["No conversation found with session ID: s"]}`, code: "1", session: "s", fails: true, lost: true},
		{name: "codex stops right after a limit", stdout: `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"error","message":"429 Too Many Requests"}`, code: "1", session: "t", fails: true, budget: true},
		{name: "silence", stdout: "", code: "0", fails: true},
		{name: "a stream that stops early", stdout: `{"type":"system","subtype":"init","session_id":"s"}`, code: "0", session: "s", fails: true},
		{name: "a codex stream that stops early", stdout: `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"Halfway"}}`, code: "0", session: "t", fails: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			o := replay(t, test.stdout, test.stderr, test.code)
			if o.session != test.session || (o.err != nil) != test.fails || isBudget(s, o) != test.budget || isLostSession(s, o) != test.lost {
				t.Fatalf("session %q, budget %t, lost %t, error %v", o.session, isBudget(s, o), isLostSession(s, o), o.err)
			}
			if o.final != test.final {
				t.Fatalf("final %t", o.final)
			}
			if !strings.Contains(o.answer, test.answer) || test.answer == "" && o.answer != "" {
				t.Fatalf("answer %q", o.answer)
			}
		})
	}
	t.Run("the patterns of an earlier release recognise Claude's limit", func(t *testing.T) {
		old := testSettings(t, func(c config) {
			c["budget"]["patterns"] = []string{`(?i)usage limit|rate.?limit|quota|budget|overloaded|\b429\b`}
		})
		if !isBudget(old, replay(t, recorded(t, "claude-limit.jsonl"), "", "1")) {
			t.Fatal("an existing YAML file misses the limit")
		}
	})
	t.Run("a sub-agent does not write the final answer", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"session.start","data":{"sessionId":"s"}}`,
			`{"type":"assistant.message","data":{"content":"The real answer"}}`,
			`{"type":"assistant.message","agentId":"sub","data":{"content":"A helper's note"}}`,
			`{"type":"result","sessionId":"s","exitCode":0}`,
		}, "\n")
		if o := replay(t, stream, "", "0"); o.answer != "The real answer" {
			t.Fatalf("answer %q", o.answer)
		}
	})
	t.Run("a timeout is not a limit because the text mentions one", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		o := execute(ctx, []string{"sh", "-c", "echo Reading budget.go; sleep 5"}, t.TempDir(), os.Environ(), func(string) {}, func(string) {})
		if !errors.Is(o.err, context.DeadlineExceeded) || isBudget(s, o) {
			t.Fatalf("budget %t, error %v", isBudget(s, o), o.err)
		}
	})
	t.Run("plain text keeps its end when it is huge", func(t *testing.T) {
		o := replay(t, strings.Repeat("filler line\n", 3*plainAnswerLimit/12)+"## Summary at the end\n", "", "0")
		if len(o.answer) > plainAnswerLimit || !strings.HasSuffix(o.answer, "## Summary at the end") {
			t.Fatalf("%d bytes ending %q", len(o.answer), o.answer[max(0, len(o.answer)-40):])
		}
	})
	t.Run("real lost-session messages", func(t *testing.T) {
		pattern := regexp.MustCompile(s.str("budget", "lost_session_pattern"))
		for _, message := range []string{
			"No conversation found with session ID: 0",
			"Error: thread/resume: thread/resume failed: no rollout found for thread id 0 (code -32600)",
			"Error: No session, task, or name matched '0'.",
			"No session found matching '0'",
		} {
			if !pattern.MatchString(message) {
				t.Errorf("not recognised: %s", message)
			}
		}
		if pattern.MatchString("no tests matched the filter\nsession continues") {
			t.Error("an ordinary failure looks like a lost session")
		}
	})
}

// A stand-in Codex: it records its arguments, hits a limit while the marker
// file exists, and otherwise replays a recorded answer.
const standInCodex = `#!/bin/sh
for arg in "$@"; do printf '<%s>' "$arg"; done >> "$HARNESS_DIR/calls"
printf '\n' >> "$HARNESS_DIR/calls"
if [ -e "$HARNESS_DIR/limit" ]; then cat "$HARNESS_DIR/codex-limit.jsonl"; exit 1; fi
cat "$HARNESS_DIR/codex.jsonl"
`

func standIn(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"codex.jsonl", "codex-limit.jsonl"} {
		write(t, filepath.Join(dir, name), recorded(t, name))
	}
	for _, name := range names {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(standInCodex), 0700))
	}
	t.Setenv("HARNESS_DIR", dir)
	return dir
}

func calls(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "calls"))
	must(t, err)
	return strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\n\n", " ")), "\n")
}

func codexSettings(t *testing.T, dir string) *settings {
	t.Helper()
	return testSettings(t, func(c config) {
		usePreset(t, c, "Codex")
		for _, key := range []string{"command", "resume_command"} {
			args := slices.Clone(c["harness"][key].([]string))
			args[0] = filepath.Join(dir, "codex")
			c["harness"][key] = args
		}
		c["harness"]["extra_args"] = []string{"--yolo"}
	})
}

func TestHarnessLimitAndResume(t *testing.T) {
	dir := standIn(t, "codex")
	write(t, filepath.Join(dir, "limit"), "")
	s := codexSettings(t, dir)
	prompts(t, s, map[string]string{"1a-work.md": "Do the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Waits > 0 })
	must(t, os.Remove(filepath.Join(dir, "limit")))
	r := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() && r.Steps[0].Report == "ready" })
	p := r.Steps[0]
	if p.Status != "done" || p.Harness != "codex" || p.Failures != 0 {
		t.Fatalf("step: %+v", p)
	}
	seen := calls(t, dir)
	first, last := seen[0], seen[len(seen)-1]
	if !strings.HasPrefix(first, "<exec><--json><--skip-git-repo-check><--yolo><--><You are running unattended") || !strings.HasSuffix(first, "Do the work>") {
		t.Fatalf("first call: %s", first)
	}
	if !strings.HasPrefix(last, "<exec><--yolo><resume><--json><--skip-git-repo-check><--><01a28a10-cea8-7183-bd92-02956cd48b8b><Continue") {
		t.Fatalf("resumed call: %s", last)
	}
	b, err := os.ReadFile(filepath.Join(s.folder("results"), id, "1a-work.md"))
	must(t, err)
	if !strings.HasPrefix(string(b), "## Summary") {
		t.Fatalf("result: %s", b)
	}
}

func TestHarnessSpendingCapIsFinal(t *testing.T) {
	s := testSettings(t, func(c config) {
		c["harness"]["command"] = []string{"sh", "-c", `echo '{"type":"result","subtype":"error_max_budget_usd","is_error":true}'; exit 1`, "{prompt}"}
		c["budget"]["max_retries"] = 3
	})
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	p := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() }).Steps[0]
	if p.Status != "failed" || p.Attempts != 1 || p.Waits != 0 {
		t.Fatalf("spent past the user's cap: %+v", p)
	}
}

func TestHarnessWithoutResumeStartsOver(t *testing.T) {
	dir := standIn(t, "codex")
	write(t, filepath.Join(dir, "limit"), "")
	s := testSettings(t, func(c config) {
		c["harness"]["command"] = []string{filepath.Join(dir, "codex"), "{prompt}"}
		c["harness"]["resume_args"] = []string{}
	})
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Waits > 0 })
	must(t, os.Remove(filepath.Join(dir, "limit")))
	p := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() }).Steps[0]
	seen := calls(t, dir)
	if last := seen[len(seen)-1]; p.Status != "done" || last != "<Do the work>" {
		t.Fatalf("a new session was told to continue: %s", last)
	}
	if !slices.ContainsFunc(p.Events, func(e event) bool { return strings.Contains(e.Note, "cannot resume") }) {
		t.Fatalf("the timeline does not say why it started over: %+v", p.Events)
	}
}

func TestHarnessSwitchStartsFresh(t *testing.T) {
	dir := standIn(t, "codex", "other")
	write(t, filepath.Join(dir, "limit"), "")
	s := codexSettings(t, dir)
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Waits > 0 })
	next := cloneConfig(s.stored)
	next["harness"]["command"] = []string{filepath.Join(dir, "other"), "run", "{prompt}"}
	next["harness"]["extra_args"] = []string{}
	switched, err := effective(s.file, next)
	must(t, err)
	e.mu.Lock()
	e.s = switched
	e.mu.Unlock()
	must(t, os.Remove(filepath.Join(dir, "limit")))
	r := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	p := r.Steps[0]
	if p.Status != "done" || p.Harness != "other" {
		t.Fatalf("step: %+v", p)
	}
	seen := calls(t, dir)
	if last := seen[len(seen)-1]; last != "<run><Do the work>" {
		t.Fatalf("the new harness was given a foreign session: %s", last)
	}
	if !slices.ContainsFunc(p.Events, func(e event) bool { return strings.Contains(e.Note, "codex to other") }) {
		t.Fatalf("the timeline does not mention the switch: %+v", p.Events)
	}
}

func TestLegacyClaudeSettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, "claude:\n  command: [old, '{prompt}']\n  extra_args: [--old]\n  settings_wanted: mine.json\n")
	s, err := loadSettings(file)
	must(t, err)
	if s.list("harness", "command")[0] != "old" || s.list("harness", "extra_args")[0] != "--old" || s.str("claude", "settings_wanted") != "mine.json" {
		t.Fatalf("older YAML was not read: %v", s.values)
	}
	write(t, file, "claude:\n  command: [old, '{prompt}']\nharness:\n  command: [new, '{prompt}']\n")
	s, err = loadSettings(file)
	must(t, err)
	if s.list("harness", "command")[0] != "new" {
		t.Fatal("the harness section must win over the older claude section")
	}
	t.Setenv("NIGHTAGENT_CLAUDE_MODEL", "from-old-name")
	t.Setenv("NIGHTAGENT_CLAUDE_TIMEOUT", "7m")
	t.Setenv("NIGHTAGENT_HARNESS_TIMEOUT", "9m")
	t.Setenv("NIGHTAGENT_HARNESS_EXTRA_ARGS", "[--dangerously-skip-permissions]")
	s, err = loadSettings(file)
	must(t, err)
	if s.str("harness", "model") != "from-old-name" || s.env["harness.model"] != "NIGHTAGENT_CLAUDE_MODEL" || s.str("harness", "timeout") != "9m" || s.list("harness", "extra_args")[0] != "--dangerously-skip-permissions" {
		t.Fatalf("environment: %v", s.env)
	}
	e := engineFor(t, testSettings(t, nil))
	defer e.close()
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		e.handler().ServeHTTP(response, req)
		return response
	}
	if response := put(`{"claude":{"resume_args":["--old-resume","{session_id}"]}}`); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	b, err := os.ReadFile(e.s.file)
	must(t, err)
	var saved config
	must(t, yaml.Unmarshal(b, &saved))
	if _, stale := saved["claude"]["resume_args"]; stale || !strings.Contains(string(b), "--old-resume") {
		t.Fatalf("saved under the wrong section:\n%s", b)
	}
	// A script that reads every setting, edits an old name and sends all of it back.
	if response := put(`{"claude":{"model":"edited"},"harness":{"model":""}}`); response.Code != 400 || !strings.Contains(response.Body.String(), "harness.model") {
		t.Fatalf("a lost edit was reported as saved: %d %s", response.Code, response.Body.String())
	}
}

func TestHarnessValidation(t *testing.T) {
	for _, test := range []struct {
		name, key string
		value     []string
		want      string
	}{
		{"no prompt", "command", []string{"codex", "exec"}, "harness.command"},
		{"empty executable", "command", []string{"", "{prompt}"}, "harness.command"},
		{"resume without session", "resume_command", []string{"codex", "{prompt}"}, "harness.resume_command"},
		{"resume without prompt", "resume_command", []string{"codex", "{session_id}"}, "harness.resume_command"},
		{"embedded flags", "command", []string{"sh", "-c", "codex {extra_args} {prompt}"}, "{extra_args}"},
		{"flags as the executable", "command", []string{"{extra_args}", "{prompt}"}, "harness.command"},
		{"prompt as the executable", "resume_command", []string{"{prompt}", "{session_id}"}, "harness.resume_command"},
		{"flags inside flags", "extra_args", []string{"{extra_args}"}, "{extra_args}"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := defaults()
			c["harness"][test.key] = test.value
			if _, err := effective("nightagent.yaml", c); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error: %v", err)
			}
		})
	}
	for _, preset := range harnessPresets() {
		c := defaults()
		usePreset(t, c, preset.Name)
		if _, err := effective("nightagent.yaml", c); err != nil {
			t.Errorf("%s preset: %v", preset.Name, err)
		}
	}
}

var yamlBlock = regexp.MustCompile("(?s)### ([^\n]+)\n.*?```yaml\n(.*?)```")

func TestHarnessPresetsMatchDocs(t *testing.T) {
	b, err := os.ReadFile("docs/CONFIG.md")
	must(t, err)
	recipes := map[string]string{}
	for _, match := range yamlBlock.FindAllStringSubmatch(string(b), -1) {
		recipes[match[1]] = match[2]
	}
	for _, preset := range harnessPresets() {
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, recipes[preset.Name])
		s, err := loadSettings(file)
		must(t, err)
		if recipes[preset.Name] == "" || !slices.Equal(s.list("harness", "command"), preset.Command) || !slices.Equal(s.list("harness", "resume_command"), preset.ResumeCommand) || !slices.Equal(s.list("harness", "resume_args"), preset.ResumeArgs) {
			t.Errorf("docs/CONFIG.md and the %s preset differ:\n%s", preset.Name, recipes[preset.Name])
		}
		if preset.Unattended != "" && !slices.Contains(s.list("harness", "extra_args"), preset.Unattended) {
			t.Errorf("the %s recipe does not show %s", preset.Name, preset.Unattended)
		}
	}
	if !slices.Equal(presetNamed(t, "Claude Code").Command, defaults()["harness"]["command"].([]string)) {
		t.Error("the Claude Code preset is not the default command")
	}
}

func TestHarnessAPI(t *testing.T) {
	e := engineFor(t, testSettings(t, nil))
	defer e.close()
	call := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		e.handler().ServeHTTP(response, req)
		return response
	}
	var view struct {
		Presets []harnessPreset `json:"harness_presets"`
	}
	must(t, json.Unmarshal(call("GET", "/api/settings").Body.Bytes(), &view))
	if len(view.Presets) != len(harnessPresets()) || view.Presets[0].Command[0] != "claude" {
		t.Fatalf("presets: %+v", view.Presets)
	}
	for _, path := range []string{"/api/test/harness", "/api/test/claude"} {
		response := call("POST", path)
		if body := response.Body.String(); response.Code != 200 || !strings.Contains(body, "simulated task completed") || !strings.Contains(body, `"harness":"fake-claude"`) {
			t.Fatalf("%s: %d %s", path, response.Code, body)
		}
	}
	e.mu.Lock()
	e.s.values["harness"]["command"] = []string{"sh", "-c", "echo Please sign in; exit 3", "{prompt}"}
	e.mu.Unlock()
	if body := call("POST", "/api/test/harness").Body.String(); !strings.Contains(body, "Please sign in") {
		t.Fatalf("the test hides what the harness said: %s", body)
	}
}

func TestDoctorShowsHarnessCommand(t *testing.T) {
	dir := standIn(t, "codex")
	s := codexSettings(t, dir)
	lines := harnessSummary(s)
	if len(lines) != 2 || !strings.Contains(lines[0], `--skip-git-repo-check --yolo -- "{night_note}\n\n{prompt}"`) || !strings.Contains(lines[1], "--yolo resume --json") {
		t.Fatalf("summary: %q", lines)
	}
	if err := checkHarness(s); err != nil {
		t.Fatal(err)
	}
	if warning := harnessWarning(s); warning != "" {
		t.Fatalf("a preset gets a warning: %s", warning)
	}
	s.values["harness"]["command"] = []string{filepath.Join(dir, "codex"), "exec", "--", "{prompt}"}
	if warning := harnessWarning(s); !strings.Contains(warning, "harness.command") || !strings.Contains(warning, extraArgsSlot) {
		t.Fatalf("flags after a double dash get no warning: %q", warning)
	}
	s.values["harness"]["resume_command"] = []string{filepath.Join(dir, "missing"), "{session_id}", "{prompt}"}
	if err := checkHarness(s); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("a missing resume executable was accepted: %v", err)
	}
}

func TestHarnessLostSessionStartsFresh(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$*" >> "$HARNESS_DIR/calls"
case "$*" in *resume*) echo "Error: no rollout found for thread id x" >&2; exit 1;; esac
cat "$HARNESS_DIR/codex.jsonl"
`
	t.Setenv("HARNESS_DIR", dir)
	write(t, filepath.Join(dir, "codex.jsonl"), recorded(t, "codex.jsonl"))
	must(t, os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700))
	s := codexSettings(t, dir)
	// An older YAML file keeps a pattern that only knows Claude Code's message.
	s.values["budget"]["lost_session_pattern"] = "(?i)no conversation found"
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	e.mu.Lock()
	r, err := e.trigger("manual", time.Now())
	if err == nil {
		r.Steps[0].Session, r.Steps[0].Harness = "gone", "codex"
	}
	e.mu.Unlock()
	must(t, err)
	done := finish(t, e, r.ID, func(r *run) bool { return !r.Finished.IsZero() })
	if p := done.Steps[0]; p.Status != "done" || p.Attempts != 1 || p.Session != "01a28a10-c31e-7a81-aef6-e7b9989b59e8" {
		t.Fatalf("step: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(s.folder("results"), r.ID, "1a-work.md")); errors.Is(err, os.ErrNotExist) {
		t.Fatal("no result was written")
	}
}

// TestLastLines hides secrets in the last lines of an attempt before it cuts them.
func TestLastLines(t *testing.T) {
	secret := "sk-ant-api03-secret"
	cut := strings.Repeat("x", 298) + secret + " and more"
	got := lastLines("first\n"+cut, newScrubber([]string{secret}))
	if len(got) != 2 || got[0] != "first" || strings.Contains(got[1], "s") || utf8.RuneCountInString(got[1]) != 300 || !strings.HasSuffix(got[1], "x[…") {
		t.Fatalf("a secret at character 299: %q", got)
	}
	var many []string
	for i := 1; i <= 20; i++ {
		many = append(many, fmt.Sprintf("line %d", i))
	}
	if got := lastLines(strings.Join(many, "\n"), newScrubber(nil)); strings.Join(got, ",") != strings.Join(many[12:], ",") {
		t.Fatalf("20 lines: %q", got)
	}
	trace := "TypeError: x is undefined\n    at run (/app/a.js:1:2)\n    at main (/app/b.js:3:4)\n\n"
	if got := lastLines(trace, newScrubber(nil)); len(got) != 1 || got[0] != "TypeError: x is undefined" {
		t.Fatalf("a stack trace: %q", got)
	}
	if got := lastLines("", newScrubber(nil)); len(got) != 0 {
		t.Fatalf("no output: %q", got)
	}
	if got := lastLines(strings.Repeat("ü", 400), newScrubber(nil)); utf8.RuneCountInString(got[0]) != 300 || !utf8.ValidString(got[0]) {
		t.Fatalf("a long line: %q", got)
	}
}

// TestBudgetText: the patterns for usage limits see the same text as before
// secrets were hidden, while the last lines of a record never show a secret,
// not even its start where the line was cut.
func TestBudgetText(t *testing.T) {
	secret := "sk-ant-api03-budgettext-0123456789"
	t.Setenv("NIGHTAGENT_TEST_API_KEY", secret)
	first := strings.Repeat("x", 400) + " " + secret + " Usage limit reached"
	second := strings.Repeat("y", diagnosticLineSize-4) + secret
	script := fmt.Sprintf("printf '%%s\\n%%s\\n' '%s' '%s' >&2; exit 1", first, second)
	s := testSettings(t, nil)
	o := execute(context.Background(), []string{"sh", "-c", script}, s.path("."), os.Environ(), func(string) {}, func(string) {})
	if !isBudget(s, o) {
		t.Fatalf("not seen as a usage limit: %+v", o.err)
	}
	if want := first + "\n" + second[:diagnosticLineSize]; o.diagnostics != want {
		t.Fatalf("the patterns see other text than before:\n%.80q", o.diagnostics)
	}
	lines := strings.Join(lastLines(o.hidden, events.scrubber()), "\n")
	if strings.Contains(o.hidden, secret[:4]) || strings.Contains(lines, secret[:4]) || !strings.Contains(o.hidden, hidden) {
		t.Fatalf("a secret in the last lines: %.80q", lines)
	}
}

// TestHarnessTestHidesSecrets: the last lines of a failed harness test show
// [hidden] where its output had a secret: a report token near character 299 of
// a line, and a private key whose first line is no longer among the last lines.
func TestHarnessTestHidesSecrets(t *testing.T) {
	token := "night-report-token-0123456789"
	for name, output := range map[string]string{
		"a token near character 299": strings.Repeat("x", 290) + " " + token + " was refused\n",
		"a key that began earlier":   "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC\n", 12),
	} {
		t.Run(name, func(t *testing.T) {
			got := captureEvents(t)
			dir := t.TempDir()
			write(t, filepath.Join(dir, "output"), output)
			script := filepath.Join(dir, "broken-harness")
			must(t, os.WriteFile(script, []byte("#!/bin/sh\ncat \"$(dirname \"$0\")/output\" >&2\nexit 3\n"), 0700))
			s := testSettings(t, func(c config) {
				c["report"]["url"] = ""
				c["report"]["token"] = token
				c["harness"]["command"] = []string{script, "{prompt}"}
			})
			e := engineFor(t, s)
			defer e.close()
			request := httptest.NewRequest("POST", "/api/test/harness", strings.NewReader("{}"))
			request.Header.Set("Content-Type", "application/json")
			e.handler().ServeHTTP(httptest.NewRecorder(), request)
			failed := got.named("harness.test_failed")
			if len(failed) != 1 {
				t.Fatalf("failed: %+v", failed)
			}
			lines := strings.Join(textList(failed[0].Data["last_lines"]), "\n")
			if !strings.Contains(lines, hidden) || strings.Contains(lines, token[:8]) || strings.Contains(lines, "MIIEvQIB") {
				t.Fatalf("last_lines: %q", lines)
			}
		})
	}
}
