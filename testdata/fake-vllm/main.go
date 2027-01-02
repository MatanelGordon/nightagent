// fake-vllm stands in for a vLLM model server in the tests. Words in the
// question of a chat call steer its replies; see words.go.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
)

// defaultModelLen is the context length /tokenize reports without -window.
const defaultModelLen = 32768

const (
	contextMessage  = "This model's maximum context length is %d tokens. However, you requested %d tokens (%d in the messages, %d in the completion). Please reduce the length of the messages or completion."
	noSchemaMessage = "response_format json_schema is not supported by this server"
)

type server struct {
	window  int  // the longest messages and reply together, in tokens; 0 is no limit
	invalid bool // the report summary is not JSON
	calls   callLog
	counts  callLog // the requests to /tokenize
	header  string  // "Name: value" that each request must have, or ""
}

func main() {
	address := flag.String("address", "127.0.0.1:8991", "bind address")
	invalid := flag.Bool("invalid", false, "return invalid final JSON")
	window := flag.Int("window", 0, "refuse calls whose messages and max_tokens are above this many tokens; 0 is no limit")
	header := flag.String("require-header", "", "answer 403 to a request without this header, as \"Name: value\"")
	flag.Parse()
	s := &server{window: *window, invalid: *invalid, header: *header}
	mux := http.NewServeMux()
	mux.HandleFunc("/tokenize", s.guarded(s.tokenize))
	mux.HandleFunc("/v1/chat/completions", s.guarded(s.complete))
	mux.Handle("/calls/tokenize", &s.counts)
	mux.Handle("/calls", &s.calls)
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := fmt.Println(listener.Addr().String()); err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.Serve(listener, mux))
}

// guarded refuses a request without the header that -require-header names, as a
// gateway does.
func (s *server) guarded(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, value, _ := strings.Cut(s.header, ":")
		if s.header != "" && r.Header.Get(strings.TrimSpace(name)) != strings.TrimSpace(value) {
			writeJSON(w, http.StatusForbidden, map[string]string{"message": "the gateway does not know this caller"})
			return
		}
		next(w, r)
	}
}

// tokenize counts {"prompt"} or vLLM's chat form {"messages"}.
func (s *server) tokenize(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Prompt   string    `json:"prompt"`
		Messages []message `json:"messages"`
	}
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &input)
	}
	if err != nil {
		writeError(w, "invalid payload: "+err.Error())
		return
	}
	s.counts.addTokenize(r.Header.Clone(), body)
	count := countText(input.Prompt)
	if len(input.Messages) > 0 {
		count = countMessages(input.Messages)
	}
	modelLen := s.window
	if modelLen == 0 {
		modelLen = defaultModelLen
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": count, "max_model_len": modelLen})
}

// complete answers /v1/chat/completions.
func (s *server) complete(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	c, err := parseCall(body)
	if err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	c.headers = r.Header.Clone()
	c.id = fmt.Sprintf("chatcmpl-fake-%d", s.calls.add(c))
	if requested := c.tokens + c.request.MaxTokens; s.window > 0 && requested > s.window {
		writeError(w, fmt.Sprintf(contextMessage, s.window, requested, c.tokens, c.request.MaxTokens))
		return
	}
	if c.hasSchema && c.words.noSchema {
		writeError(w, noSchemaMessage)
		return
	}
	text, finish := replyOf(c, s.invalid)
	if c.request.Stream {
		stream(w, r, c, text, finish)
		return
	}
	if c.words.slow && !pause(r.Context(), slowReply) {
		return
	}
	writeCompletion(w, c, text, finish)
}
