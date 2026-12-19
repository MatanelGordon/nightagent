package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The lines of Copilot and Pi, and the texts of rows: hidden first, then cut.

type logDigestCopilotData struct {
	Model        string `json:"selectedModel"`
	Content      string `json:"content"`
	Reasoning    string `json:"reasoningText"`
	Message      string `json:"message"`
	ToolRequests []struct {
		ID        string          `json:"toolCallId"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"toolRequests"`
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Arguments  json.RawMessage `json:"arguments"`
	Success    *bool           `json:"success"`
	Result     struct {
		Content string `json:"content"`
	} `json:"result"`
	Error     json.RawMessage `json:"error"`
	Telemetry struct {
		Properties struct {
			Category string `json:"shell_error_category"`
		} `json:"properties"`
		Metrics struct {
			ExitCode *int `json:"exit_code"`
		} `json:"metrics"`
	} `json:"toolTelemetry"`
	Shell struct {
		ExitCode *int `json:"exitCode"`
	} `json:"shellExecution"`
}

func logDigestCopilotOf(l *logDigestLine) logDigestCopilotData {
	var data logDigestCopilotData
	json.Unmarshal(l.Data, &data)
	return data
}

func (d *logDigest) copilotStart(l *logDigestLine) []logDigestPart {
	if l.Type == "session.resume" {
		return d.started("continued", logDigestCopilotOf(l).Model)
	}
	return d.started("opened", logDigestCopilotOf(l).Model)
}

func (d *logDigest) copilotMessage(l *logDigestLine) []logDigestPart {
	data := logDigestCopilotOf(l)
	var rows []logDigestPart
	if strings.TrimSpace(data.Reasoning) != "" {
		rows = append(rows, d.part(0, sessionThought, d.text(data.Reasoning), nil, data.Reasoning))
	}
	if strings.TrimSpace(data.Content) != "" {
		rows = append(rows, d.part(1, sessionSaid, d.text(data.Content), nil, data.Content))
	}
	for i, request := range data.ToolRequests {
		rows = append(rows, d.called(2+i, request.ID, request.Name, logDigestArgument(request.Arguments)))
	}
	if len(rows) == 0 {
		return []logDigestPart{d.other(l)}
	}
	return rows
}

// copilotToolStart repeats a call of assistant.message, unless that was not seen.
func (d *logDigest) copilotToolStart(l *logDigestLine) []logDigestPart {
	data := logDigestCopilotOf(l)
	if _, seen := d.calls[data.ToolCallID]; seen {
		return nil
	}
	return []logDigestPart{d.called(0, data.ToolCallID, data.ToolName, logDigestArgument(data.Arguments))}
}

// copilotToolDone is a result. Copilot keeps success true when a command fails;
// only the exit code in its telemetry says so.
func (d *logDigest) copilotToolDone(l *logDigestLine) []logDigestPart {
	data := logDigestCopilotOf(l)
	exit := data.Telemetry.Metrics.ExitCode
	if exit == nil {
		exit = data.Shell.ExitCode
	}
	failed := data.Success != nil && !*data.Success || exit != nil && *exit != 0 || data.Telemetry.Properties.Category != ""
	output := data.Result.Content
	if message := logDigestError(data.Error); output == "" {
		output = message
	}
	return d.toolDone(0, logDigestResult{id: data.ToolCallID, tool: data.ToolName, output: output, failed: failed, exit: exit})
}

func (d *logDigest) copilotError(l *logDigestLine) []logDigestPart {
	message := logDigestCopilotOf(l).Message
	return []logDigestPart{d.part(0, sessionProblem, d.text(message), nil, message)}
}

// logDigestPiMessage is a message of Pi, as message_end has it.
type logDigestPiMessage struct {
	Role         string `json:"role"`
	Model        string `json:"model"`
	StopReason   string `json:"stopReason"`
	ErrorMessage string `json:"errorMessage"`
	Content      []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"content"`
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Raw        json.RawMessage `json:"-"`
	IsError    bool            `json:"isError"`
	Duration   *int64          `json:"durationMs"`
}

// logDigestPiExit reads "Command exited with code 2" at the end of a failed command.
var logDigestPiExit = regexp.MustCompile(`Command exited with code (\d+)\s*$`)

func (d *logDigest) piSession(l *logDigestLine) []logDigestPart { return d.started("opened", "") }

func (d *logDigest) logDigestPiMessage(l *logDigestLine) []logDigestPart {
	var message logDigestPiMessage
	json.Unmarshal(l.Message, &message)
	switch message.Role {
	case "assistant":
		return d.piReply(message)
	case "toolResult":
		if d.results[message.ToolCallID] {
			return nil // tool_execution_end gave it
		}
		var content json.RawMessage
		var whole struct {
			Content json.RawMessage `json:"content"`
		}
		if json.Unmarshal(l.Message, &whole) == nil {
			content = whole.Content
		}
		return d.piResult(message.ToolCallID, message.ToolName, logDigestContent(content), message.IsError, nil, message.Duration)
	}
	return []logDigestPart{d.part(0, sessionOther, d.text("message_end "+message.Role), nil, string(l.raw))}
}

func (d *logDigest) piReply(message logDigestPiMessage) []logDigestPart {
	if message.Model != "" {
		d.model = message.Model
	}
	var rows []logDigestPart
	for i, part := range message.Content {
		switch part.Type {
		case "text":
			rows = append(rows, d.part(i, sessionSaid, d.text(part.Text), nil, part.Text))
		case "thinking":
			rows = append(rows, d.part(i, sessionThought, d.text(part.Thinking), nil, part.Thinking))
		case "toolCall":
			rows = append(rows, d.called(i, part.ID, part.Name, logDigestArgument(part.Arguments)))
		}
	}
	if message.StopReason == "error" || message.StopReason == "aborted" {
		text := firstLine(message.ErrorMessage, message.StopReason)
		rows = append(rows, d.part(len(message.Content), sessionProblem, d.text(text), nil, message.ErrorMessage))
	}
	return rows
}

func (d *logDigest) piToolDone(l *logDigestLine) []logDigestPart {
	var result struct {
		Content    json.RawMessage `json:"content"`
		Structured struct {
			ExitCode *int `json:"exit_code"`
		} `json:"structuredContent"`
	}
	json.Unmarshal(l.Result, &result)
	return d.piResult(l.ToolCallID, l.ToolName, logDigestContent(result.Content), l.PiError, result.Structured.ExitCode, l.PiDuration)
}

func (d *logDigest) piResult(id, tool, output string, failed bool, exit *int, duration *int64) []logDigestPart {
	if match := logDigestPiExit.FindStringSubmatch(output); exit == nil && match != nil {
		code, _ := strconv.Atoi(match[1])
		exit = &code
	}
	return d.toolDone(0, logDigestResult{id: id, tool: tool, output: output, failed: failed, exit: exit, duration: duration})
}

// piEnd ends a turn of Pi. After a reply with an error Pi may try again by
// itself; the line after it then says so, and this one gives no row.
func (d *logDigest) piEnd(l *logDigestLine) []logDigestPart {
	failed := d.output.failure != ""
	if failed && bytes.HasPrefix(l.next, []byte(`{"type":"auto_retry_start"`)) {
		return nil
	}
	return d.ended(failed, nil, fields{})
}

// logDigestOneLine is a text as one line of at most limit characters.
func logDigestOneLine(text string, limit int) string {
	return cutText(strings.Join(strings.Fields(oneLine(text)), " "), limit)
}

// logDigestHead is the first n characters of a text.
func logDigestHead(text string, n int) string {
	count := 0
	for i := range text {
		if count == n {
			return text[:i]
		}
		count++
	}
	return text
}

// logDigestTail is the last n characters of a text.
func logDigestTail(text string, n int) string {
	count := 0
	for i := len(text); i > 0; {
		if count == n {
			return text[i:]
		}
		i--
		for i > 0 && !logDigestRuneStart(text[i]) {
			i--
		}
		count++
	}
	return text
}

func logDigestRuneStart(b byte) bool { return b&0xC0 != 0x80 }

// logDigestShownHead is the shortest start of a text that holds its first n
// characters as a row shows them: with each run of blanks and control
// characters folded into one space, and none at the start. Hiding that start
// before folding it hides a secret that blanks pull into the row's text, also
// one that a plain cut at n characters would split.
func logDigestShownHead(text string, n int) string {
	count, gap := 0, true
	for i, r := range text {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if !gap {
				count++
			}
			gap = true
			continue
		}
		if count >= n {
			return text[:i]
		}
		gap = false
		count++
	}
	return text
}

// logDigestHideHead hides the secrets of the start of a text, as far as a cut to
// limit characters of the folded text needs. A text with a private key is
// hidden whole.
func logDigestHideHead(s *scrubber, text string, limit int) string {
	if !strings.Contains(text, "PRIVATE KEY") {
		text = logDigestShownHead(text, limit+logDigestSlack)
	}
	return s.fresh().text(text)
}

// logDigestHideTail is the end of a text: its secrets hidden, then cut to limit
// characters that begin with … when something was cut.
func logDigestHideTail(s *scrubber, text string, limit int) string {
	if !strings.Contains(text, "PRIVATE KEY") {
		text = logDigestTail(text, limit+logDigestSlack)
	}
	return logDigestTailCut(s.fresh().text(text), limit)
}

func logDigestTailCut(text string, limit int) string {
	tail := logDigestTail(text, limit)
	if len(tail) == len(text) {
		return text
	}
	return "…" + logDigestTail(tail, limit-1)
}

// logDigestFit cuts the longest text of the fields to half while all together
// are longer than logDigestFields characters. The output keeps its end.
func logDigestFit(f fields) {
	for {
		encoded, _ := json.Marshal(f)
		if len([]rune(string(encoded))) <= logDigestFields {
			return
		}
		key, longest := "", 0
		for name, value := range f {
			if text, ok := value.(string); ok && len(text) > longest {
				key, longest = name, len(text)
			}
		}
		if key == "" {
			return
		}
		text := f[key].(string)
		half := len([]rune(text)) / 2
		if key == "output" {
			f[key] = logDigestTailCut(text, half)
		} else {
			f[key] = cutText(text, half)
		}
	}
}
