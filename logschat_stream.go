package main

import (
	"bytes"
	"io"
	"net/http"
	"strings"
)

// The stream of a chat answer on its way to the browser: the text without a
// leading <think> block, and whether the model server ended with data: [DONE].

// logChatShown passes the text of an answer on, without a <think> block at its start.
type logChatShown struct {
	held strings.Builder
	open bool // past the start: every part goes on at once
	send func(string)
}

func (s *logChatShown) add(part string) {
	if s.open {
		s.send(part)
		return
	}
	s.held.WriteString(part)
	start := strings.TrimLeft(s.held.String(), " \t\r\n")
	if strings.HasPrefix("<think>", start) {
		return // it may still become <think>
	}
	if strings.HasPrefix(start, "<think>") {
		end := strings.Index(start, "</think>")
		if end < 0 {
			return
		}
		start = strings.TrimLeft(start[end+len("</think>"):], " \t\r\n")
	}
	s.open = true
	s.held.Reset()
	if start != "" {
		s.send(start)
	}
}

// end passes on what was held back, unless it is reasoning that never ended.
func (s *logChatShown) end() {
	start := strings.TrimLeft(s.held.String(), " \t\r\n")
	if !s.open && start != "" && !strings.HasPrefix(start, "<think>") {
		s.send(start)
	}
	s.open = true
}

// watchStreams notes for a streamed answer whether it ended with data: [DONE],
// which the shared client of the reports does not say.
func (c *logChatCall) watchStreams() {
	next := c.model.client.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	c.model.client.Transport = logChatTransport{next: next, call: c}
}

type logChatTransport struct {
	next http.RoundTripper
	call *logChatCall
}

func (t logChatTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := t.next.RoundTrip(r)
	if err == nil && strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.call.watch = &logChatWatch{ReadCloser: response.Body, tail: []byte{'\n'}}
		response.Body = t.call.watch
	}
	return response, err
}

// logChatWatch reads a stream and notes a line data: [DONE] in it.
type logChatWatch struct {
	io.ReadCloser
	tail []byte // the end of what was read, so that a line across two reads is seen
	done bool
}

var logChatDone = [][]byte{[]byte("\ndata: [DONE]"), []byte("\ndata:[DONE]")}

func (w *logChatWatch) Read(p []byte) (int, error) {
	n, err := w.ReadCloser.Read(p)
	if n > 0 && !w.done {
		w.tail = append(w.tail, p[:n]...)
		for _, done := range logChatDone {
			w.done = w.done || bytes.Contains(w.tail, done)
		}
		if keep := len(logChatDone[0]); len(w.tail) > keep {
			w.tail = append([]byte{}, w.tail[len(w.tail)-keep:]...)
		}
	}
	return n, err
}
