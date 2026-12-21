package main

import (
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// toolSampleLine has the parts of a line of the four harnesses that make or
// answer a tool call.
type toolSampleLine struct {
	Type    string `json:"type"`
	Message struct {
		Role    string `json:"role"`
		Content json.RawMessage
		IsError bool `json:"isError"`
	} `json:"message"`
	Item struct {
		Type     string `json:"type"`
		Command  string `json:"command"`
		ExitCode *int   `json:"exit_code"`
		Status   string `json:"status"`
	} `json:"item"`
	Data struct {
		ToolCallID   string `json:"toolCallId"`
		ToolRequests []struct {
			ToolCallID string            `json:"toolCallId"`
			Arguments  map[string]string `json:"arguments"`
		} `json:"toolRequests"`
		Result json.RawMessage `json:"result"`
	} `json:"data"`
	ToolCallID string `json:"toolCallId"`
	IsError    bool   `json:"isError"`
}

// toolSampleCalls reads the commands of a tools sample and whether each worked.
func toolSampleCalls(t *testing.T, harness string, lines []string) map[string]bool {
	commands, worked := map[string]string{}, map[string]bool{}
	for _, raw := range lines {
		var line toolSampleLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("%s: %v", harness, err)
		}
		var parts []struct {
			Type      string            `json:"type"`
			ID        string            `json:"id"`
			Input     map[string]string `json:"input"`
			Arguments map[string]string `json:"arguments"`
			ToolUseID string            `json:"tool_use_id"`
			IsError   bool              `json:"is_error"`
		}
		json.Unmarshal(line.Message.Content, &parts)
		for _, part := range parts {
			switch part.Type {
			case "tool_use":
				commands[part.ID] = part.Input["command"]
			case "toolCall":
				commands[part.ID] = part.Arguments["command"]
			case "tool_result":
				worked[commands[part.ToolUseID]] = !part.IsError
			}
		}
		switch {
		case line.Type == "item.completed" && line.Item.Type == "command_execution":
			command := strings.TrimSuffix(strings.TrimPrefix(line.Item.Command, "/bin/bash -lc '"), "'")
			worked[command] = line.Item.ExitCode != nil && *line.Item.ExitCode == 0 && line.Item.Status == "completed"
		case line.Type == "assistant.message":
			for _, request := range line.Data.ToolRequests {
				commands[request.ToolCallID] = request.Arguments["command"]
			}
		case line.Type == "tool.execution_complete":
			// success stays true; only the end of the content tells.
			var result struct{ Content string }
			json.Unmarshal(line.Data.Result, &result)
			worked[commands[line.Data.ToolCallID]] = strings.HasSuffix(result.Content, " completed with exit code 0>")
		case line.Type == "tool_execution_end":
			worked[commands[line.ToolCallID]] = !line.IsError
		}
	}
	return worked
}

// privateText finds a name, home folder or address in a sample.
var privateText = []*regexp.Regexp{
	regexp.MustCompile(`/Users/|/root/|/home/[^/"]*`),
	regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+\.[A-Za-z.]{2,}`),
	regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`),
	regexp.MustCompile(`https?://`),
}

// holdsAccount says whether a text holds a trace of the account that runs the
// test: its home folder or its user name as a part of a path, or its full name
// whole. Single words of a name are not searched, because an account named
// agent or Test User would find them in any sample (review 2, docs-12).
func holdsAccount(text string, account *user.User) bool {
	if home := strings.TrimRight(account.HomeDir, "/"); home != "" && strings.Contains(text, home) {
		return true
	}
	if account.Username != "" && strings.Contains(text, "/"+account.Username+"/") {
		return true
	}
	name := strings.Join(strings.Fields(account.Name), " ")
	return strings.Contains(name, " ") && regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(name)+`\b`).MatchString(text)
}

// TestToolSamplesAccount: the search for the account finds only its traces,
// whatever the account is called.
func TestToolSamplesAccount(t *testing.T) {
	samples := ""
	for _, harness := range []string{"claude", "codex", "copilot", "pi"} {
		content, err := os.ReadFile(filepath.Join("testdata", "harness", harness+"-tools.jsonl"))
		must(t, err)
		samples += string(content)
	}
	for _, account := range []*user.User{
		{Username: "agent", HomeDir: "/home/agent", Name: "Test Model User"},
		{Username: "claude", HomeDir: "/Users/claude", Name: "Claude"},
		{Username: "user", HomeDir: "/var/lib/user", Name: "Tool User"},
	} {
		if holdsAccount(samples, account) {
			t.Errorf("the samples hold account %+v", *account)
		}
		for _, trace := range []string{account.HomeDir + "/repo", "cd /srv/" + account.Username + "/x", "by " + strings.ToLower(account.Name) + "."} {
			if !holdsAccount(trace, account) && (strings.Contains(account.Name, " ") || !strings.HasPrefix(trace, "by ")) {
				t.Errorf("%q is not seen as account %+v", trace, *account)
			}
		}
	}
}

func TestToolSamples(t *testing.T) {
	account, err := user.Current()
	if err != nil {
		account = &user.User{}
	}
	for _, harness := range []string{"claude", "codex", "copilot", "pi"} {
		content, err := os.ReadFile(filepath.Join("testdata", "harness", harness+"-tools.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		text := string(content)
		worked := toolSampleCalls(t, harness, strings.Split(strings.TrimSpace(text), "\n"))
		if want := map[string]bool{"echo tools-ok": true, "ls /no-such-folder": false}; !reflect.DeepEqual(worked, want) {
			t.Errorf("%s: commands %v, want %v", harness, worked, want)
		}
		for _, pattern := range privateText {
			for _, found := range pattern.FindAllString(text, -1) {
				if found != "/home/night" {
					t.Errorf("%s holds %q", harness, found)
				}
			}
		}
		if holdsAccount(text, account) {
			t.Errorf("%s holds the name of this account", harness)
		}
	}
}
