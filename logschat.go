package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// The chat of the Logs page (specification, section 9): the browser runs the
// loop, and the server passes single model calls on. These are the signature of
// the plan with a stub, and what GET api/logs says about the chat: whether it is
// ready, why not, and its limits. page-chat fills the rest.

// logChatWords are the words in braces that the template must keep.
var logChatWords = []string{"{events}", "{overview}", "{history}", "{question}", "{work}", "{results}", "{task}"}

const (
	logChatSmallest = 8000 // below this limit of one call the chat is off
	logChatSpare    = 200  // tokens of each call that stay free
	logChatCalls    = 16   // calls of one question at most, the answer included
)

// logChatInfo is what GET api/logs says about the chat. Context is L of section
// 9.3, Reply is R, and Limit is what one call may send.
type logChatInfo struct {
	Ready         bool    `json:"ready"`
	Reason        string  `json:"reason,omitempty"` // why it is not ready
	Host          string  `json:"host,omitempty"`   // which host receives the question and the excerpts
	Model         string  `json:"model,omitempty"`
	Context       int     `json:"context"`
	Reply         int     `json:"reply"`
	Limit         int     `json:"limit"`
	Rounds        int     `json:"rounds"` // lookups of one question
	Calls         int     `json:"calls"`
	CharsPerToken float64 `json:"chars_per_token"`
}

// logChatStatus says whether the chat can be used with these settings, and its limits.
func logChatStatus(s *settings) logChatInfo {
	context := min(s.integer("logs", "chat_context"), s.integer("report", "context_window"))
	reply := min(s.integer("report", "reserved_output"), context/4)
	info := logChatInfo{Model: s.str("report", "model"), Context: context, Reply: reply, Limit: context - reply - logChatSpare,
		Rounds: s.integer("logs", "chat_rounds"), Calls: logChatCalls, CharsPerToken: s.decimal("report", "chars_per_token")}
	if address, err := url.Parse(s.str("report", "url")); err == nil {
		info.Host = address.Host
	}
	info.Reason = logChatProblem(s, context)
	info.Ready = info.Reason == ""
	return info
}

// logChatProblem is the reason why the chat is off, or "".
func logChatProblem(s *settings, context int) string {
	if s.str("report", "url") == "" || s.str("report", "model") == "" {
		return "No report model is set. Set its address and model on the Report model tab of Settings."
	}
	if context < logChatSmallest {
		return fmt.Sprintf("The chat needs at least %s tokens for one call, and the limit is %s, the smaller of logs.chat_context and report.context_window.",
			logChatNumber(logChatSmallest), logChatNumber(context))
	}
	name := s.path(s.str("logs", "chat_template"))
	b, err := os.ReadFile(name)
	if err != nil {
		var path *fs.PathError
		if errors.As(err, &path) {
			err = path.Err
		}
		return "The chat template " + name + " cannot be read: " + err.Error() + ". Set logs.chat_template on the Logs tab of Settings."
	}
	for _, word := range logChatWords {
		if !strings.Contains(string(b), word) {
			return "The chat template " + name + " lacks " + word + ". Keep the words in braces."
		}
	}
	return ""
}

// logChatNumber writes a number with commas, such as 16,000.
func logChatNumber(n int) string {
	digits := strconv.Itoa(n)
	for i := len(digits) - 3; i > 0 && digits[i-1] != '-'; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

// logChat passes one model call of the chat on. logsapi.go has checked its kind.
func (e *engine) logChat(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	if reason := logChatStatus(s).Reason; reason != "" {
		apiError(w, http.StatusServiceUnavailable, errors.New(reason))
		return
	}
	apiError(w, http.StatusNotImplemented, errors.New("the chat is not built yet"))
}
