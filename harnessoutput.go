package main

import (
	"encoding/json"
	"errors"
	"fmt"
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
	note    string   // detail to keep for diagnostics
	done    bool     // the harness finished its turn
}

type harnessLine struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`         // Pi session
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
}

// readHarnessLine recognises the JSON lines of Claude Code, Codex, Copilot and
// Pi by their type. Harnesses that copy Claude's stream-json work too. It
// returns false for anything else, which is then treated as plain text.
func readHarnessLine(line string) (harnessRecord, bool) {
	var l harnessLine
	if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &l) != nil {
		return harnessRecord{}, false
	}
	switch l.Type {
	case "result":
		if l.ExitCode != nil {
			return copilotRecord(l), true
		}
		return claudeRecord(l), true
	case "system", "assistant":
		return claudeRecord(l), true
	case "thread.started", "turn.started", "item.completed", "turn.completed", "turn.failed", "error":
		return codexRecord(l), true
	case "session.start", "session.resume", "session.error", "assistant.message":
		return copilotRecord(l), true
	case "session", "message_end", "agent_end":
		return piRecord(l), true
	}
	return harnessRecord{session: l.SessionID}, l.SessionID != ""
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
	return harnessRecord{session: l.SessionID, answer: &answer, failure: &failure, note: l.Subtype, done: true}
}

func codexRecord(l harnessLine) harnessRecord {
	switch l.Type {
	case "thread.started":
		return harnessRecord{session: l.ThreadID}
	case "item.completed":
		var item struct{ Type, Text string }
		if json.Unmarshal(l.Item, &item) == nil && item.Type == "agent_message" {
			return harnessRecord{texts: []string{item.Text}}
		}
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
		} else {
			record.note = fmt.Sprintf("exit code %d", *l.ExitCode)
		}
		return record
	}
	var data struct {
		SessionID string `json:"sessionId"`
		Content   string `json:"content"`
		Message   string `json:"message"`
	}
	json.Unmarshal(l.Data, &data)
	switch l.Type {
	case "assistant.message":
		return harnessRecord{texts: []string{data.Content}}
	case "session.error":
		failure := firstLine(data.Message, "session error")
		return harnessRecord{failure: &failure, note: data.Message}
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
	done       bool
	recognised bool
	plain      []byte
}

func (o *harnessOutput) add(line string) harnessRecord {
	record, ok := readHarnessLine(line)
	if !ok {
		if o.plain = append(append(o.plain, line...), '\n'); len(o.plain) > 2*plainAnswerLimit {
			o.plain = append([]byte{}, o.plain[len(o.plain)-plainAnswerLimit:]...)
		}
		return record
	}
	o.recognised = true
	if record.session != "" {
		o.session = record.session
	}
	for _, text := range record.texts {
		if strings.TrimSpace(text) != "" {
			o.lastText = text
		}
	}
	if record.answer != nil {
		o.answer = record.answer
	}
	if record.failure != nil {
		o.failure = *record.failure
	}
	o.done = o.done || record.done
	return record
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
