package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

type standinClaudeLine struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	IsError   bool   `json:"is_error"`
	Message   struct {
		Content []struct {
			Type      string            `json:"type"`
			ID        string            `json:"id"`
			Name      string            `json:"name"`
			Input     map[string]string `json:"input"`
			ToolUseID string            `json:"tool_use_id"`
			Content   string            `json:"content"`
			IsError   *bool             `json:"is_error"`
		} `json:"content"`
	} `json:"message"`
}

// standinTool is one tool call of fake-claude and its result, as a test
// expects them.
type standinTool struct {
	id, command, result string
	failed              bool
}

func TestFakeClaudeTools(t *testing.T) {
	binary := standinBinary(t, "fake-claude")
	cases := []struct {
		prompt string
		tools  []standinTool
		exit   int
	}{
		{"[TOOL:npm test] [TOOLFAIL:npm run lint] done", []standinTool{
			{"toolu_fake_1", "npm test", "fake output of npm test", false},
			{"toolu_fake_2", "npm run lint", "Exit code 1\nfake error of npm run lint", true},
		}, 0},
		{"[TOOLFAIL:make] [FAIL]", []standinTool{{"toolu_fake_1", "make", "Exit code 1\nfake error of make", true}}, 2},
		{"No tools here.", nil, 0},
	}
	for _, c := range cases {
		cmd := exec.Command(binary, "-p", c.prompt)
		cmd.Env = append(os.Environ(), "FAKE_CLAUDE_STATE="+t.TempDir())
		output, err := cmd.Output()
		if cmd.ProcessState == nil {
			t.Fatalf("%q: %v", c.prompt, err)
		}
		if code := cmd.ProcessState.ExitCode(); code != c.exit {
			t.Fatalf("%q: exit %d (%v), want %d", c.prompt, code, err, c.exit)
		}
		var lines []standinClaudeLine
		for _, raw := range strings.Split(strings.TrimSpace(string(output)), "\n") {
			var line standinClaudeLine
			if err := json.Unmarshal([]byte(raw), &line); err != nil {
				t.Fatalf("%q: line %q: %v", c.prompt, raw, err)
			}
			if line.SessionID == "" || (len(lines) > 0 && line.SessionID != lines[0].SessionID) {
				t.Fatalf("%q: session of %q", c.prompt, raw)
			}
			lines = append(lines, line)
		}
		var tools []standinTool
		for i, line := range lines {
			if len(line.Message.Content) != 1 || line.Message.Content[0].Type != "tool_use" {
				continue
			}
			use := line.Message.Content[0]
			if line.Type != "assistant" || use.Name != "Bash" || use.Input["description"] != "Run "+use.Input["command"] || i+1 == len(lines) {
				t.Fatalf("%q: tool use %+v", c.prompt, line)
			}
			result := lines[i+1]
			if result.Type != "user" || len(result.Message.Content) != 1 || result.Message.Content[0].Type != "tool_result" || result.Message.Content[0].ToolUseID != use.ID || result.Message.Content[0].IsError == nil {
				t.Fatalf("%q: tool result %+v", c.prompt, result)
			}
			tools = append(tools, standinTool{use.ID, use.Input["command"], result.Message.Content[0].Content, *result.Message.Content[0].IsError})
		}
		if !reflect.DeepEqual(tools, c.tools) {
			t.Fatalf("%q: tools %+v, want %+v", c.prompt, tools, c.tools)
		}
		last := lines[len(lines)-1]
		if last.Type != "result" || last.IsError != (c.exit != 0) || (c.exit == 0 && last.Subtype != "success") {
			t.Fatalf("%q: last line %+v", c.prompt, last)
		}
	}
}
