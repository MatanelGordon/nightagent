package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type decision struct {
	What string `json:"what"`
	Why  string `json:"why"`
}
type summary struct {
	Title          string     `json:"title"`
	TLDR           string     `json:"tldr"`
	Decisions      []decision `json:"decisions"`
	NeedsAttention []string   `json:"needs_attention"`
	LeftUndone     []string   `json:"left_undone"`
	Notes          string     `json:"notes"`
	plain          bool       // the model did not give this form, so it holds plain text
}
type reportModel struct {
	s                    *settings
	client               *http.Client
	calls                int
	usage                modelUsage
	tokenizerUnavailable bool
	at                   where // the step of a report, for the records of its calls
}

func newReportModel(s *settings) *reportModel {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &reportModel{s: s, client: &http.Client{Transport: transport, Timeout: s.duration("report", "request_timeout"), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// completions is the endpoint of an answer.
const completions = "/v1/chat/completions"

// post sends one request to the model server. It returns the response of a
// 200, or an error with the status and the message of the server.
func (m *reportModel) post(ctx context.Context, endpoint string, input any) (*http.Response, error) {
	base := strings.TrimRight(m.s.str("report", "url"), "/")
	if base == "" {
		return nil, errors.New("report.url is not configured")
	}
	base = strings.TrimSuffix(base, "/v1")
	b, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token := m.s.str("report", "token"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
		return nil, newModelError(endpoint, response.StatusCode, body)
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
// FastAPI write it, or from text or HTML, and cuts it so that the whole error
// has at most 300 characters.
func newModelError(endpoint string, status int, body []byte) *modelError {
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
			text = jsonText(inner["message"])
		case reply.Error != nil:
			text = jsonText(reply.Error)
		case reply.Detail != nil:
			text = jsonText(reply.Detail)
		}
	} else {
		text = html.UnescapeString(markup.ReplaceAllString(string(body), " "))
	}
	failure := &modelError{Endpoint: endpoint, Status: status}
	failure.Message = cutText(strings.Join(strings.Fields(text), " "), maxErrorChars-utf8.RuneCountInString(failure.Error())-2)
	return failure
}

// jsonText is a JSON value as text: a string as it is, anything else as JSON.
func jsonText(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	b, _ := json.Marshal(value)
	return string(b)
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
		reply, err = readReply(response, c.onText)
		response.Body.Close()
	}
	m.called(c.purpose, completions, start, statusOf(response, err), reply.usage)
	return reply, err
}

// readReply reads an answer as one JSON object, or as a stream of server-sent
// events when the server streams.
func readReply(response *http.Response, onText func(string)) (modelReply, error) {
	if onText != nil && strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		return readStream(response.Body, onText)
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

// readStream reads the parts of a streamed answer until [DONE].
func readStream(body io.Reader, onText func(string)) (modelReply, error) {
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
			return reply, fmt.Errorf("the model server sent a broken part: %w", err)
		}
		if len(part.Error) > 0 && string(part.Error) != "null" {
			return reply, fmt.Errorf("the model server stopped: %s", cutText(string(part.Error), maxErrorChars))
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
	return reply, scanner.Err()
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
	return fmt.Sprintf("%.8f", *u.Cost)
}

func (m *reportModel) complete(ctx context.Context, text string) (string, error) {
	return m.ask(ctx, "report", text)
}

// ask sends one question with the settings of the report model.
func (m *reportModel) ask(ctx context.Context, purpose, text string) (string, error) {
	data := map[string]any{"model": m.s.str("report", "model"), "messages": []map[string]string{{"role": "user", "content": text}}, "max_tokens": m.s.integer("report", "reserved_output"), "temperature": m.s.decimal("report", "temperature")}
	if effort := m.s.str("report", "reasoning_effort"); effort != "" {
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
		if m.request(ctx, "report", "/tokenize", map[string]string{"model": m.s.str("report", "model"), "prompt": text}, &reply) == nil {
			if n := max(reply.Count, len(reply.Tokens)); n > 0 {
				return n
			}
		} else {
			m.tokenizerUnavailable = true
		}
	}
	return int(math.Ceil(float64(len(text)) / m.s.decimal("report", "chars_per_token")))
}
func chunk(text string, limit int, count func(string) int) ([]string, error) {
	if limit < 1 {
		return nil, errors.New("prompt template exceeds available context")
	}
	var chunks []string
	for len(text) > 0 {
		if count(text) <= limit {
			chunks = append(chunks, text)
			break
		}
		low, high := 1, len(text)
		for low <= high {
			middle := low + (high-low)/2
			if count(text[:middle]) <= limit {
				low = middle + 1
			} else {
				high = middle - 1
			}
		}
		cut := high
		for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut--
		}
		if cut == 0 {
			return nil, errors.New("a character exceeds the context budget")
		}
		for _, boundary := range []string{"\n\n", "\n", " "} {
			if i := strings.LastIndex(text[:cut], boundary); i >= cut/2 {
				cut = i + len(boundary)
				break
			}
		}
		chunks = append(chunks, text[:cut])
		text = text[cut:]
	}
	return chunks, nil
}
func parseSummary(raw string) (summary, error) {
	var data summary
	var schema struct {
		Title     *string `json:"title"`
		TLDR      *string `json:"tldr"`
		Decisions *[]struct {
			What *string
			Why  *string
		} `json:"decisions"`
		NeedsAttention *[]string `json:"needs_attention"`
		LeftUndone     *[]string `json:"left_undone"`
		Notes          *string   `json:"notes"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&schema); err != nil {
		return data, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return data, errors.New("unexpected text after summary JSON")
	}
	if schema.Title == nil || schema.TLDR == nil || schema.Decisions == nil || schema.NeedsAttention == nil || schema.LeftUndone == nil || schema.Notes == nil || strings.TrimSpace(*schema.Title) == "" || strings.TrimSpace(*schema.TLDR) == "" {
		return data, errors.New("summary requires title, tldr, decisions, needs_attention, left_undone and notes")
	}
	for _, d := range *schema.Decisions {
		if d.What == nil || d.Why == nil {
			return data, errors.New("each decision requires what and why")
		}
	}
	return data, json.Unmarshal([]byte(raw), &data)
}
func (m *reportModel) summarize(ctx context.Context, source string) (summary, error) {
	templates := map[string]string{}
	for _, key := range []string{"map", "reduce", "final"} {
		b, err := os.ReadFile(m.s.path(m.s.str("report", key+"_template")))
		if err != nil {
			return summary{}, err
		}
		templates[key] = string(b)
		if !strings.Contains(string(b), "{input}") {
			return summary{}, fmt.Errorf("%s template needs {input}", key)
		}
	}
	limit := m.s.integer("report", "context_window") - m.s.integer("report", "reserved_output") - 64
	count := func(text string) int { return m.tokens(ctx, text) }
	pass := func(key, input string) (string, error) {
		pattern := templates[key]
		chunks, err := chunk(input, limit, func(part string) int { return count(strings.ReplaceAll(pattern, "{input}", part)) })
		if err != nil {
			return "", err
		}
		var results []string
		for _, part := range chunks {
			text, err := m.complete(ctx, strings.ReplaceAll(pattern, "{input}", part))
			if err != nil {
				return "", err
			}
			results = append(results, text)
		}
		return strings.Join(results, "\n\n"), nil
	}
	final := templates["final"]
	render := func(input string) string { return strings.ReplaceAll(final, "{input}", input) }
	mapped := source
	if count(render(source)) > limit-200 {
		var err error
		mapped, err = pass("map", source)
		if err != nil {
			return summary{}, err
		}
	}
	for rounds := 0; count(render(mapped)) > limit-200; rounds++ {
		if rounds == 12 {
			return summary{}, errors.New("summary did not converge within 12 reduction rounds")
		}
		reduced, err := pass("reduce", mapped)
		if err != nil {
			return summary{}, err
		}
		if len(reduced) >= len(mapped) {
			pieces, err := chunk(mapped, limit-200, func(part string) int { return count(render(part)) })
			if err != nil {
				return summary{}, err
			}
			return summary{Title: "Step summary", TLDR: pieces[0], Notes: "The report model did not compress the complete source. See raw output for full details.", plain: true}, nil
		}
		mapped = reduced
	}
	question := render(mapped)
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := m.complete(ctx, question)
		if err != nil {
			return summary{}, err
		}
		data, err := parseSummary(raw)
		if err == nil {
			return data, nil
		}
		detail := err.Error()
		if len(detail) > 220 {
			detail = detail[:220]
		}
		question = render(mapped) + "\nReturn only valid JSON. Correct this validation error: " + detail
		if count(question) > limit {
			break
		}
	}
	return summary{Title: "Step summary", TLDR: mapped, plain: true}, nil
}

type span struct {
	Label, Class string
	Width        float64
}
type reportData struct {
	Run                       string
	Step                      step
	Summary                   summary
	Timeline                  []span
	Model                     string
	Calls                     int
	Raw, Detail, Rerun, Patch string
	Font                      template.CSS
	PullRequests              []string
	Usage                     modelUsage
}

func timeline(p step) []span {
	var result []span
	total := p.Finished.Sub(p.Started)
	if total <= 0 {
		return result
	}
	for i := 0; i+1 < len(p.Events); i++ {
		a, b := p.Events[i], p.Events[i+1]
		duration := b.At.Sub(a.At)
		if a.At.Before(p.Started) || !a.At.Before(p.Finished) || duration <= 0 {
			continue
		}
		class, label := "idle", "Queued"
		if a.Status == "running" {
			class, label = "work", "Working"
		}
		if a.Status == "waiting_for_budget" {
			class, label = "wait", "Waiting for budget"
		}
		result = append(result, span{fmt.Sprintf("%s · %s", label, duration.Round(time.Second)), class, 100 * float64(duration) / float64(total)})
	}
	return result
}
func reportFont() template.CSS {
	b, err := assets.ReadFile("web/fonts/inter.woff2")
	if err != nil {
		return ""
	}
	return template.CSS("@font-face{font-family:Inter;src:url(data:font/woff2;base64," + base64.StdEncoding.EncodeToString(b) + ") format('woff2');font-weight:100 900;font-display:swap}")
}
func (e *engine) launchReport(r *run, p *step) {
	j := job{r.ID, p.Name}
	e.reports[j] = true
	p.Report = "generating"
	e.persist(r)
	s := e.s
	model := e.model(s)
	model.at = where{Run: r.ID, Step: p.Name}
	copyStep := *p
	copyStep.Events = append([]event(nil), p.Events...)
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		start := time.Now()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		finished := make(chan struct{})
		defer close(finished)
		go func() {
			select {
			case <-e.stop:
				cancel()
			case <-finished:
			}
		}()
		gaps, err := makeReport(ctx, s, j, copyStep, model)
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.reports, j)
		if err != nil {
			p.Report = "queued"
			p.ReportNext = time.Now().Add(s.duration("report", "retry_interval"))
			p.Events = append(p.Events, event{At: time.Now(), Status: "report_error", Note: err.Error()})
			if ctx.Err() == nil { // a stop is no failure: the report is made after the start
				noteReportFailed(p, model, err)
			}
		} else {
			p.Report = "ready"
			p.ReportAt = time.Now()
			p.ReportNext = time.Time{}
			noteReportReady(p, s, model, gaps, start)
		}
		e.persist(r)
		e.updateIndex(r)
		e.notify()
	}()
}

// noteReportFailed writes that a report failed and when it is tried again.
func noteReportFailed(p *step, model *reportModel, err error) {
	failed := fields{"retry_at": p.ReportNext.UTC(), "calls": model.calls, "err": err}
	if status := statusOf(nil, err); status != 0 {
		failed["status"] = status
	}
	events.emit(reportFailed, model.at, fmt.Sprintf("The report of %s failed and is tried again at %s: %v", stepTitle(p), clock(model.s, p.ReportNext), err), failed)
}

// noteReportReady writes that a report is ready, and what it lacks if anything.
func noteReportReady(p *step, s *settings, model *reportModel, gaps reportGaps, start time.Time) {
	ready := fields{"duration_s": secondsSince(start, time.Now()), "calls": model.calls, "model": s.str("report", "model"), "estimated_tokens": model.tokenizerUnavailable}
	if model.usage.PromptTokens > 0 {
		ready["prompt_tokens"] = model.usage.PromptTokens
	}
	if model.usage.CompletionTokens > 0 {
		ready["completion_tokens"] = model.usage.CompletionTokens
	}
	events.emit(reportReady, model.at, fmt.Sprintf("The report of %s is ready after %d calls to the model", stepTitle(p), model.calls), ready)
	if len(gaps.missing) > 0 {
		events.emit(reportIncomplete, model.at, fmt.Sprintf("The report of %s was made without its %s", stepTitle(p), strings.Join(gaps.missing, ", ")), fields{"missing": gaps.missing, "err": strings.Join(gaps.why, "; ")})
	}
}

// reportGaps is what a report could not be made from, and why.
type reportGaps struct{ missing, why []string }

func (g *reportGaps) add(missing, why string) {
	g.missing = append(g.missing, missing)
	g.why = append(g.why, why)
}

var githubPullRequest = regexp.MustCompile(`https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*\b`)
var fencedPatch = regexp.MustCompile("(?ms)^\x60\x60\x60(?:diff|patch)[ \t]*\r?\n.*?^\x60\x60\x60[ \t]*(?:\r?\n|$)")

func reportText(text string) string {
	return strings.TrimSpace(fencedPatch.ReplaceAllString(text, ""))
}

func pullRequests(text string) []string {
	var links []string
	seen := map[string]bool{}
	// Parse the entire matched URL so a link cannot carry credentials or a different host.
	for _, link := range githubPullRequest.FindAllString(text, -1) {
		parsed, err := url.Parse(link)
		if err == nil && parsed.Host == "github.com" && !seen[link] {
			seen[link] = true
			links = append(links, link)
		}
	}
	return links
}

// makeReport writes the report of a step, and says what it could not be made from.
func makeReport(ctx context.Context, s *settings, j job, p step, model *reportModel) (reportGaps, error) {
	base := s.str("server", "base_path")
	root := filepath.Join(s.folder("results"), j.run)
	var input strings.Builder
	var gaps reportGaps
	raw, err := os.ReadFile(filepath.Join(root, outputName(j.step, ".md")))
	if err != nil && (p.Status == "done" || !errors.Is(err, os.ErrNotExist)) { // a step that failed may have no answer
		gaps.add("answer", "the answer could not be read: "+err.Error())
	}
	final := reportText(string(raw))
	readSession(&input, filepath.Join(root, ".state", j.step+".log"), p, final, &gaps)
	input.WriteString("\nFinal result:\n")
	input.WriteString(final)
	defer model.client.CloseIdleConnections()
	data, err := model.summarize(ctx, input.String())
	if err != nil {
		return gaps, err
	}
	if data.plain {
		gaps.add("summary", "the model did not give the summary in its form, so the report shows the plain text")
	}
	report := reportData{Run: j.run, Step: p, Summary: data, Model: s.str("report", "model"), Calls: model.calls, Usage: model.usage, Timeline: timeline(p), Font: reportFont(), PullRequests: pullRequests(final),

		Raw:    "../../results/" + url.PathEscape(j.run) + "/" + url.PathEscape(outputName(j.step, ".md")),
		Detail: base + "/#step/" + url.PathEscape(j.run) + "/" + url.PathEscape(j.step),
		Rerun:  base + "/#step/" + url.PathEscape(j.run) + "/" + url.PathEscape(j.step) + "/rerun"}
	if _, statErr := os.Stat(filepath.Join(root, outputName(j.step, ".diff"))); statErr == nil {
		report.Patch = "../../results/" + url.PathEscape(j.run) + "/" + url.PathEscape(outputName(j.step, ".diff"))
	}
	t, err := template.ParseFiles(s.path(s.str("report", "html_template")))
	if err != nil {
		return gaps, err
	}
	var b bytes.Buffer
	if err = t.Execute(&b, report); err != nil {
		return gaps, err
	}
	return gaps, atomic(filepath.Join(s.folder("responses"), j.run, outputName(j.step, ".html")), b.Bytes(), 0640)
}

// readSession adds what the session of a step says to the input of its
// report: NightAgent's lines, errors and the texts of the agent.
func readSession(input *strings.Builder, path string, p step, final string, gaps *reportGaps) {
	if p.Output != nil && p.Output.State == "removed" {
		gaps.add("session_removed", fmt.Sprintf("the session was removed %d days after the run", p.Output.KeepDays))
		return
	}
	if p.Output != nil && p.Output.State == "cut" {
		gaps.add("session_cut", fmt.Sprintf("the session was cut at its limit of %d MB per attempt", p.Output.LimitMB))
	}
	f, err := os.Open(path)
	if err != nil {
		gaps.add("session", "the session could not be read: "+err.Error())
		return
	}
	defer f.Close()
	seen := map[string]bool{final: true, "": true}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 65536), 32<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "[NightAgent]") || strings.HasPrefix(line, "[stderr]") {
			input.WriteString(line + "\n")
		}
		for _, text := range readHarnessLine(line).texts {
			if text = reportText(text); !seen[text] {
				seen[text] = true
				input.WriteString(text + "\n\n")
			}
		}
	}
	if err = scanner.Err(); err != nil {
		gaps.add("session", "the session could be read only in part: "+err.Error())
	}
}

var indexTemplate = template.Must(template.New("index").Funcs(template.FuncMap{
	"reportName": func(name string) string { return outputName(name, ".html") },
	"rawName":    func(name string) string { return outputName(name, ".md") },
	"label":      func(status string) string { return strings.ReplaceAll(status, "_", " ") },
}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Night overview · {{.ID}}</title>
<style>
:root{color-scheme:light;font-family:Inter,system-ui,sans-serif;background:#f3f4f8;color:#171a33}
*{box-sizing:border-box}body{margin:0}main{max-width:920px;margin:auto;padding:32px 20px 48px}
header{background:#171833;color:#f9f9ff;border-left:5px solid #e4b752;border-radius:16px;padding:26px 28px;margin-bottom:18px}
header p{margin:0;color:#f6cc79;font-size:.78rem;font-weight:700}h1{margin:8px 0 0;font-size:clamp(1.5rem,4vw,2.2rem);letter-spacing:-.03em;overflow-wrap:anywhere}
article{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:12px;background:#fff;border:1px solid #dadde9;border-radius:12px;padding:16px 18px;margin:10px 0}
strong{overflow-wrap:anywhere}small{display:block;margin-top:4px;color:#565c76}nav{display:flex;flex-wrap:wrap;align-items:center;gap:8px}
a{border:1px solid #d7d4ee;border-radius:8px;padding:7px 11px;color:#46358d;font-size:.85rem;font-weight:700;text-decoration:none}a:hover{text-decoration:underline}a:focus-visible{outline:2px solid #5544a9;outline-offset:3px}
.state{font-size:.85rem;text-transform:capitalize}.done{color:#19714a}.failed,.canceled{color:#a52a35}
</style>
</head>
<body>
<main>
<header><p>NightAgent · Night overview</p><h1>{{.ID}}</h1></header>
{{range .Steps}}<article><div><strong>{{.Slug}}</strong><small>Chain {{.Chain}} · {{.Attempts}} {{if eq .Attempts 1}}attempt{{else}}attempts{{end}} · {{.Waits}} {{if eq .Waits 1}}budget wait{{else}}budget waits{{end}}</small></div>
<nav aria-label="{{.Slug}}"><span class="state {{.Status}}">{{label .Status}}</span>{{if eq .Report "ready"}}<a href="{{reportName .Name}}">Report</a>{{end}}{{if .Page}}<a href="../../pages/{{$.ID}}/{{reportName .Name}}">Page</a>{{end}}{{if eq .Status "done"}}<a href="../../results/{{$.ID}}/{{rawName .Name}}">Raw output</a>{{end}}</nav></article>
{{end}}</main>
</body>
</html>
`))

func (e *engine) indexPath(r *run) string {
	return filepath.Join(e.s.folder("responses"), r.ID, "index.html")
}
func (e *engine) updateIndex(r *run) {
	var b bytes.Buffer
	err := indexTemplate.Execute(&b, r)
	if err == nil {
		if current, readErr := os.ReadFile(e.indexPath(r)); readErr == nil && bytes.Equal(current, b.Bytes()) {
			return
		}
		err = atomic(e.indexPath(r), b.Bytes(), 0640)
	}
	if err != nil {
		events.emit(runOverviewFailed, where{Run: r.ID}, fmt.Sprintf("The overview page of run %s could not be written", r.ID), fields{"file": e.indexPath(r), "err": savedError(e.indexPath(r), err)})
	}
}
