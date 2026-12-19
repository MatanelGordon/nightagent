package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// One model call of the chat (specification, sections 9.3 to 9.6): count the
// tokens, send the call with the client of the reports, and give the browser
// the action, the notes or the answer in parts.

const (
	logChatTextTokens = 200  // what the chat template adds when /tokenize counts only text
	logChatGuess      = 1.25 // an estimate gets a quarter more, because log text has short tokens
	logChatNote       = 300  // characters of note and question in an action
	logChatTarget     = 200  // characters of target in an action
)

// logChatActions are the actions that the model can choose (section 9.2).
var logChatActions = []string{"sql", "read", "load", "scan", "answer"}

// logChatSchema is the response_format of an action (section 9.6).
var logChatSchema = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "log_action", "strict": true, "schema": map[string]any{
	"type": "object", "additionalProperties": false, "required": []string{"note", "action", "sql", "target", "question"},
	"properties": map[string]any{
		"note":     map[string]any{"type": "string", "maxLength": logChatNote},
		"action":   map[string]any{"enum": logChatActions},
		"sql":      map[string]any{"type": "string", "maxLength": 2000},
		"target":   map[string]any{"type": "string", "maxLength": logChatTarget},
		"question": map[string]any{"type": "string", "maxLength": logChatNote},
	}}}}

var (
	// logChatNoSchema is how a server says that it cannot keep to response_format.
	logChatNoSchema = regexp.MustCompile(`(?i)response_format|json_schema|guided|structured output`)
	// logChatLength is how a server says that the text is too long for it.
	logChatLength = regexp.MustCompile(`(?i)context length|too long|too many tokens|reduce the length`)
)

// logChatCall is one call of the browser on its way to the model server.
type logChatCall struct {
	s         *settings
	info      logChatInfo
	ask       logChatAsk
	prompt    string
	model     *reportModel
	start     time.Time
	tokens    int  // of the prompt
	estimated bool // tokens were estimated, not counted by the server
	watch     *logChatWatch
}

// logChatUsage is what a call used, as the browser gets it.
type logChatUsage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
}

// logChatChoice is the action that the model chose.
type logChatChoice struct {
	Note     string `json:"note"`
	Action   string `json:"action"`
	SQL      string `json:"sql"`
	Target   string `json:"target"`
	Question string `json:"question"`
}

// logChatReply is the answer to an action or notes call. Problem says why the
// model's reply cannot be used, so that the browser asks once more.
type logChatReply struct {
	*logChatChoice
	Text      *string      `json:"text,omitempty"`
	Problem   string       `json:"problem,omitempty"`
	Usage     logChatUsage `json:"usage"`
	Estimated bool         `json:"estimated,omitempty"`
}

func (c *logChatCall) run(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c.tokens, c.estimated = c.count(ctx)
	if c.tokens > c.info.Limit {
		c.tooLong(w, fmt.Sprintf("This call has %s tokens, more than the %s that one call may send.", logChatNumber(c.tokens), logChatNumber(c.info.Limit)))
		return
	}
	c.watchStreams()
	input := c.input()
	if c.ask.Kind == "answer" {
		c.answer(w, ctx, input)
		return
	}
	reply, err := c.send(ctx, input, nil)
	if err != nil {
		c.failed(w, ctx, err)
		return
	}
	answer := logChatReply{}
	answer.Usage, answer.Estimated = c.usage(reply)
	if c.ask.Kind == "notes" {
		text := strings.TrimSpace(logChatThought(reply.text))
		answer.Text = &text
	} else {
		choice, problem := logChatAction(reply.text, reply.finish)
		if answer.Problem = problem; problem == "" {
			answer.logChatChoice = &choice
		}
	}
	respond(w, answer)
}

// count counts the prompt with /tokenize and the message, as the model server
// will see it. If that form is refused it counts the text and adds what the
// template adds; without /tokenize it estimates and adds a quarter.
func (c *logChatCall) count(ctx context.Context) (int, bool) {
	_, form := logChatRemembered(c.s)
	model := c.s.str("report", "model")
	if form == "messages" {
		n, err := c.tokenize(ctx, map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": c.prompt}}})
		if err == nil {
			return n, false
		}
		if form = logChatTokenizer(err, "text"); form == "" {
			return c.estimate(), true
		}
		logChatLearn(c.s, false, form)
	}
	if form == "text" {
		n, err := c.tokenize(ctx, map[string]any{"model": model, "prompt": c.prompt})
		if err == nil {
			return n + logChatTextTokens, false
		}
		if logChatTokenizer(err, "none") != "" {
			logChatLearn(c.s, false, "none")
		}
	}
	return c.estimate(), true
}

func (c *logChatCall) tokenize(ctx context.Context, input map[string]any) (int, error) {
	var reply struct {
		Count  int
		Tokens []int
	}
	if err := c.model.request(ctx, "chat", "/tokenize", input, &reply); err != nil {
		return 0, err
	}
	if n := max(reply.Count, len(reply.Tokens)); n > 0 {
		return n, nil
	}
	return 0, errors.New("/tokenize gave no count")
}

// logChatTokenizer is what a failed count says about /tokenize: "none" when it
// does not exist, refused when it refuses the form that was sent, and "" when
// the server could not answer this time.
func logChatTokenizer(err error, refused string) string {
	var failure *modelError
	if !errors.As(err, &failure) {
		return ""
	}
	switch failure.Status {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return "none"
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return refused
	}
	return ""
}

// estimate is the tokens of the prompt by report.chars_per_token, and a quarter more.
func (c *logChatCall) estimate() int {
	return int(math.Ceil(float64(utf8.RuneCountInString(c.prompt)) / c.s.decimal("report", "chars_per_token") * logChatGuess))
}

// input is the body of the call (section 9.6).
func (c *logChatCall) input() map[string]any {
	input := map[string]any{"model": c.s.str("report", "model"), "messages": []map[string]string{{"role": "user", "content": c.prompt}},
		"max_tokens": c.info.Reply, "temperature": c.s.decimal("report", "temperature")}
	switch c.ask.Kind {
	case "action":
		input["temperature"] = 0
		if noSchema, _ := logChatRemembered(c.s); !noSchema {
			input["response_format"] = logChatSchema
		}
	case "answer":
		input["stream"] = true
		input["stream_options"] = map[string]any{"include_usage": true}
	}
	if effort := c.s.str("report", "reasoning_effort"); effort != "" {
		// vLLM reads reasoning_effort, the Responses style of OpenAI reads reasoning, as the reports send them.
		input["reasoning_effort"] = effort
		input["reasoning"] = map[string]string{"effort": effort}
	}
	return input
}

// send makes the call. A server that refuses response_format gets the same call
// without it, and that is remembered until the settings change.
func (c *logChatCall) send(ctx context.Context, input map[string]any, onText func(string)) (modelReply, error) {
	reply, err := c.model.send(ctx, modelCall{purpose: "chat", input: input, onText: onText})
	var failure *modelError
	if err == nil || input["response_format"] == nil || !errors.As(err, &failure) || !logChatNoSchema.MatchString(failure.Message) {
		return reply, err
	}
	logChatLearn(c.s, true, "")
	without := map[string]any{}
	for key, value := range input {
		if key != "response_format" {
			without[key] = value
		}
	}
	return c.model.send(ctx, modelCall{purpose: "chat", input: without, onText: onText})
}

// usage is what the call used: as the server counted it, or else the estimate.
func (c *logChatCall) usage(reply modelReply) (logChatUsage, bool) {
	if reply.usage.PromptTokens > 0 || reply.usage.CompletionTokens > 0 {
		return logChatUsage{Prompt: reply.usage.PromptTokens, Completion: reply.usage.CompletionTokens}, c.estimated
	}
	written := math.Ceil(float64(utf8.RuneCountInString(reply.text)) / c.s.decimal("report", "chars_per_token"))
	return logChatUsage{Prompt: c.tokens, Completion: int(written)}, true
}

// tooLong refuses the call with 413, the tokens and the limit.
func (c *logChatCall) tooLong(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusRequestEntityTooLarge)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": message, "tokens": c.tokens, "limit": c.info.Limit, "estimated": c.estimated})
}

// failed answers a call that the model server did not answer: 413 when it says
// that the text is too long, otherwise 502 and chat.failed. A browser that went
// away gets nothing.
func (c *logChatCall) failed(w http.ResponseWriter, ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	var failure *modelError
	status := 0
	if errors.As(err, &failure) {
		if logChatLength.MatchString(failure.Message) {
			c.tooLong(w, "The model server says the text is too long: "+failure.Message)
			return
		}
		status = failure.Status
	}
	c.note(err, status)
	answer := map[string]any{"error": "The model server failed: " + err.Error()}
	if status != 0 {
		answer["status"] = status
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
	_ = json.NewEncoder(w).Encode(answer)
}

// note writes chat.failed.
func (c *logChatCall) note(err error, status int) {
	f := fields{"kind": c.ask.Kind, "err": err}
	if status != 0 {
		f["status"] = status
	}
	events.emit(chatFailed, where{}, "A model call of the chat failed: "+err.Error(), f)
}

// logChatAction reads the action of a reply, also behind a <think> block or in
// a code block, and says what is wrong with one that cannot be used.
func logChatAction(text, finish string) (logChatChoice, string) {
	var choice logChatChoice
	if finish == "length" {
		return choice, "The reply was cut off at its token limit."
	}
	body := logChatThought(text)
	start := strings.IndexByte(body, '{')
	if start < 0 {
		return choice, "The reply is not one JSON object."
	}
	var raw map[string]any
	if err := json.NewDecoder(strings.NewReader(body[start:])).Decode(&raw); err != nil {
		return choice, "The reply is not one JSON object: " + err.Error()
	}
	keys := map[string]*string{"note": &choice.Note, "action": &choice.Action, "sql": &choice.SQL, "target": &choice.Target, "question": &choice.Question}
	for key, value := range keys {
		if raw[key] == nil {
			continue
		}
		text, isText := raw[key].(string)
		if !isText {
			return logChatChoice{}, "The reply's " + key + " is not text."
		}
		*value = text
	}
	if !logsContains(logChatActions, choice.Action) {
		return logChatChoice{}, fmt.Sprintf("The reply has the unknown action %q.", choice.Action)
	}
	choice.Note, choice.Question, choice.Target = cutText(choice.Note, logChatNote), cutText(choice.Question, logChatNote), cutText(choice.Target, logChatTarget)
	return choice, ""
}

// logChatThought leaves out the reasoning that some models write before their reply.
func logChatThought(text string) string {
	if i := strings.LastIndex(text, "</think>"); i >= 0 {
		return text[i+len("</think>"):]
	}
	if strings.HasPrefix(strings.TrimSpace(text), "<think>") {
		return ""
	}
	return text
}

// answer streams the answer as JSON lines: its parts, then the end with the
// usage, or the reason why it stopped early. What arrived stays with the browser.
func (c *logChatCall) answer(w http.ResponseWriter, ctx context.Context, input map[string]any) {
	out := &logChatLines{w: w}
	shown := &logChatShown{send: func(text string) { out.line(map[string]string{"text": text}) }}
	reply, err := c.send(ctx, input, shown.add)
	if err != nil && !out.sent {
		c.failed(w, ctx, err)
		return
	}
	shown.end()
	if why := c.stoppedEarly(reply, err); why != "" {
		if ctx.Err() == nil {
			c.note(errors.New(why), 0)
			out.line(map[string]string{"error": "The answer stopped early: " + why})
		}
		return
	}
	usage, estimated := c.usage(reply)
	spent := c.ask.Spent
	calls, prompt, completion := spent.Calls+1, spent.Prompt+usage.Prompt, spent.Completion+usage.Completion
	events.emit(chatAnswered, where{}, fmt.Sprintf("A question about the logs was answered with %d calls and %s tokens", calls, logChatNumber(prompt+completion)),
		fields{"calls": calls, "prompt_tokens": prompt, "completion_tokens": completion, "duration_ms": spent.Ms + time.Since(c.start).Milliseconds()})
	out.line(map[string]any{"end": true, "usage": usage, "estimated": estimated})
}

// stoppedEarly says why a streamed answer did not end as it should, or "".
func (c *logChatCall) stoppedEarly(reply modelReply, err error) string {
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "the connection to the model server broke off."
	case err != nil:
		return err.Error()
	case reply.finish == "length":
		return fmt.Sprintf("it reached its limit of %s tokens.", logChatNumber(c.info.Reply))
	case c.watch != nil && !c.watch.done:
		return "the model server ended the stream without data: [DONE]."
	}
	return ""
}

// logChatLines writes JSON lines and sends each at once.
type logChatLines struct {
	w    http.ResponseWriter
	sent bool
}

func (o *logChatLines) line(value any) {
	if !o.sent {
		o.w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		o.w.WriteHeader(http.StatusOK)
		o.sent = true
	}
	b, _ := json.Marshal(value)
	if _, err := o.w.Write(append(b, '\n')); err == nil {
		_ = http.NewResponseController(o.w).Flush()
	}
}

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
