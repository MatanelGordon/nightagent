package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	thinkPrefix = "<think>Let me look.</think>"
	chunkObject = "chat.completion.chunk"
	streamError = `{"error":{"message":"internal server error","type":"InternalServerError","code":500}}`
	dropAfter   = 3 // DROP: words before the connection closes
	errorAfter  = 2 // ERROR_LINE: words before the error line
)

// SLOW: a stream sends one word every slowWord for slowStream; a reply waits
// slowReply. Both stop at once when the client goes away.
const (
	slowWord   = 500 * time.Millisecond
	slowStream = 60 * time.Second
	slowReply  = 30 * time.Second
)

// thinking is the reasoning that a THINK stream sends first, in two chunks.
var thinking = []string{"Let me ", "look."}

// usage is the token count of a reply, as vLLM reports it.
type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// delta is a part of a streamed answer: words, or reasoning in the fields
// that vLLM's reasoning parsers use.
type delta struct {
	Content          string `json:"content,omitempty"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
	Reasoning        string `json:"reasoning,omitempty"`
}

type choice struct {
	Index        int      `json:"index"`
	Message      *message `json:"message,omitempty"`
	Delta        *delta   `json:"delta,omitempty"`
	FinishReason *string  `json:"finish_reason"`
}

// completion is a reply, or one chunk of a stream.
type completion struct {
	ID      string   `json:"id"`
	Object  string   `json:"object"`
	Choices []choice `json:"choices"`
	Usage   *usage   `json:"usage,omitempty"`
}

// apiError is how vLLM refuses a request.
type apiError struct {
	Object  string  `json:"object"`
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    int     `json:"code"`
}

// usageOf counts a call and the text sent for it; nil for NO_USAGE.
func usageOf(c call, sent string) *usage {
	if c.words.noUsage {
		return nil
	}
	completion := countText(sent)
	return &usage{PromptTokens: c.tokens, CompletionTokens: completion, TotalTokens: c.tokens + completion}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write reply: %v", err)
	}
}

// writeError refuses a request with 400, as vLLM does.
func writeError(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusBadRequest, apiError{Object: "error", Message: message, Type: "BadRequestError", Code: http.StatusBadRequest})
}

// writeCompletion sends a reply that is not streamed, with its usage.
func writeCompletion(w http.ResponseWriter, c call, text, finish string) {
	if c.words.think {
		text = thinkPrefix + text
	}
	writeJSON(w, http.StatusOK, completion{
		ID:      c.id,
		Object:  "chat.completion",
		Choices: []choice{{Message: &message{Role: "assistant", Content: text}, FinishReason: &finish}},
		Usage:   usageOf(c, text),
	})
}

// sendEvent writes one server-sent event, "data: <json>", and flushes it. A
// string is sent as it is.
func sendEvent(w http.ResponseWriter, value any) error {
	data, isText := value.(string)
	if !isText {
		data = encode(value)
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return err
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}

// stream sends text as vLLM streams an answer: one chunk per word, a chunk
// with the finish reason, the usage when asked for, and [DONE]. The words
// SLOW, DROP and ERROR_LINE change only how many words go, how fast, and how
// the stream ends.
func stream(w http.ResponseWriter, r *http.Request, c call, text, finish string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	chunk := func(d delta, finish *string) completion {
		return completion{ID: c.id, Object: chunkObject, Choices: []choice{{Delta: &d, FinishReason: finish}}}
	}
	if c.words.think {
		for _, part := range thinking {
			if err := sendEvent(w, chunk(delta{ReasoningContent: part, Reasoning: part}, nil)); err != nil {
				return
			}
		}
	}
	var sent strings.Builder
	for _, word := range streamWords(c.words, text) {
		if c.words.slow && !pause(r.Context(), slowWord) {
			return
		}
		if err := sendEvent(w, chunk(delta{Content: word + " "}, nil)); err != nil {
			return
		}
		sent.WriteString(word + " ")
	}
	switch {
	case c.words.drop:
		panic(http.ErrAbortHandler) // closes the connection without [DONE]
	case c.words.errorLine:
		if err := sendEvent(w, streamError); err != nil {
			return
		}
		return
	}
	if err := sendEvent(w, chunk(delta{}, &finish)); err != nil {
		return
	}
	if c.request.StreamOptions.IncludeUsage && !c.words.noUsage {
		if err := sendEvent(w, completion{ID: c.id, Object: chunkObject, Choices: []choice{}, Usage: usageOf(c, sent.String())}); err != nil {
			return
		}
	}
	if err := sendEvent(w, "[DONE]"); err != nil {
		return
	}
}

// streamWords are the words that a stream sends.
func streamWords(found words, text string) []string {
	all := strings.Fields(text)
	switch {
	case found.drop:
		return all[:min(dropAfter, len(all))]
	case found.errorLine:
		return all[:min(errorAfter, len(all))]
	case found.slow:
		return repeatWords(all, int(slowStream/slowWord))
	}
	return all
}

// repeatWords repeats words until there are n.
func repeatWords(all []string, n int) []string {
	if len(all) == 0 {
		return nil
	}
	repeated := make([]string, n)
	for i := range repeated {
		repeated[i] = all[i%len(all)]
	}
	return repeated
}

// pause waits for d; it is false when the client went away first.
func pause(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
