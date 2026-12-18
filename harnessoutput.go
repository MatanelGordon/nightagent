package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// plainAnswerLimit bounds the answer kept from a harness that prints plain
// text. The end is kept because that is where the summary is.
const plainAnswerLimit = 1 << 20

// harnessRecord is what NightAgent needs from one line of harness output.
type harnessRecord struct {
	session string   // the ID that resumes this session
	texts   []string // what the assistant wrote
	answer  *string  // the final answer, when the record carries one
	failure *string  // nil says nothing, empty means success, text explains a failure
	note    string   // explains a failure in full
	vague   bool     // the note is only a label, so other output may say more
	final   bool     // trying again cannot help
	works   bool     // the model answered, so an earlier problem is over
	done    bool     // the harness finished its turn
	stream  bool     // only a harness writes this line, so the output is its stream
}

type harnessLine struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`         // Pi session
	Version   json.RawMessage `json:"version"`    // Pi session
	SessionID string          `json:"session_id"` // Claude Code
	CopilotID string          `json:"sessionId"`
	ThreadID  string          `json:"thread_id"` // Codex
	AgentID   string          `json:"agentId"`   // a Copilot sub-agent
	Subtype   string          `json:"subtype"`
	IsError   bool            `json:"is_error"`
	ExitCode  *int            `json:"exitCode"`
	Result    json.RawMessage `json:"result"`
	Message   json.RawMessage `json:"message"`
	Data      json.RawMessage `json:"data"`
	Item      json.RawMessage `json:"item"`
	Error     json.RawMessage `json:"error"`
	Errors    json.RawMessage `json:"errors"`
	APIStatus json.RawMessage `json:"api_error_status"`
	APIError  json.RawMessage `json:"api_error"`
}

// readHarnessLine reads the JSON lines of Claude Code, Codex, Copilot and Pi by
// their type. Harnesses that copy Claude's stream-json work too. An answer in
// plain text can quote such a line, so stream is set only on the lines that
// open or close a real stream.
func readHarnessLine(line string) harnessRecord {
	var l harnessLine
	if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &l) != nil {
		return harnessRecord{}
	}
	record := harnessRecord{}
	switch l.Type {
	case "":
	case "result":
		if l.ExitCode != nil {
			record = copilotRecord(l)
		} else {
			record = claudeRecord(l)
		}
		record.stream = l.ExitCode != nil || l.Subtype != "" || l.SessionID != ""
	case "system", "assistant":
		record = claudeRecord(l)
		record.stream = l.Subtype != ""
	case "thread.started", "turn.started", "item.completed", "turn.completed", "turn.failed", "error":
		record = codexRecord(l)
		record.stream = l.ThreadID != ""
	case "session.start", "session.resume", "session.error", "assistant.message":
		record = copilotRecord(l)
		record.stream = l.Type != "assistant.message" && len(l.Data) > 0
	case "session", "message_end", "agent_end":
		record = piRecord(l)
		record.stream = l.ID != "" && len(l.Version) > 0
	default:
		record.session = l.SessionID
	}
	return record
}

func claudeRecord(l harnessLine) harnessRecord {
	record := harnessRecord{session: l.SessionID}
	if l.Type == "assistant" {
		record.texts = messageTexts(decodeMessage(l.Message))
	}
	if l.Type != "result" {
		return record
	}
	answer, failure := "", ""
	json.Unmarshal(l.Result, &answer)
	if strings.HasPrefix(l.Subtype, "error") {
		failure = l.Subtype
	} else if l.IsError {
		failure = firstLine(answer, "error")
	}
	record = harnessRecord{session: l.SessionID, answer: &answer, failure: &failure, done: true}
	if failure == "" {
		return record
	}
	// "You've hit your 5-hour limit" comes with status 429, which patterns know.
	details := joinDetails(answer, string(l.Errors), string(l.APIStatus), string(l.APIError))
	record.note = joinDetails(l.Subtype, details)
	record.vague = details == ""
	// --max-budget-usd is the user's own cap. Another attempt would spend it again.
	record.final = l.Subtype == "error_max_budget_usd"
	return record
}

// joinDetails puts the parts that say something on lines of their own.
func joinDetails(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool {
		return part == "" || part == "null" || part == "[]"
	}), "\n")
}

func codexRecord(l harnessLine) harnessRecord {
	switch l.Type {
	case "thread.started":
		return harnessRecord{session: l.ThreadID}
	case "item.completed":
		var item struct{ Type, Text string }
		if json.Unmarshal(l.Item, &item) != nil || item.Type == "error" {
			return harnessRecord{}
		}
		if item.Type == "agent_message" {
			return harnessRecord{texts: []string{item.Text}, works: true}
		}
		return harnessRecord{works: true}
	case "turn.completed":
		return harnessRecord{failure: new(string), done: true}
	case "turn.failed":
		var detail struct{ Message string }
		json.Unmarshal(l.Error, &detail)
		failure := firstLine(detail.Message, "the turn failed")
		return harnessRecord{failure: &failure, note: detail.Message, done: true}
	case "error":
		// Codex also sends these while it reconnects, so they do not decide the outcome.
		var message string
		json.Unmarshal(l.Message, &message)
		return harnessRecord{note: message}
	}
	return harnessRecord{}
}

func copilotRecord(l harnessLine) harnessRecord {
	if l.AgentID != "" {
		return harnessRecord{}
	}
	if l.Type == "result" {
		record := harnessRecord{session: l.CopilotID, done: true}
		if *l.ExitCode == 0 {
			record.failure = new(string)
		}
		return record
	}
	var data struct {
		SessionID string          `json:"sessionId"`
		Content   string          `json:"content"`
		Message   string          `json:"message"`
		ErrorType json.RawMessage `json:"errorType"`
		ErrorCode json.RawMessage `json:"providerErrorCode"`
		Status    json.RawMessage `json:"statusCode"`
	}
	json.Unmarshal(l.Data, &data)
	switch l.Type {
	case "assistant.message":
		return harnessRecord{texts: []string{data.Content}, works: true}
	case "session.error":
		failure := firstLine(data.Message, "session error")
		details := joinDetails(data.Message, string(data.ErrorType), string(data.ErrorCode), string(data.Status))
		return harnessRecord{failure: &failure, note: details}
	}
	return harnessRecord{session: data.SessionID}
}

func piRecord(l harnessLine) harnessRecord {
	switch l.Type {
	case "session":
		return harnessRecord{session: l.ID}
	case "agent_end":
		return harnessRecord{done: true}
	}
	message := decodeMessage(l.Message)
	if message.Role != "assistant" {
		return harnessRecord{}
	}
	// Pi exits 0 after a provider error. A later reply means its own retry worked.
	failure := ""
	if message.StopReason == "error" || message.StopReason == "aborted" {
		failure = firstLine(message.ErrorMessage, message.StopReason)
	}
	return harnessRecord{texts: messageTexts(message), failure: &failure, note: message.ErrorMessage}
}

// chatMessage is the message shape that Claude Code and Pi share.
type chatMessage struct {
	Role         string          `json:"role"`
	StopReason   string          `json:"stopReason"`
	ErrorMessage string          `json:"errorMessage"`
	Content      json.RawMessage `json:"content"`
}

func decodeMessage(raw json.RawMessage) chatMessage {
	var message chatMessage
	json.Unmarshal(raw, &message)
	return message
}

func messageTexts(message chatMessage) []string {
	var parts []struct{ Type, Text string }
	if json.Unmarshal(message.Content, &parts) != nil {
		return nil
	}
	var texts []string
	for _, part := range parts {
		if part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	return texts
}

func firstLine(text, fallback string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	if line == "" {
		return fallback
	}
	return line
}

// harnessOutput collects the records of one attempt.
type harnessOutput struct {
	session    string
	lastText   string
	answer     *string
	failure    string
	note       string // explains the latest problem, until the harness gets past it
	vague      bool
	final      bool
	done       bool
	recognised bool
	plain      []byte
}

func (o *harnessOutput) add(line string) {
	record := readHarnessLine(line)
	o.recognised = o.recognised || record.stream
	if record.session != "" {
		o.session = record.session
	}
	// Older Copilot releases answer before the first line that marks a stream.
	for _, text := range record.texts {
		if strings.TrimSpace(text) != "" {
			o.lastText = text
		}
	}
	if !o.recognised {
		if o.plain = append(append(o.plain, line...), '\n'); len(o.plain) > 2*plainAnswerLimit {
			o.plain = append([]byte{}, o.plain[len(o.plain)-plainAnswerLimit:]...)
		}
		return
	}
	if record.answer != nil {
		o.answer = record.answer
	}
	if record.failure != nil {
		o.failure, o.vague, o.final = *record.failure, record.vague, record.final
	}
	if record.note != "" || record.failure != nil || record.works {
		o.note = record.note
	}
	o.done = o.done || record.done
}

// reason is the harness's own account of a failure that its stream reports. It
// is empty when there is none, or when it is too vague to rule out a limit.
func (o *harnessOutput) reason() string {
	if o.failure == "" || o.vague {
		return ""
	}
	return o.note
}

// explanation is what standard output says about a failure. Plain text mixes
// the answer with errors, so only its last line counts. A program that was cut
// off did not get to say why, so its last line means nothing.
func (o *harnessOutput) explanation(cutOff bool) string {
	if o.recognised {
		return o.note
	}
	if cutOff {
		return ""
	}
	text := strings.TrimSpace(string(o.plain))
	return text[strings.LastIndexByte(text, '\n')+1:]
}

// finish returns the final answer, and an error when there is none. A failed
// turn keeps only an answer that the harness itself labelled as final.
func (o *harnessOutput) finish() (string, error) {
	if !o.recognised {
		text := string(o.plain[max(0, len(o.plain)-plainAnswerLimit):])
		text = strings.TrimSpace(strings.ToValidUTF8(text, ""))
		if text == "" {
			return "", errors.New("the harness printed no answer")
		}
		return text, nil
	}
	answer := ""
	if o.answer != nil {
		answer = *o.answer
	}
	if o.failure != "" {
		return answer, fmt.Errorf("the harness reported: %s", o.failure)
	}
	if o.answer == nil && o.done {
		answer = o.lastText
	}
	if answer == "" {
		return "", errors.New("the harness did not return a final result")
	}
	return answer, nil
}
