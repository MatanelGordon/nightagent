package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The short form of the four harnesses: every line of the twelve samples in
// testdata/harness gives the rows of events.md section 9, written here as
// event and text.

// logDigestTestParts digests a text as the lines of one step log.
func logDigestTestParts(text string) []logDigestPart {
	d := logDigestOpen(0, newScrubber(nil))
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	var parts []logDigestPart
	for i, line := range lines {
		var next []byte
		if i+1 < len(lines) {
			next = []byte(lines[i+1])
		}
		parts = append(parts, d.line([]byte(line), next)...)
	}
	return parts
}

// logDigestTestRows are the rows of a text as "event text".
func logDigestTestRows(text string) []string {
	var rows []string
	for _, p := range logDigestTestParts(text) {
		rows = append(rows, p.event.Name+" "+p.message)
	}
	return rows
}

// logDigestTestWant are the rows of each sample.
var logDigestTestWant = map[string][]string{
	"claude.jsonl": {
		"session.started Session opened with mock-model",
		"session.said ## Summary Mock answer from mock-model with 1 task turns.",
		"session.finished Finished after 1 turn, 139 ms",
	},
	"claude-tools.jsonl": {
		"session.started Session opened with mock-model",
		"session.tool_called Bash: echo tools-ok",
		"session.other rate_limit_event",
		"session.tool_result Bash: tools-ok",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.finished Finished after 2 turns, 302 ms",
		"session.started Session opened with mock-model",
		"session.tool_called Bash: ls /no-such-folder",
		"session.other rate_limit_event",
		"session.tool_failed Bash failed (exit 2): ls /no-such-folder",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.finished Finished after 2 turns, 176 ms",
	},
	"claude-limit.jsonl": {
		"session.started Session opened with mock-model",
		"session.failed Failed: success You've hit your 5-hour limit · resets 9:58pm (Asia/Jerusalem) 429 \"usage_limit_reached\"",
	},
	"codex.jsonl": {
		"session.started Session opened",
		"session.problem Model metadata for `mock-model` not found. Defaulting to fallback metadata; this can degrade performance and cause issues.",
		"session.other turn.started",
		"session.said ## Summary Mock answer from mock-model with 1 task turns.",
		"session.finished Finished",
	},
	"codex-tools.jsonl": {
		"session.started Session opened",
		"session.problem Model metadata for `mock-model` not found. Defaulting to fallback metadata; this can degrade performance and cause issues.",
		"session.other turn.started",
		"session.tool_called shell: echo tools-ok",
		"session.tool_result shell: tools-ok",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.finished Finished",
		"session.started Session opened",
		"session.problem Model metadata for `mock-model` not found. Defaulting to fallback metadata; this can degrade performance and cause issues.",
		"session.other turn.started",
		"session.tool_called shell: ls /no-such-folder",
		"session.tool_failed shell failed (exit 2): ls /no-such-folder",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.finished Finished",
	},
	"codex-limit.jsonl": {
		"session.started Session opened",
		"session.problem Model metadata for `mock-model` not found. Defaulting to fallback metadata; this can degrade performance and cause issues.",
		"session.other turn.started",
		"session.problem exceeded retry limit, last status: 429 Too Many Requests. Try again later. If this keeps happening, check your provider's rate limits.",
		"session.failed Failed: exceeded retry limit, last status: 429 Too Many Requests. Try again later. If this keeps happening, check your provider's rate limits.",
	},
	"copilot.jsonl": {
		"session.started Session opened with mock-model",
		"session.other user.message",
		"session.other assistant.turn_start",
		"session.said ## Summary Mock answer from mock-model with 1 task turns.",
		"session.other assistant.turn_end",
		"session.finished Finished",
	},
	"copilot-tools.jsonl": {
		"session.started Session opened with mock-model",
		"session.other instruction.update",
		"session.other user.message",
		"session.other assistant.turn_start",
		"session.tool_called bash: echo tools-ok",
		"session.tool_result bash: tools-ok",
		"session.other assistant.turn_end",
		"session.other assistant.turn_start",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.other assistant.turn_end",
		"session.other session.usage_checkpoint",
		"session.finished Finished after 198 ms",
		"session.started Session opened with mock-model",
		"session.other instruction.update",
		"session.other user.message",
		"session.other assistant.turn_start",
		"session.tool_called bash: ls /no-such-folder",
		"session.tool_failed bash failed (exit 2): ls /no-such-folder",
		"session.other assistant.turn_end",
		"session.other assistant.turn_start",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.other assistant.turn_end",
		"session.other session.usage_checkpoint",
		"session.finished Finished after 624 ms",
	},
	"copilot-limit.jsonl": {
		"session.problem Failed to get response from the AI model; retried 5 times (total retry wait time: 57.73 seconds) Last error: 429 Mock usage limit reached",
		"session.failed Failed: Failed to get response from the AI model; retried 5 times (total retry wait time: 57.73 seconds) Last error: 429 Mock usage limit reached \"rate_limit\" \"rate_limit_exceeded\" 429",
	},
	"pi.jsonl": {
		"session.started Session opened",
		"session.other agent_start",
		"session.other message_end system",
		"session.other message_end user",
		"session.said ## Summary Mock answer from mock-model with 1 task turns.",
		"session.finished Finished",
	},
	"pi-tools.jsonl": {
		"session.started Session opened",
		"session.other agent_start",
		"session.other turn_start",
		"session.other message_end system",
		"session.other message_end user",
		"session.tool_called bash: echo tools-ok",
		"session.tool_result bash: tools-ok",
		"session.other turn_start",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.finished Finished",
		"session.other agent_settled",
		"session.started Session opened",
		"session.other agent_start",
		"session.other turn_start",
		"session.other message_end system",
		"session.other message_end user",
		"session.tool_called bash: ls /no-such-folder",
		"session.tool_failed bash failed (exit 2): ls /no-such-folder",
		"session.other turn_start",
		"session.said ## Summary Mock answer from mock-model with 0 task turns.",
		"session.finished Finished",
		"session.other agent_settled",
	},
	"pi-limit.jsonl": {
		"session.started Session opened",
		"session.other agent_start",
		"session.other message_end system",
		"session.other message_end user",
		"session.problem 429: {\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\",\"message\":\"Mock usage limit reached\"}",
		"session.other auto_retry_start",
		"session.other agent_start",
		"session.problem 429: {\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\",\"message\":\"Mock usage limit reached\"}",
		"session.other auto_retry_start",
		"session.other agent_start",
		"session.problem 429: {\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\",\"message\":\"Mock usage limit reached\"}",
		"session.other auto_retry_start",
		"session.other agent_start",
		"session.problem 429: {\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\",\"message\":\"Mock usage limit reached\"}",
		"session.failed Failed: 429: {\"type\":\"rate_limit_error\",\"code\":\"rate_limit_exceeded\",\"message\":\"Mock usage limit reached\"}",
		"session.other auto_retry_end",
	},
}

func TestLogDigest(t *testing.T) {
	for name, want := range logDigestTestWant {
		t.Run(name, func(t *testing.T) {
			parts := logDigestTestParts(recorded(t, name))
			if got := logDigestTestRows(recorded(t, name)); !reflect.DeepEqual(got, want) {
				t.Fatalf("rows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			for _, p := range parts {
				if _, ok := p.data["attempt"]; !ok {
					t.Errorf("%s has no attempt", p.event.Name)
				}
				if len([]rune(p.message)) > logDigestMessage || strings.Contains(p.message, "\n") {
					t.Errorf("the text of %s is not one line of %d characters: %q", p.event.Name, logDigestMessage, p.message)
				}
				for key := range p.data {
					if !p.event.has(key) {
						t.Errorf("%s has the field %s, which its event does not know", p.event.Name, key)
					}
				}
			}
		})
	}
	t.Run("each failed tool names its command and its exit code", func(t *testing.T) {
		for _, name := range []string{"claude-tools.jsonl", "codex-tools.jsonl", "copilot-tools.jsonl", "pi-tools.jsonl"} {
			failed, worked := 0, 0
			for _, p := range logDigestTestParts(recorded(t, name)) {
				switch p.event {
				case sessionToolFailed:
					failed++
					if p.data["input"] != "ls /no-such-folder" || p.data["exit_code"] != 2 || !strings.Contains(p.data["output"].(string), "No such file or directory") || !strings.Contains(p.full, "/no-such-folder") {
						t.Errorf("%s: the failed tool is %q %v", name, p.message, p.data)
					}
				case sessionToolResult:
					worked++
					if !strings.HasPrefix(p.data["output"].(string), "tools-ok") || p.data["call"] != "call-1" && p.data["call"] != "item_1" {
						t.Errorf("%s: the result is %q %v", name, p.message, p.data)
					}
				}
			}
			if failed != 1 || worked != 1 {
				t.Errorf("%s: %d failed and %d results", name, failed, worked)
			}
		}
	})
	t.Run("two calls in one line are two rows", func(t *testing.T) {
		for _, line := range []string{
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Two at once"},{"type":"tool_use","id":"a","name":"Bash","input":{"command":"make test"}},{"type":"tool_use","id":"b","name":"Read","input":{"file_path":"/w/go.mod"}}]}}`,
			`{"type":"assistant.message","data":{"content":"Two at once","toolRequests":[{"toolCallId":"a","name":"bash","arguments":{"command":"make test"}},{"toolCallId":"b","name":"view","arguments":{"path":"/w/go.mod"}}]}}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"Two at once"},{"type":"toolCall","id":"a","name":"bash","arguments":{"command":"make test"}},{"type":"toolCall","id":"b","name":"read","arguments":{"path":"/w/go.mod"}}],"stopReason":"toolUse"}}`,
		} {
			parts := logDigestTestParts(line)
			if len(parts) != 3 || parts[1].event != sessionToolCalled || parts[2].event != sessionToolCalled || !strings.HasSuffix(parts[1].message, ": make test") || !strings.HasSuffix(parts[2].message, ": /w/go.mod") || parts[1].part == parts[2].part {
				t.Errorf("%.40s gave %v", line, logDigestTestRows(line))
			}
		}
	})
	t.Run("a lone result gets its call row", func(t *testing.T) {
		for line, want := range map[string][]string{
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x","content":"Exit code 1\nboom","is_error":true}]}}`:                                               {"session.tool_called tool: (the call is not in the part of the log that was read)", "session.tool_failed tool failed (exit 1)"},
			`{"type":"item.completed","item":{"id":"item_7","type":"command_execution","command":"/bin/bash -lc 'go vet'","aggregated_output":"ok\n","exit_code":0,"status":"completed"}}`: {"session.tool_called shell: go vet", "session.tool_result shell: ok"},
			`{"type":"tool_execution_end","toolCallId":"y","toolName":"bash","result":{"content":[{"type":"text","text":"done"}]},"isError":false}`:                                        {"session.tool_called bash: (the call is not in the part of the log that was read)", "session.tool_result bash: done"},
		} {
			parts := logDigestTestParts(line)
			if got := logDigestTestRows(line); !reflect.DeepEqual(got, want) || parts[0].part != logDigestLonePart || parts[1].part != 0 {
				t.Errorf("%.40s gave %q", line, got)
			}
		}
	})
	t.Run("lines that are not of a harness", func(t *testing.T) {
		text := strings.Join([]string{
			"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)",
			"Plain text of a harness without JSON",
			"[stderr] npm WARN deprecated",
			`{"type":"something.new","subtype":"later"}`,
			`{"answer":42}`,
			`{"type":"ping","ephemeral":true}`,
			"[NightAgent] the harness reported: tests failed",
			"[NightAgent] attempt at 2026-12-18T17:05:00+02:00 (resuming: true)",
			"[NightAgent] " + logDigestLost,
		}, "\n")
		want := []string{
			"session.attempt Attempt 1 began, with a new session",
			"session.output Plain text of a harness without JSON",
			"session.stderr npm WARN deprecated",
			"session.other something.new later",
			`session.output {"answer":42}`,
			"session.note the harness reported: tests failed",
			"session.attempt Attempt 2 began, continuing the session",
			"session.note " + logDigestLost,
		}
		if got := logDigestTestRows(text); !reflect.DeepEqual(got, want) {
			t.Fatalf("rows\n%s", strings.Join(got, "\n"))
		}
		if parts := logDigestTestParts(text); parts[len(parts)-1].data["attempt"] != 2 {
			t.Errorf("the attempt of the last row is %v", parts[len(parts)-1].data["attempt"])
		}
	})
	t.Run("texts are one line, fields stay short", func(t *testing.T) {
		long := strings.Repeat("word ", 5000)
		line := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"` + long + `"}}]}}` + "\n" +
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"` + long + `\nthe end","is_error":true}]}}`
		for _, p := range logDigestTestParts(line) {
			if len([]rune(p.message)) > logDigestMessage {
				t.Errorf("%s has a text of %d characters", p.event.Name, len([]rune(p.message)))
			}
			encoded := 0
			for key, value := range p.data {
				if text, ok := value.(string); ok {
					encoded += len([]rune(key)) + len([]rune(text))
				}
			}
			if encoded > logDigestFields {
				t.Errorf("%s has fields of %d characters", p.event.Name, encoded)
			}
			if p.event == sessionToolFailed && !strings.HasSuffix(p.data["output"].(string), "the end") {
				t.Errorf("the output keeps its start: %.60q", p.data["output"])
			}
		}
	})
}

// TestLogDigestFailure gives a failed session the reason that the step itself
// got: the same harnessOutput sees every line of the attempt, as in execute.
func TestLogDigestFailure(t *testing.T) {
	for _, c := range []struct{ name, stdout, stderr, code string }{
		{"claude limit", recorded(t, "claude-limit.jsonl"), "", "1"},
		{"codex limit", recorded(t, "codex-limit.jsonl"), "", "1"},
		{"copilot limit", recorded(t, "copilot-limit.jsonl"), "", "1"},
		{"pi limit with exit code 0", recorded(t, "pi-limit.jsonl"), "", "0"},
		{"copilot with only an exit code", `{"type":"result","sessionId":"c","exitCode":1}`, "", "1"},
		{"copilot names the reason before its exit code", `{"type":"session.start","data":{"sessionId":"c"}}` + "\n" + `{"type":"session.error","data":{"message":"429 rate limit"}}` + "\n" + `{"type":"assistant.message","data":{"content":"Back"}}` + "\n" + `{"type":"result","sessionId":"c","exitCode":1}`, "", "1"},
		{"claude leaves the reason to stderr", `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"s"}`, "Usage limit reached\n", "1"},
		{"claude stops at the user's own spending cap", `{"type":"result","subtype":"error_max_budget_usd","is_error":true,"session_id":"s","errors":["Reached maximum budget ($0.5)"]}`, "", "1"},
		{"codex reconnects and then fails", `{"type":"thread.started","thread_id":"t"}` + "\n" + `{"type":"error","message":"Reconnecting after 429"}` + "\n" + `{"type":"turn.failed","error":{"message":"context window exceeded"}}`, "429, retrying\n", "1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			want := attemptError(replay(t, c.stdout, c.stderr, c.code))
			// The step log as the runner writes it: its own line, the output, then the error output.
			log := "[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)\n" + strings.TrimSuffix(c.stdout, "\n") + "\n"
			for _, line := range strings.Split(strings.TrimSuffix(c.stderr, "\n"), "\n") {
				if line != "" {
					log += "[stderr] " + line + "\n"
				}
			}
			var failed []logDigestPart
			for _, p := range logDigestTestParts(log) {
				if p.event == sessionFailed {
					failed = append(failed, p)
				}
			}
			if want == "" || len(failed) != 1 || failed[0].full != want || failed[0].message != logDigestOneLine("Failed: "+want, logDigestMessage) {
				t.Fatalf("the step got %q, the rows %+v", want, failed)
			}
		})
	}
}

// TestLogDigestSpeed reads a session of 42 MB, the largest one measured, with
// its times, from the disk to the rows of a range. The target is 40 MB/s, about
// 1 s; the test allows twice that, 21 MB/s, for a machine that is busy with
// other work. It measured 55 to 75 MB/s.
func TestLogDigestSpeed(t *testing.T) {
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
	block := strings.Split(strings.TrimSuffix(recorded(t, "claude-tools.jsonl"), "\n"), "\n")
	output := strings.Repeat(`ok   \tnightagent/internal/package\t0.512s\n`, 12000)
	big := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"` + output + `","is_error":false}]}}`
	var lines []string
	var times []int64
	size := 0
	for size < 42<<20 {
		for _, line := range append(block, big) {
			lines = append(lines, line)
			times = append(times, logReadTestDay.Add(time.Duration(len(lines))*time.Millisecond).UnixMilli())
			size += len(line) + 1
		}
	}
	logReadTestSession(t, s, at, lines, times, time.Time{})
	started := time.Now()
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{at}})
	took := time.Since(started)
	if len(rows) < len(lines) {
		t.Fatalf("%d rows of %d lines", len(rows), len(lines))
	}
	if took > logDigestTestSlower*2*time.Second {
		t.Fatalf("%d MB took %v", size>>20, took)
	}
	t.Logf("a session of %.1f MB in %v: %.0f MB/s", float64(size)/(1<<20), took.Round(time.Millisecond), float64(size)/(1<<20)/took.Seconds())
}

// TestLogDigestShapes are the shapes of section 9 that the samples do not
// have: thinking, compaction, other tools, a rejected rate limit, and lines a
// harness may write that the digest gives as session.other.
func TestLogDigestShapes(t *testing.T) {
	for name, c := range map[string]struct {
		lines []string
		want  []string
	}{
		"claude": {[]string{
			`{"type":"system","subtype":"compact_boundary"}`,
			`{"type":"system","subtype":"hook_started"}`,
			`{"type":"assistant","message":{"model":"m","content":[{"type":"thinking","thinking":"Let me think"},{"type":"redacted_thinking"},{"type":"tool_use","id":"g","name":"Grep","input":{"pattern":"TODO","path":"src"}}]}}`,
			`{"type":"user","message":{"content":"a prompt as text"}}`,
			`{"type":"user","message":{"content":[{"type":"text","text":"x"},{"type":"tool_result","tool_use_id":"g","content":[{"type":"text","text":"src/a.go"}]}]}}`,
			`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}`,
			`{"type":"result","subtype":"error_during_execution","is_error":true,"num_turns":1,"duration_ms":61000}`,
		}, []string{
			"session.compacted The harness shortened its context",
			"session.other system hook_started",
			"session.thought Let me think",
			"session.other assistant redacted_thinking",
			"session.tool_called Grep: TODO",
			"session.other user",
			"session.tool_result Grep: src/a.go",
			"session.problem Rate limit: rejected",
			"session.failed Failed: the harness reported: error_during_execution",
		}},
		"codex": {[]string{
			`{"type":"thread.started","thread_id":"t"}`,
			`{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"**Plan**"}}`,
			`{"type":"item.started","item":{"id":"item_1","type":"mcp_tool_call","server":"docs","tool":"search","arguments":{"query":"retry"}}}`,
			`{"type":"item.completed","item":{"id":"item_1","type":"mcp_tool_call","server":"docs","tool":"search","status":"failed","error":{"message":"server gone"}}}`,
			`{"type":"item.started","item":{"id":"item_2","type":"web_search","query":"go 1.21 slices"}}`,
			`{"type":"item.started","item":{"id":"item_3","type":"command_execution","command":"go test ./...","status":"in_progress"}}`,
			`{"type":"item.started","item":{"id":"item_4","type":"todo_list"}}`,
			`{"type":"item.completed","item":{"id":"item_4","type":"todo_list"}}`,
		}, []string{
			"session.started Session opened",
			"session.thought **Plan**",
			"session.tool_called docs.search: retry",
			"session.tool_failed docs.search failed: retry",
			"session.tool_called web_search: go 1.21 slices",
			"session.tool_called shell: go test ./...",
			"session.other item.started",
			"session.other item.completed",
		}},
		"copilot": {[]string{
			`{"type":"session.resume","data":{"selectedModel":"gpt"}}`,
			`{"type":"assistant.message","data":{"content":"","reasoningText":"Thinking first"}}`,
			`{"type":"assistant.message","data":{"content":""}}`,
			`{"type":"tool.execution_start","data":{"toolCallId":"v","toolName":"view","arguments":{"path":"a.go"}}}`,
			`{"type":"tool.execution_complete","data":{"toolCallId":"v","success":false,"error":{"message":"no such file"}}}`,
			`{"type":"session.compaction_complete","data":{}}`,
		}, []string{
			"session.started Session continued with gpt",
			"session.thought Thinking first",
			"session.other assistant.message",
			"session.tool_called view: a.go",
			"session.tool_failed view failed: a.go",
			"session.compacted The harness shortened its context",
		}},
		"pi": {[]string{
			`{"type":"session","version":3,"id":"p"}`,
			`{"type":"message_end","message":{"role":"assistant","model":"q","content":[{"type":"thinking","thinking":"Hmm"},{"type":"toolCall","id":"r","name":"read","arguments":{"path":"a.go"}}],"stopReason":"toolUse"}}`,
			`{"type":"message_end","message":{"role":"toolResult","toolCallId":"r","toolName":"read","content":[{"type":"text","text":"package main"}],"isError":false,"durationMs":3}}`,
			`{"type":"auto_compaction_end"}`,
			`{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"aborted"}}`,
			`{"type":"agent_end"}`,
		}, []string{
			"session.started Session opened",
			"session.thought Hmm",
			"session.tool_called read: a.go",
			"session.tool_result read: package main",
			"session.compacted The harness shortened its context",
			"session.problem aborted",
			"session.failed Failed: the harness reported: aborted",
		}},
	} {
		if got := logDigestTestRows(strings.Join(c.lines, "\n")); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(c.want, "\n"))
		}
	}
	for raw, want := range map[string]string{
		`"plain"`:                          "plain",
		`[1,2]`:                            "[1,2]",
		`{"b":1,"z":"first text","a":"x"}`: "first text",
		`{"n":1}`:                          `{"n":1}`,
		`{"path":"a.go","command":"ls"}`:   "ls",
	} {
		if got := logDigestArgument(json.RawMessage(raw)); got != want {
			t.Errorf("the argument of %s is %q", raw, got)
		}
	}
	if got := logDigestDuration(3*60*1000 + 4000); got != "3 min 4 s" {
		t.Errorf("a duration is %q", got)
	}
}
