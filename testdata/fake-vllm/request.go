package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// The kinds of chat calls, told apart by the request.
const (
	kindAction = "action" // the next lookup of the log chat, as one JSON object
	kindNotes  = "notes"  // notes on rows of a scan
	kindAnswer = "answer" // the streamed answer
	kindOther  = "other"  // the reports
)

// Parts of the chat template (spec 9.5) that tell the kinds apart. An action
// call that is sent again without response_format still has its task text.
const (
	actionTask = "Reply with one JSON object with the keys note, action"
	notesTask  = "Read the rows in <results>"
)

// templateTokens is what the chat template adds for each message.
const templateTokens = 8

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatRequest is what the stand-in reads of a /v1/chat/completions body.
type chatRequest struct {
	Messages      []message `json:"messages"`
	MaxTokens     int       `json:"max_tokens"`
	Stream        bool      `json:"stream"`
	StreamOptions struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
	ResponseFormat json.RawMessage `json:"response_format"`
}

// call is one parsed chat request.
type call struct {
	id        string
	request   chatRequest
	headers   http.Header
	body      json.RawMessage // the request as it came
	text      string          // the user message
	question  string          // the part of text that words are looked for in
	words     words
	kind      string
	tokens    int // the messages, counted as /tokenize does
	hasSchema bool
}

func parseCall(body []byte) (call, error) {
	var request chatRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return call{}, err
	}
	if len(request.Messages) == 0 {
		return call{}, errors.New("no messages")
	}
	text := userMessage(request.Messages)
	question := questionOf(text)
	hasSchema := len(request.ResponseFormat) > 0 && string(request.ResponseFormat) != "null"
	return call{
		request:   request,
		body:      body,
		text:      text,
		question:  question,
		words:     readWords(question),
		kind:      kindOf(request.Stream, hasSchema, text),
		tokens:    countMessages(request.Messages),
		hasSchema: hasSchema,
	}, nil
}

func kindOf(stream, hasSchema bool, text string) string {
	switch {
	case stream:
		return kindAnswer
	case hasSchema || strings.Contains(text, actionTask):
		return kindAction
	case strings.Contains(text, notesTask):
		return kindNotes
	}
	return kindOther
}

// userMessage is the last message of the user, or the last message.
func userMessage(messages []message) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			return messages[i].Content
		}
	}
	return messages[len(messages)-1].Content
}

// questionOf is the text between the lines QUESTION and WORK SO FAR, or all
// of the text without a line QUESTION.
func questionOf(text string) string {
	lines, found := section(text, "QUESTION", "WORK SO FAR")
	if !found {
		return text
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// section gives the lines after the line first, up to the next line last or
// the end of the text; found is false without a line first.
func section(text, first, last string) (lines []string, found bool) {
	all := strings.Split(text, "\n")
	for i, line := range all {
		if strings.TrimSpace(line) != first {
			continue
		}
		rest := all[i+1:]
		for j, line := range rest {
			if strings.TrimSpace(line) == last {
				return rest[:j], true
			}
		}
		return rest, true
	}
	return nil, false
}

// countText counts a text as /tokenize does: a token is three bytes.
func countText(text string) int { return (len(text) + 2) / 3 }

// countMessages counts a chat as /tokenize does, with the template.
func countMessages(messages []message) int {
	count := 0
	for _, m := range messages {
		count += countText(m.Content) + templateTokens
	}
	return count
}
