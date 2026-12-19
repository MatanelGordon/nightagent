package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// The lines of the four harnesses, as the samples in testdata/harness show
// them (.plan/app-logs/gates/record-tools.md says how they were recorded).

// logDigestClaudePart is a part of the content of a Claude Code message.
type logDigestClaudePart struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type logDigestClaudeMessage struct {
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
}

func (d *logDigest) claudeSystem(l *logDigestLine) []logDigestPart {
	switch l.Subtype {
	case "init":
		return d.started("opened", l.Model)
	case "compact_boundary":
		return d.compacted(l)
	}
	return []logDigestPart{d.other(l)}
}

func logDigestClaudeParts(raw json.RawMessage) (logDigestClaudeMessage, []logDigestClaudePart) {
	var message logDigestClaudeMessage
	var parts []logDigestClaudePart
	json.Unmarshal(raw, &message)
	json.Unmarshal(message.Content, &parts)
	return message, parts
}

func (d *logDigest) claudeAssistant(l *logDigestLine) []logDigestPart {
	message, parts := logDigestClaudeParts(l.Message)
	if message.Model != "" {
		d.model = message.Model
	}
	var rows []logDigestPart
	for i, part := range parts {
		switch part.Type {
		case "text":
			rows = append(rows, d.part(i, sessionSaid, d.text(part.Text), nil, part.Text))
		case "thinking":
			rows = append(rows, d.part(i, sessionThought, d.text(part.Thinking), nil, part.Thinking))
		case "tool_use":
			rows = append(rows, d.called(i, part.ID, part.Name, d.argument(part.Input)))
		default:
			rows = append(rows, d.linePart(i, sessionOther, d.text("assistant "+part.Type), l))
		}
	}
	return rows
}

// logDigestClaudeExit reads "Exit code 2" at the start of a failed result of Bash.
var logDigestClaudeExit = regexp.MustCompile(`^(?:Error: )?Exit code (\d+)`)

func (d *logDigest) claudeUser(l *logDigestLine) []logDigestPart {
	_, parts := logDigestClaudeParts(l.Message)
	var rows []logDigestPart
	for i, part := range parts {
		if part.Type != "tool_result" {
			continue
		}
		r := logDigestResult{id: part.ToolUseID, output: logDigestContent(part.Content), failed: part.IsError}
		if match := logDigestClaudeExit.FindStringSubmatch(r.output); match != nil {
			code, _ := strconv.Atoi(match[1])
			r.exit = &code
		}
		rows = append(rows, d.toolDone(i, r)...)
	}
	if len(rows) == 0 {
		return []logDigestPart{d.other(l)}
	}
	return rows
}

// logDigestContent is the text of a content that is a string or a list of parts.
func logDigestContent(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct{ Type, Text string }
	json.Unmarshal(raw, &parts)
	var texts []string
	for _, part := range parts {
		if part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// turnResult is the end of a turn: Claude Code's, or Copilot's with its exit code.
func (d *logDigest) turnResult(l *logDigestLine) []logDigestPart {
	if l.ExitCode != nil {
		var usage struct {
			Duration *int64 `json:"sessionDurationMs"`
		}
		json.Unmarshal(l.Usage, &usage)
		return d.ended(*l.ExitCode != 0, l.ExitCode, fields{"duration_ms": logDigestInt(usage.Duration)})
	}
	f := fields{"duration_ms": logDigestInt(l.Duration)}
	if l.Turns != nil {
		f["turns"] = *l.Turns
	}
	if l.Cost != nil {
		f["cost_usd"] = *l.Cost
	}
	var usage struct {
		Input   *int64 `json:"input_tokens"`
		Created int64  `json:"cache_creation_input_tokens"`
		Read    int64  `json:"cache_read_input_tokens"`
		Output  *int64 `json:"output_tokens"`
	}
	if json.Unmarshal(l.Usage, &usage) == nil && usage.Input != nil {
		f["prompt_tokens"], f["completion_tokens"] = *usage.Input+usage.Created+usage.Read, logDigestInt(usage.Output)
	}
	return d.ended(l.IsError || strings.HasPrefix(l.Subtype, "error"), nil, f)
}

func (d *logDigest) claudeRateLimit(l *logDigestLine) []logDigestPart {
	if l.RateLimit == nil || l.RateLimit.Status == "allowed" {
		return []logDigestPart{d.other(l)}
	}
	return []logDigestPart{d.linePart(0, sessionProblem, d.text("Rate limit: "+l.RateLimit.Status), l)}
}

// logDigestCodexItem is an item of Codex.
type logDigestCodexItem struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Message   string          `json:"message"`
	Command   string          `json:"command"`
	Output    string          `json:"aggregated_output"`
	ExitCode  *int            `json:"exit_code"`
	Status    string          `json:"status"`
	Server    string          `json:"server"`
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
	Result    json.RawMessage `json:"result"`
	Error     json.RawMessage `json:"error"`
	Query     string          `json:"query"`
	Changes   []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"`
}

// logDigestCodexShell reads the command inside Codex's /bin/bash -lc '…'.
var logDigestCodexShell = regexp.MustCompile(`^(?:\S*/)?(?:ba|z)?sh -lc '((?:[^']|'\\'')*)'$`)

// tool is the name and the command, file or first argument of a tool item, or
// "" for an item that is no tool.
func (item logDigestCodexItem) tool(d *logDigest) (string, string) {
	switch item.Type {
	case "command_execution":
		if match := logDigestCodexShell.FindStringSubmatch(item.Command); match != nil {
			return "shell", strings.ReplaceAll(match[1], `'\''`, "'")
		}
		return "shell", item.Command
	case "file_change":
		var paths []string
		for _, change := range item.Changes {
			paths = append(paths, change.Path)
		}
		return "file_change", strings.Join(paths, ", ")
	case "mcp_tool_call":
		return item.Server + "." + item.Tool, d.argument(item.Arguments)
	case "web_search":
		return "web_search", item.Query
	}
	return "", ""
}

func (d *logDigest) codexThread(l *logDigestLine) []logDigestPart {
	d.calls = map[string]logDigestCall{} // Codex numbers its items again in each session
	return d.started("opened", "")
}

func (d *logDigest) codexStarted(l *logDigestLine) []logDigestPart {
	var item logDigestCodexItem
	json.Unmarshal(l.Item, &item)
	tool, input := item.tool(d)
	if tool == "" {
		return []logDigestPart{d.other(l)}
	}
	return []logDigestPart{d.called(0, item.ID, tool, input)}
}

func (d *logDigest) codexCompleted(l *logDigestLine) []logDigestPart {
	var item logDigestCodexItem
	json.Unmarshal(l.Item, &item)
	switch item.Type {
	case "agent_message":
		return []logDigestPart{d.part(0, sessionSaid, d.text(item.Text), nil, item.Text)}
	case "reasoning":
		return []logDigestPart{d.part(0, sessionThought, d.text(item.Text), nil, item.Text)}
	case "error":
		return []logDigestPart{d.part(0, sessionProblem, d.text(item.Message), nil, item.Message)}
	}
	tool, input := item.tool(d)
	if tool == "" {
		return []logDigestPart{d.other(l)}
	}
	output := item.Output
	switch item.Type {
	case "mcp_tool_call":
		output = strings.TrimSpace(d.json(item.Result) + "\n" + logDigestError(item.Error))
	case "file_change":
		var changes []string
		for _, change := range item.Changes {
			changes = append(changes, strings.TrimSpace(change.Kind+" "+change.Path))
		}
		output = strings.Join(changes, "\n")
	}
	failed := item.Status == "failed" || item.ExitCode != nil && *item.ExitCode != 0
	return d.toolDone(0, logDigestResult{id: item.ID, tool: tool, input: input, output: output, failed: failed, exit: item.ExitCode})
}

func (d *logDigest) codexTurn(l *logDigestLine) []logDigestPart {
	f := fields{}
	var usage struct {
		Input  *int64 `json:"input_tokens"`
		Output *int64 `json:"output_tokens"`
	}
	if json.Unmarshal(l.Usage, &usage) == nil && usage.Input != nil {
		f["prompt_tokens"], f["completion_tokens"] = *usage.Input, logDigestInt(usage.Output)
	}
	return d.ended(l.Type == "turn.failed", nil, f)
}

func (d *logDigest) codexError(l *logDigestLine) []logDigestPart {
	var message string
	json.Unmarshal(l.Message, &message)
	return []logDigestPart{d.part(0, sessionProblem, d.text(message), nil, message)}
}

// logDigestError is the message of an error that is a text or an object with one.
func logDigestError(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var e struct{ Message string }
	json.Unmarshal(raw, &e)
	return e.Message
}

// logDigestArgument is the command, file or first argument of a tool's input.
func logDigestArgument(raw json.RawMessage) string {
	text, _ := logDigestArgumentOf(raw)
	return text
}

// argument is logDigestArgument, with the secrets of an input that has no text
// hidden in its JSON after they were decoded.
func (d *logDigest) argument(raw json.RawMessage) string {
	if text, found := logDigestArgumentOf(raw); found {
		return text
	}
	return d.json(raw)
}

// json is raw JSON as text, with each of its texts hidden after it was decoded:
// JSON writes a quote in a secret as \", which a hidden text would not match.
func (d *logDigest) json(raw []byte) string {
	return logRawHideLine(raw, d.scrub.fresh())
}

// logDigestArgumentOf is the text of logDigestArgument, and false when the
// input has none, so that the text is the JSON itself.
func logDigestArgumentOf(raw json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, true
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return string(raw), false
	}
	for _, key := range []string{"command", "cmd", "file_path", "pattern", "query", "url", "path", "prompt"} {
		if json.Unmarshal(object[key], &text) == nil {
			return text, true
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.Token() // {
	for decoder.More() {
		decoder.Token() // the key
		var value any
		if decoder.Decode(&value) != nil {
			break
		}
		if text, ok := value.(string); ok {
			return text, true
		}
	}
	return string(raw), false
}

func logDigestInt(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}
