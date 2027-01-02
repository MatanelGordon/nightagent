package main

import (
	"encoding/json"
	"net/http"
	"sync"
)

// record is one chat request, as GET /calls lists it.
type record struct {
	Kind      string          `json:"kind"`
	Tokens    int             `json:"tokens"`
	MaxTokens int             `json:"max_tokens"`
	HasSchema bool            `json:"has_schema"`
	Stream    bool            `json:"stream"`
	Headers   http.Header     `json:"headers"`
	Body      json.RawMessage `json:"body"`
}

// callLog keeps every chat request received, in order, for the tests that
// count calls and tokens. GET /calls lists them, DELETE /calls forgets them.
type callLog struct {
	mu      sync.Mutex
	records []record
	total   int
}

// add keeps a call and gives its number, from 1 on.
func (l *callLog) add(c call) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = append(l.records, record{Kind: c.kind, Tokens: c.tokens, MaxTokens: c.request.MaxTokens, HasSchema: c.hasSchema, Stream: c.request.Stream, Headers: c.headers, Body: c.body})
	l.total++
	return l.total
}

// addTokenize keeps a request to /tokenize in a log of its own, so that the
// numbers of the chat calls stay.
func (l *callLog) addTokenize(headers http.Header, body json.RawMessage) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = append(l.records, record{Kind: "tokenize", Headers: headers, Body: body})
}

func (l *callLog) list() []record {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]record{}, l.records...)
}

func (l *callLog) forget() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = nil
}

func (l *callLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, l.list())
	case http.MethodDelete:
		l.forget()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "GET, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
