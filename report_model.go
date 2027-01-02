package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type reportModel struct {
	s                    *settings
	config               modelConfig
	client               *http.Client
	calls                int
	usage                modelUsage
	tokenizerUnavailable bool
	at                   where // the step of a report, for the records of its calls
}

type hiddenModelClientError struct {
	err  error
	text string
}

func (e hiddenModelClientError) Error() string { return e.text }
func (e hiddenModelClientError) Unwrap() error { return e.err }

func (m *reportModel) hideClientError(err error) error {
	if err == nil {
		return nil
	}
	values := append(extraHeaderSecrets(m.config.ExtraHeaders, true), m.config.Token)
	if written, decoded, ok := modelURLCredential(m.config.URL); ok {
		values = append(values, written, decoded)
	}
	return hiddenModelClientError{err: err, text: newScrubber(values).text(err.Error())}
}

// scrubber hides the secrets of the log and every header value of this model,
// because a server may repeat what it got in its error.
func (m *reportModel) scrubber() *scrubber {
	return events.scrubber(extraHeaderSecrets(m.config.ExtraHeaders, true)...)
}

func newReportModel(s *settings) *reportModel {
	config, _ := s.modelFor("report")
	model := newModelClient(config)
	selected := *s
	selected.values = cloneConfig(s.values)
	selected.setReportModel(config)
	model.s = &selected
	return model
}

func newModelClient(config modelConfig) *reportModel {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &reportModel{config: config, client: &http.Client{Transport: transport, Timeout: config.RequestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// completions is the endpoint of an answer.
const completions = "/v1/chat/completions"

// post sends one request to the model server. It returns the response of a
// 200, or an error with the status and the message of the server.
func (m *reportModel) post(ctx context.Context, endpoint string, input any) (*http.Response, error) {
	base := strings.TrimRight(m.config.URL, "/")
	if base == "" {
		return nil, errors.New("report.url is not configured")
	}
	base = strings.TrimSuffix(base, "/v1")
	b, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	if endpoint == completions {
		if b, err = withExtraBody(b, m.config.ExtraBody); err != nil {
			return nil, fmt.Errorf("the extra body of the model: %w", err)
		}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token := m.config.Token; token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	applyExtraHeaders(req.Header, m.config.ExtraHeaders)
	response, err := m.client.Do(req)
	if err != nil {
		return nil, m.hideClientError(err)
	}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
		return nil, newModelError(endpoint, response.StatusCode, body, m.scrubber())
	}
	return response, nil
}

// request sends one request and decodes its JSON answer.
func (m *reportModel) request(ctx context.Context, purpose, endpoint string, input, output any) error {
	start := time.Now()
	response, err := m.post(ctx, endpoint, input)
	if err == nil {
		err = json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(output)
		response.Body.Close()
	}
	m.called(purpose, endpoint, start, statusOf(response, err), modelUsage{})
	return err
}

// statusOf is the HTTP status of a call, or 0 when the server did not answer.
func statusOf(response *http.Response, err error) int {
	var failure *modelError
	if errors.As(err, &failure) {
		return failure.Status
	}
	if response != nil {
		return response.StatusCode
	}
	return 0
}

// called writes model.called for one call to the model server.
func (m *reportModel) called(purpose, endpoint string, start time.Time, status int, usage modelUsage) {
	f := fields{"endpoint": endpoint, "duration_ms": time.Since(start).Milliseconds(), "purpose": purpose}
	if status != 0 {
		f["status"] = status
	}
	if usage.PromptTokens > 0 {
		f["prompt_tokens"] = usage.PromptTokens
	}
	if usage.CompletionTokens > 0 {
		f["completion_tokens"] = usage.CompletionTokens
	}
	events.emit(modelCalled, m.at, fmt.Sprintf("The model server was called at %s for a %s", endpoint, purpose), f)
}

// The most of an answer that is not 200 that is read, and of the error it gives.
const (
	maxErrorBody  = 64 << 10
	maxErrorChars = 300
)

// modelError is an answer of the model server that is not 200: its status and
// its own words.
type modelError struct {
	Endpoint string
	Status   int
	Message  string
}

func (e *modelError) Error() string {
	text := fmt.Sprintf("model endpoint %s returned HTTP %d", e.Endpoint, e.Status)
	if e.Message != "" {
		text += ": " + e.Message
	}
	return text
}

var markup = regexp.MustCompile(`<[^>]*>`)

// newModelError reads the message of the server from JSON as vLLM, OpenAI and
// FastAPI write it, or from text or HTML. It hides known secrets, because the
// message goes to the browser, and then cuts it so that the whole error has at
// most 300 characters.
func newModelError(endpoint string, status int, body []byte, hide *scrubber) *modelError {
	var reply struct {
		Message string `json:"message"`
		Error   any    `json:"error"`
		Detail  any    `json:"detail"`
	}
	text := ""
	if json.Unmarshal(body, &reply) == nil {
		inner, _ := reply.Error.(map[string]any)
		switch {
		case reply.Message != "":
			text = reply.Message
		case inner["message"] != nil:
			text = jsonText(inner["message"], hide)
		case reply.Error != nil:
			text = jsonText(reply.Error, hide)
		case reply.Detail != nil:
			text = jsonText(reply.Detail, hide)
		}
	} else {
		text = html.UnescapeString(markup.ReplaceAllString(string(body), " "))
	}
	failure := &modelError{Endpoint: endpoint, Status: status}
	text = hide.fresh().text(text)
	failure.Message = cutText(strings.Join(strings.Fields(text), " "), maxErrorChars-utf8.RuneCountInString(failure.Error())-2)
	return failure
}

// jsonText is a JSON value as text: a string as it is, anything else as JSON
// whose texts had their secrets hidden after they were decoded, so that a
// secret that JSON writes in another form, with \" or \u0026, is found too.
func jsonText(value any, hide *scrubber) string {
	if text, ok := value.(string); ok {
		return text
	}
	return hiddenJSON(value, hide)
}

// hiddenJSON is a decoded JSON value as JSON again, with the secrets of each
// text hidden.
func hiddenJSON(value any, hide *scrubber) string {
	var b strings.Builder
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(hideDecoded(value, hide))
	return strings.TrimSuffix(b.String(), "\n")
}

// hideDecoded is a decoded JSON value with the secrets of each text and key hidden.
func hideDecoded(value any, s *scrubber) any {
	switch v := value.(type) {
	case string:
		return s.fresh().text(v)
	case []any:
		hidden := make([]any, len(v))
		for i, item := range v {
			hidden[i] = hideDecoded(item, s)
		}
		return hidden
	case map[string]any:
		hidden := make(map[string]any, len(v))
		for key, item := range v {
			hidden[s.fresh().text(key)] = hideDecoded(item, s)
		}
		return hidden
	}
	return value
}

// modelCall is one call to the model server: for a report, the chat or the
// connection test.
type modelCall struct {
	purpose string         // report, chat, test
	input   map[string]any // the body; the chat adds response_format, stream, stream_options
	onText  func(string)   // set: the answer is streamed
}

// modelReply is the answer of one call.
type modelReply struct {
	text, finish string
	usage        modelUsage
}

// send is the one way to call the model server for an answer. Its error has the
// status and the message of the server. With onText the answer is streamed and
// each part goes to onText as it arrives. It gives up when ctx ends.
func (m *reportModel) send(ctx context.Context, c modelCall) (modelReply, error) {
	start := time.Now()
	input := c.input
	if c.onText != nil && input["stream"] == nil {
		input = map[string]any{"stream": true}
		for key, value := range c.input {
			input[key] = value
		}
	}
	response, err := m.post(ctx, completions, input)
	var reply modelReply
	if err == nil {
		reply, err = readReply(response, c.onText, m.scrubber)
		response.Body.Close()
	}
	m.called(c.purpose, completions, start, statusOf(response, err), reply.usage)
	return reply, err
}

// readReply reads an answer as one JSON object, or as a stream of server-sent
// events when the server streams.
func readReply(response *http.Response, onText func(string), hide func() *scrubber) (modelReply, error) {
	if onText != nil && strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		return readStream(response.Body, onText, hide)
	}
	var body struct {
		Choices []struct {
			Message      struct{ Content string }
			FinishReason string `json:"finish_reason"`
		}
		Usage modelUsage
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&body); err != nil {
		return modelReply{}, err
	}
	reply := modelReply{usage: body.Usage}
	if len(body.Choices) > 0 {
		reply.text, reply.finish = body.Choices[0].Message.Content, body.Choices[0].FinishReason
	}
	if onText != nil {
		onText(reply.text)
	}
	return reply, nil
}

// streamStopped is an error of a stream that the model server had begun.
type streamStopped struct{ error }

func (s streamStopped) Unwrap() error { return s.error }

// readStream reads the parts of a streamed answer until [DONE]. The server's
// own words in an error line have known secrets hidden before they are cut.
func readStream(body io.Reader, onText func(string), hide func() *scrubber) (modelReply, error) {
	var reply modelReply
	var text strings.Builder
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data:")
		if data = strings.TrimSpace(data); !ok || data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var part struct {
			Choices []struct {
				Delta        struct{ Content string }
				FinishReason string `json:"finish_reason"`
			}
			Usage *modelUsage
			Error json.RawMessage
		}
		if err := json.Unmarshal([]byte(data), &part); err != nil {
			return reply, streamStopped{fmt.Errorf("the model server sent a broken part: %w", err)}
		}
		if len(part.Error) > 0 && string(part.Error) != "null" {
			return reply, streamStopped{fmt.Errorf("the model server stopped: %s", cutText(streamError(part.Error, hide()), maxErrorChars))}
		}
		if part.Usage != nil {
			reply.usage = *part.Usage
		}
		for _, choice := range part.Choices {
			if choice.Delta.Content != "" {
				text.WriteString(choice.Delta.Content)
				onText(choice.Delta.Content)
			}
			if choice.FinishReason != "" {
				reply.finish = choice.FinishReason
			}
		}
	}
	reply.text = text.String()
	if err := scanner.Err(); err != nil {
		return reply, streamStopped{err}
	}
	return reply, nil
}

// streamError is the error of a stream with its secrets hidden after it was
// decoded, as JSON as the server sent it.
func streamError(raw json.RawMessage, hide *scrubber) string {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return hide.text(string(raw))
	}
	return hiddenJSON(value, hide)
}

type modelUsage struct {
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
	Cost             *float64 `json:"cost"`
}

func (u modelUsage) CostLabel() string {
	if u.Cost == nil {
		return ""
	}
	return humanCost(*u.Cost)
}

func (m *reportModel) complete(ctx context.Context, text string) (string, error) {
	return m.ask(ctx, "report", text)
}

// ask sends one question with the settings of the report model.
func (m *reportModel) ask(ctx context.Context, purpose, text string) (string, error) {
	data := map[string]any{"model": m.config.Model, "messages": []map[string]string{{"role": "user", "content": text}}, "max_tokens": m.config.ReservedOutput, "temperature": m.config.Temperature}
	if effort := m.config.ReasoningEffort; effort != "" {
		// vLLM reads reasoning_effort, the Responses style of OpenAI reads reasoning.
		data["reasoning"] = map[string]string{"effort": effort}
		data["reasoning_effort"] = effort
	}
	m.calls++
	reply, err := m.send(ctx, modelCall{purpose: purpose, input: data})
	if err != nil {
		return "", err
	}
	m.usage.PromptTokens += reply.usage.PromptTokens
	m.usage.CompletionTokens += reply.usage.CompletionTokens
	if reply.usage.Cost != nil {
		if m.usage.Cost == nil {
			m.usage.Cost = new(float64)
		}
		*m.usage.Cost += *reply.usage.Cost
	}
	if reply.finish == "length" && strings.TrimSpace(reply.text) == "" {
		return "", errors.New("model exhausted its output budget before returning text")
	}
	if strings.TrimSpace(reply.text) == "" {
		return "", errors.New("model returned no text")
	}
	return reply.text, nil
}
func (m *reportModel) tokens(ctx context.Context, text string) int {
	if !m.tokenizerUnavailable {
		var reply struct {
			Count  int
			Tokens []int
		}
		if m.request(ctx, "report", "/tokenize", map[string]string{"model": m.config.Model, "prompt": text}, &reply) == nil {
			if n := max(reply.Count, len(reply.Tokens)); n > 0 {
				return n
			}
		} else {
			m.tokenizerUnavailable = true
		}
	}
	return int(math.Ceil(float64(len(text)) / m.config.CharsPerToken))
}
