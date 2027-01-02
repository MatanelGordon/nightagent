package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tests of one model call of the chat (tests.md, section 4, page-chat), against
// build/fake-vllm, which counts tokens as three bytes and lists what it got at
// GET /calls.

const (
	chatTestOverview = "RANGE 2026-12-17 08:00 to 2026-12-18 08:00 Asia/Jerusalem, now 2026-12-18 08:12\nCOMPLETE yes\n" +
		"RUNS 2026-12-18_1700: 10 steps, 9 done, 1 failed, 17:00 to 02:31\nFAILED [#1204] 02a-refactor.md 21:04 after 4 attempts: tests failed"
	chatTestWhy     = "Why did 02a-refactor fail?"
	chatTestRows    = "RESULT sql: rows 1-2 of 2\nid | time | message\n2210 | 21:03:59 | Bash failed (exit 1): npm test\n2214 | 21:04:01 | Bash failed (exit 2): npm run lint"
	chatTestReadOne = "- read 2210: part 1 of 2"
	chatTestEffort  = "high"
	chatTestTemp    = 0.7
)

// chatTestEngine is a service whose Activity inquiry model is the stand-in at url, with
// the chat template of the repository.
func chatTestEngine(t *testing.T, url string, extra func(config)) (*engine, *settings) {
	t.Helper()
	cwd, err := os.Getwd()
	must(t, err)
	e, s, _ := logsFixture(t, "", func(c config) {
		c["report"]["url"] = url
		c["report"]["context_window"] = 64000
		c["report"]["reserved_output"] = 4096
		c["report"]["temperature"] = chatTestTemp
		c["logs"]["chat_template"] = filepath.Join(cwd, "templates", "logs-chat.txt")
		if extra != nil {
			extra(c)
		}
	})
	e.mu.Lock()
	e.model = newReportModel
	e.mu.Unlock()
	return e, s
}

// chatTestAsk is a chat call of one kind about the failed step; changes replace fields.
func chatTestAsk(kind string, changes map[string]any) map[string]any {
	ask := map[string]any{"kind": kind, "overview": chatTestOverview, "history": "", "question": chatTestWhy, "work": "", "results": "",
		"lookups_left": 7, "part": 0, "parts": 0, "look_for": "", "spent": map[string]any{"calls": 0, "prompt": 0, "completion": 0, "ms": 0}}
	if kind == "notes" {
		ask["part"], ask["parts"], ask["look_for"], ask["results"] = 1, 2, "failed commands", chatTestRows
	}
	for key, value := range changes {
		ask[key] = value
	}
	return ask
}

// chatTestPost sends one chat call to the service and gives its answer.
func chatTestPost(t *testing.T, e *engine, body any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	must(t, err)
	response := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/api/logs/chat", bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	e.handler().ServeHTTP(response, request)
	return response
}

// chatTestCall is what the stand-in lists at GET /calls for one call.
type chatTestCall struct {
	Kind      string          `json:"kind"`
	Tokens    int             `json:"tokens"`
	MaxTokens int             `json:"max_tokens"`
	HasSchema bool            `json:"has_schema"`
	Stream    bool            `json:"stream"`
	Body      json.RawMessage `json:"body"`
}

// sent is the body of the call as the model server got it.
func (c chatTestCall) sent(t *testing.T) map[string]any {
	t.Helper()
	var body map[string]any
	must(t, json.Unmarshal(c.Body, &body))
	return body
}

// prompt is the one user message of the call.
func (c chatTestCall) prompt(t *testing.T) string {
	t.Helper()
	messages, _ := c.sent(t)["messages"].([]any)
	if len(messages) != 1 {
		t.Fatalf("%d messages, want one", len(messages))
	}
	message, _ := messages[0].(map[string]any)
	if message["role"] != "user" {
		t.Errorf("the message has the role %v, want user", message["role"])
	}
	text, _ := message["content"].(string)
	return text
}

func chatTestCalls(t *testing.T, url string) []chatTestCall {
	t.Helper()
	response, err := http.Get(url + "/calls")
	must(t, err)
	defer response.Body.Close()
	var calls []chatTestCall
	must(t, json.NewDecoder(response.Body).Decode(&calls))
	return calls
}

func chatTestForget(t *testing.T, url string) {
	t.Helper()
	request, err := http.NewRequest("DELETE", url+"/calls", nil)
	must(t, err)
	response, err := http.DefaultClient.Do(request)
	must(t, err)
	response.Body.Close()
}

// chatTestReply is the answer of an action or notes call.
type chatTestReply struct {
	Note, Action, SQL, Target, Question string
	Text, Problem, Error, Code          string
	Usage                               struct{ Prompt, Completion int }
	Estimated                           bool
	Tokens, Limit, Status               int
}

func chatTestDecode(t *testing.T, response *httptest.ResponseRecorder) chatTestReply {
	t.Helper()
	var reply chatTestReply
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil {
		t.Fatalf("%d %s: %v", response.Code, response.Body, err)
	}
	return reply
}

// chatTestLine is one JSON line of a streamed answer.
type chatTestLine struct {
	Text, Error string
	End         bool
	Usage       *struct{ Prompt, Completion int }
	Estimated   bool
}

func chatTestLines(t *testing.T, body io.Reader) []chatTestLine {
	t.Helper()
	var lines []chatTestLine
	scanner := bufio.NewScanner(body)
	for scanner.Scan() {
		var line chatTestLine
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("line %q: %v", scanner.Text(), err)
		}
		lines = append(lines, line)
	}
	return lines
}

// chatTestText is the text of the streamed lines, and the last line.
func chatTestText(lines []chatTestLine) (string, chatTestLine) {
	var text strings.Builder
	for _, line := range lines {
		text.WriteString(line.Text)
	}
	if len(lines) == 0 {
		return "", chatTestLine{}
	}
	return text.String(), lines[len(lines)-1]
}

// chatTestPromptEvents reads the lines between EVENTS and EXAMPLES of a
// prompt and expands "area: a b" to area.a and area.b. The line that explains
// how to read the rest has spaces before its colon, so it is not an area.
func chatTestPromptEvents(t *testing.T, prompt string) (names, lines []string) {
	t.Helper()
	_, rest, ok := strings.Cut(prompt, "\nEVENTS\n")
	if !ok {
		t.Fatalf("the prompt has no EVENTS section:\n%s", prompt)
	}
	section, _, ok := strings.Cut(rest, "\nEXAMPLES\n")
	if !ok {
		t.Fatalf("the prompt has no EXAMPLES section:\n%s", prompt)
	}
	for _, line := range strings.Split(strings.TrimSpace(section), "\n") {
		area, list, found := strings.Cut(line, ": ")
		if !found || strings.Contains(area, " ") {
			continue
		}
		lines = append(lines, area)
		for _, name := range strings.Fields(list) {
			names = append(names, area+"."+name)
		}
	}
	return names, lines
}

// chatTestCheckEvents wants the events of the prompt to be the registered
// events that are not retired: all of them, each once.
func chatTestCheckEvents(t *testing.T, kind, prompt string) {
	t.Helper()
	got, _ := chatTestPromptEvents(t, prompt)
	want := map[string]bool{}
	for _, d := range append(append([]*eventDef{}, eventList...), sessionEvents...) {
		if !d.Retired {
			want[d.Name] = true
		}
	}
	seen := map[string]bool{}
	for _, name := range got {
		switch {
		case seen[name]:
			t.Errorf("%s: the event %s is in the prompt twice", kind, name)
		case !want[name]:
			t.Errorf("%s: the prompt has %s, which is not a registered event or is retired", kind, name)
		}
		seen[name] = true
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("%s: the event %s is not in the prompt", kind, name)
		}
	}
}

// TestLogChatEvents: every area has one line, and the list explains itself,
// because a template of the operator can be older than this form of the list.
func TestLogChatEvents(t *testing.T) {
	list := logChatEvents()
	first, _, _ := strings.Cut(list, "\n")
	if !strings.Contains(first, "In SQL write 'step.failed'") {
		t.Errorf("the list starts with %q, want a line that says how to read it", first)
	}
	_, lines := chatTestPromptEvents(t, "\nEVENTS\n"+list+"\nEXAMPLES\n")
	seen := map[string]bool{}
	for _, area := range lines {
		if seen[area] {
			t.Errorf("the area %s has more than one line", area)
		}
		seen[area] = true
	}
	if !seen["step"] || !seen["session"] {
		t.Errorf("the areas are %v, want step and session among them", lines)
	}
}

// TestLogChatCall sends each kind as section 9.6 says, and refuses a call that
// is wrong before it reaches the model server.
func TestLogChatCall(t *testing.T) {
	url := startStandinModel(t)
	e, s := chatTestEngine(t, url, func(c config) { c["report"]["reasoning_effort"] = chatTestEffort })
	info := logChatStatus(s)
	for _, kind := range logsChatKinds {
		chatTestForget(t, url)
		ask := chatTestAsk(kind, nil)
		if kind == "answer" {
			ask["work"], ask["results"] = chatTestReadOne, "RESULT read 2210: part 1 of 2\nnpm test failed"
		}
		response := chatTestPost(t, e, ask)
		if response.Code != 200 {
			t.Fatalf("%s: %d %s", kind, response.Code, response.Body)
		}
		calls := chatTestCalls(t, url)
		if len(calls) != 1 {
			t.Fatalf("%s: %d calls of the model server, want 1", kind, len(calls))
		}
		call := calls[0]
		body := call.sent(t)
		prompt := call.prompt(t)
		if body["model"] != s.str("report", "model") || body["max_tokens"] != float64(info.Reply) || body["reasoning_effort"] != chatTestEffort {
			t.Errorf("%s: model, max_tokens or reasoning_effort wrong: %v %v %v", kind, body["model"], body["max_tokens"], body["reasoning_effort"])
		}
		wantTemperature := chatTestTemp
		if kind == "action" {
			wantTemperature = 0
		}
		if body["temperature"] != wantTemperature {
			t.Errorf("%s: temperature %v, want %v", kind, body["temperature"], wantTemperature)
		}
		if call.HasSchema != (kind == "action") || call.Stream != (kind == "answer") {
			t.Errorf("%s: schema %v, stream %v", kind, call.HasSchema, call.Stream)
		}
		for _, word := range logChatWords {
			if strings.Contains(prompt, word) {
				t.Errorf("%s: %s was not filled in", kind, word)
			}
		}
		if !strings.Contains(prompt, "QUESTION\n"+chatTestWhy+"\n") || !strings.Contains(prompt, "\nEVENTS\n") {
			t.Errorf("%s: the prompt lacks the question or the events:\n%s", kind, prompt)
		}
		chatTestCheckEvents(t, kind, prompt)
		switch kind {
		case "action":
			wantChatSchema(t, body["response_format"])
			if !strings.Contains(prompt, "Lookups left: 7.") || !strings.Contains(prompt, chatTestOverview) {
				t.Errorf("action: the task or the overview is missing:\n%s", prompt)
			}
			reply := chatTestDecode(t, response)
			if reply.Action != "load" || reply.Target != logsTestRun+"/"+logsTestStep || reply.Usage.Prompt != call.Tokens || reply.Usage.Completion == 0 {
				t.Errorf("action: %s", response.Body)
			}
			var keys map[string]any
			must(t, json.Unmarshal(response.Body.Bytes(), &keys))
			for _, key := range []string{"note", "action", "sql", "target", "question", "usage"} {
				if _, ok := keys[key]; !ok {
					t.Errorf("action: the reply lacks %s: %s", key, response.Body)
				}
			}
		case "notes":
			if body["response_format"] != nil || !strings.Contains(prompt, "part 1 of 2. Write at most 120 words about: failed commands.") {
				t.Errorf("notes: %v\n%s", body["response_format"], prompt)
			}
			if strings.Contains(prompt, chatTestOverview) || strings.Contains(prompt, "RUNS ") {
				t.Errorf("notes: a notes call leaves out the overview:\n%s", prompt)
			}
			reply := chatTestDecode(t, response)
			if reply.Text != "The rows show a failed command [#2210]." || reply.Usage.Prompt != call.Tokens {
				t.Errorf("notes: %s", response.Body)
			}
		case "answer":
			if body["response_format"] != nil || !strings.Contains(prompt, "Write the answer for the operator") {
				t.Errorf("answer: %v\n%s", body["response_format"], prompt)
			}
			options, _ := body["stream_options"].(map[string]any)
			if body["stream"] != true || options["include_usage"] != true {
				t.Errorf("answer: stream %v %v", body["stream"], body["stream_options"])
			}
			if got := response.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/x-ndjson") {
				t.Errorf("answer: Content-Type %q", got)
			}
			text, last := chatTestText(chatTestLines(t, response.Body))
			if text != "The step failed because a command failed, see [#2210]. " || !last.End || last.Usage == nil || last.Usage.Prompt != call.Tokens || last.Estimated {
				t.Errorf("answer: %q %+v", text, last)
			}
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", kind, response.Header().Get("Cache-Control"))
		}
	}
	chatTestForget(t, url)
	for name, change := range map[string]map[string]any{
		"overview":     {"overview": strings.Repeat("o", 6001)},
		"history":      {"history": strings.Repeat("h", 6001)},
		"question":     {"question": strings.Repeat("q", 1501)},
		"work":         {"work": strings.Repeat("w", 12001)},
		"results":      {"results": strings.Repeat("r", 100001)},
		"look_for":     {"look_for": strings.Repeat("l", 301)},
		"lookups_left": {"lookups_left": -1},
		"spent":        {"spent": map[string]any{"calls": -1}},
		"noise":        {"noise": 1},
		"question ":    {"question": "  "},
	} {
		response := chatTestPost(t, e, chatTestAsk("action", change))
		reply := chatTestDecode(t, response)
		if response.Code != 400 || !strings.HasPrefix(reply.Error, strings.TrimSpace(name)+" ") {
			t.Errorf("%s: %d %q", name, response.Code, reply.Error)
		}
	}
	for _, change := range []map[string]any{{"part": 0}, {"parts": 7}, {"part": 3}, {"look_for": ""}} {
		response := chatTestPost(t, e, chatTestAsk("notes", change))
		if response.Code != 400 {
			t.Errorf("notes with %v: %d %s", change, response.Code, response.Body)
		}
	}
	if calls := chatTestCalls(t, url); len(calls) != 0 {
		t.Errorf("a refused call reached the model server %d times", len(calls))
	}
}

// wantChatSchema checks the response_format of section 9.6.
func wantChatSchema(t *testing.T, format any) {
	t.Helper()
	b, _ := json.Marshal(format)
	want := `{"json_schema":{"name":"log_action","schema":{"additionalProperties":false,"properties":{"action":{"enum":["sql","read","load","scan","answer"]},` +
		`"note":{"maxLength":300,"type":"string"},"question":{"maxLength":300,"type":"string"},"sql":{"maxLength":2000,"type":"string"},` +
		`"target":{"maxLength":200,"type":"string"}},"required":["note","action","sql","target","question"],"type":"object"},"strict":true},"type":"json_schema"}`
	if string(b) != want {
		t.Errorf("response_format is\n%s\nwant\n%s", b, want)
	}
}

// chatTestProxy stands before the stand-in at url. tokenize answers /tokenize
// itself when it gives a status; it gets the body of the request.
type chatTestProxy struct {
	url      string
	mu       sync.Mutex
	prompts  []string // the texts that reached /tokenize as prompt
	tokenize func(body map[string]any) int
}

func (p *chatTestProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path == "/tokenize" {
		var input map[string]any
		_ = json.Unmarshal(body, &input)
		if prompt, ok := input["prompt"].(string); ok {
			p.mu.Lock()
			p.prompts = append(p.prompts, prompt)
			p.mu.Unlock()
		}
		if status := p.tokenize(input); status != 0 {
			http.Error(w, `{"message":"no"}`, status)
			return
		}
	}
	request, _ := http.NewRequestWithContext(r.Context(), r.Method, p.url+r.URL.Path, bytes.NewReader(body))
	request.Header = r.Header.Clone()
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	for key, values := range response.Header {
		w.Header()[key] = values
	}
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, response.Body)
}

// TestLogChatBudget keeps every call below the limit of section 9.3, as the
// model server counts it, and says when a count was only estimated.
func TestLogChatBudget(t *testing.T) {
	url := startStandinModel(t)
	for _, c := range []struct {
		name                   string
		chatContext, window    int
		wantContext, wantLimit int
	}{
		{"16000", 16000, 64000, 16000, 11800},
		{"8000", 8000, 64000, 8000, 5800},
		{"small window", 16000, 10000, 10000, 7300},
	} {
		e, s := chatTestEngine(t, url, func(config config) {
			config["logs"]["chat_context"] = c.chatContext
			config["report"]["context_window"] = c.window
		})
		info := logChatStatus(s)
		if info.Context != c.wantContext || info.Limit != c.wantLimit {
			t.Fatalf("%s: context %d, limit %d", c.name, info.Context, info.Limit)
		}
		chatTestForget(t, url)
		empty := chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", map[string]any{"overview": "", "question": "?", "lookups_left": 0})))
		if empty.Usage.Prompt == 0 || empty.Usage.Prompt > 1600 {
			t.Errorf("%s: instructions, tables, events and examples are %d tokens, want at most 1,600", c.name, empty.Usage.Prompt)
		}
		base := chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", nil))).Usage.Prompt
		fits := chatTestPost(t, e, chatTestAsk("action", map[string]any{"results": strings.Repeat("a", (c.wantLimit-base-20)*3)}))
		if fits.Code != 200 {
			t.Errorf("%s: a call below the limit: %d %s", c.name, fits.Code, fits.Body)
		}
		over := chatTestPost(t, e, chatTestAsk("action", map[string]any{"results": strings.Repeat("a", (c.wantLimit-base+30)*3)}))
		reply := chatTestDecode(t, over)
		if over.Code != 413 || reply.Limit != c.wantLimit || reply.Tokens <= c.wantLimit || reply.Estimated || !strings.Contains(reply.Error, logChatNumber(c.wantLimit)) {
			t.Errorf("%s: a call above the limit: %d %s", c.name, over.Code, over.Body)
		}
		answer := chatTestPost(t, e, chatTestAsk("answer", map[string]any{"results": strings.Repeat("a", (c.wantLimit-base+30)*3)}))
		if answer.Code != 413 {
			t.Errorf("%s: an answer above the limit: %d %s", c.name, answer.Code, answer.Body)
		}
		for _, call := range chatTestCalls(t, url) {
			if call.Tokens > c.wantLimit || call.Tokens+call.MaxTokens > c.wantContext {
				t.Errorf("%s: the model server got %d tokens and max_tokens %d", c.name, call.Tokens, call.MaxTokens)
			}
		}
	}

	// /tokenize refuses messages: the text is counted and 200 added for the template.
	textOnly := &chatTestProxy{url: url, tokenize: func(body map[string]any) int {
		if body["messages"] != nil {
			return http.StatusBadRequest
		}
		return 0
	}}
	proxy := httptest.NewServer(textOnly)
	t.Cleanup(proxy.Close)
	e, _ := chatTestEngine(t, proxy.URL, nil)
	base := chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", nil)))
	over := chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", map[string]any{"results": strings.Repeat("b", (11800-base.Usage.Prompt+400)*3)})))
	textOnly.mu.Lock()
	prompts := append([]string{}, textOnly.prompts...)
	textOnly.mu.Unlock()
	if len(prompts) < 2 || over.Tokens != (len(prompts[len(prompts)-1])+2)/3+200 || over.Limit != 11800 || over.Estimated {
		t.Errorf("text only: %+v after %d counts of text", over, len(prompts))
	}

	// No /tokenize: an estimate with a quarter more, and the answer says so.
	none := httptest.NewServer(&chatTestProxy{url: url, tokenize: func(map[string]any) int { return http.StatusNotFound }})
	t.Cleanup(none.Close)
	e, s := chatTestEngine(t, none.URL, nil)
	reply := chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", nil)))
	if !reply.Estimated || reply.Action != "load" {
		t.Errorf("without /tokenize: %+v", reply)
	}
	results := strings.Repeat("c", 30000)
	over = chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", map[string]any{"results": results})))
	if !over.Estimated || over.Tokens < int(float64(len(results))/s.decimal("report", "chars_per_token")*1.25) || over.Limit != 11800 {
		t.Errorf("without /tokenize, above the limit: %+v", over)
	}

	// The model server itself says that it is too long: the same 413.
	small := startStandinModel(t, "-window", "9000")
	e, _ = chatTestEngine(t, small, nil)
	base = chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", nil)))
	response := chatTestPost(t, e, chatTestAsk("action", map[string]any{"results": strings.Repeat("d", (6000-base.Usage.Prompt)*3)}))
	refused := chatTestDecode(t, response)
	if response.Code != 413 || refused.Limit != 11800 || refused.Tokens < 5900 || !strings.Contains(refused.Error, "too long") {
		t.Errorf("the model server refused the length: %d %s", response.Code, response.Body)
	}
}

// TestLogChatOne lets one call through at a time, and frees its place when it
// ends or its browser goes away.
func TestLogChatOne(t *testing.T) {
	url := startStandinModel(t)
	e, _ := chatTestEngine(t, url, nil)
	server := httptest.NewServer(e.handler())
	t.Cleanup(server.Close)
	post := func(ctx context.Context, body any) (*http.Response, error) {
		encoded, _ := json.Marshal(body)
		request, _ := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/logs/chat", bytes.NewReader(encoded))
		request.Header.Set("Content-Type", "application/json")
		return http.DefaultClient.Do(request)
	}
	for i := 0; i < 2; i++ {
		if response := chatTestPost(t, e, chatTestAsk("action", nil)); response.Code != 200 {
			t.Fatalf("call %d after the end of the one before: %d", i+1, response.Code)
		}
	}
	chatTestForget(t, url)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		response, err := post(ctx, chatTestAsk("action", map[string]any{"question": "SLOW, please"}))
		if err == nil {
			response.Body.Close()
		}
		ended <- err
	}()
	for deadline := time.Now().Add(5 * time.Second); len(chatTestCalls(t, url)) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the slow call did not reach the model server")
		}
	}
	busy := chatTestPost(t, e, chatTestAsk("action", nil))
	if reply := chatTestDecode(t, busy); busy.Code != 409 || reply.Error != "Another question is being answered. Try again in a moment." {
		t.Errorf("a second call at the same time: %d %s", busy.Code, busy.Body)
	}
	cancel()
	if err := <-ended; err == nil {
		t.Error("the slow call ended without its browser going away")
	}
	for deadline := time.Now().Add(time.Second); ; time.Sleep(10 * time.Millisecond) {
		response := chatTestPost(t, e, chatTestAsk("action", nil))
		if response.Code == 200 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the place stayed taken after the browser went away: %d %s", response.Code, response.Body)
		}
	}
}

// chatTestStreamer is a model server that streams the given chunks and ends as
// end says: "done", "plain" (no [DONE]) or "hold" (waits for the client).
type chatTestStreamer struct {
	chunks []string
	end    string
	gone   chan time.Time
}

func (m *chatTestStreamer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/tokenize" {
		respond(w, map[string]int{"count": 100})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, chunk := range m.chunks {
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", chunk)
		w.(http.Flusher).Flush()
	}
	switch m.end {
	case "done":
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":4}}\n\ndata: [DONE]\n\n")
	case "plain":
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
	case "hold":
		<-r.Context().Done()
		m.gone <- time.Now()
	}
}

// TestLogChatStream passes the answer on in parts and says why it stopped early.
func TestLogChatStream(t *testing.T) {
	url := startStandinModel(t)
	e, _ := chatTestEngine(t, url, nil)
	answer := func(question string) []chatTestLine {
		t.Helper()
		response := chatTestPost(t, e, chatTestAsk("answer", map[string]any{"question": question, "work": chatTestReadOne}))
		if response.Code != 200 {
			t.Fatalf("%s: %d %s", question, response.Code, response.Body)
		}
		return chatTestLines(t, response.Body)
	}
	whole := "The step failed because a command failed, see [#2210]. "
	lines := answer(chatTestWhy + " THINK")
	text, last := chatTestText(lines)
	if len(lines) < 5 || text != whole || !last.End || last.Usage == nil || last.Usage.Completion == 0 || last.Estimated {
		t.Errorf("parts: %d lines, %q, %+v", len(lines), text, last)
	}
	text, last = chatTestText(answer(chatTestWhy + " NO_USAGE"))
	if text != whole || !last.End || last.Usage == nil || last.Usage.Prompt == 0 || last.Usage.Completion == 0 || !last.Estimated {
		t.Errorf("no usage: %q %+v", text, last)
	}
	for word, reason := range map[string]string{"ERROR_LINE": "internal server error", "DROP": "", "TOO_LONG": "limit"} {
		text, last = chatTestText(answer(chatTestWhy + " " + word))
		if last.End || !strings.HasPrefix(last.Error, "The answer stopped early") || !strings.Contains(last.Error, reason) || text == "" {
			t.Errorf("%s: %q %+v", word, text, last)
		}
	}

	plain := httptest.NewServer(&chatTestStreamer{chunks: []string{"Half ", "an answer"}, end: "plain"})
	t.Cleanup(plain.Close)
	e, _ = chatTestEngine(t, plain.URL, nil)
	response := chatTestPost(t, e, chatTestAsk("answer", nil))
	text, last = chatTestText(chatTestLines(t, response.Body))
	if text != "Half an answer" || last.End || !strings.Contains(last.Error, "[DONE]") {
		t.Errorf("no [DONE]: %q %+v", text, last)
	}
	done := httptest.NewServer(&chatTestStreamer{chunks: []string{"<think>no", "t this</think>", "Only ", "this."}, end: "done"})
	t.Cleanup(done.Close)
	e, _ = chatTestEngine(t, done.URL, nil)
	text, last = chatTestText(chatTestLines(t, chatTestPost(t, e, chatTestAsk("answer", nil)).Body))
	if text != "Only this." || !last.End || last.Usage.Prompt != 100 || last.Usage.Completion != 4 {
		t.Errorf("a think block in the content: %q %+v", text, last)
	}

	// The browser goes away: the call to the model server ends within a second.
	hold := &chatTestStreamer{chunks: []string{"Wait "}, end: "hold", gone: make(chan time.Time, 1)}
	held := httptest.NewServer(hold)
	t.Cleanup(held.Close)
	e, _ = chatTestEngine(t, held.URL, nil)
	server := httptest.NewServer(e.handler())
	t.Cleanup(server.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	encoded, _ := json.Marshal(chatTestAsk("answer", nil))
	request, _ := http.NewRequestWithContext(ctx, "POST", server.URL+"/api/logs/chat", bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	stream, err := http.DefaultClient.Do(request)
	must(t, err)
	first, err := bufio.NewReader(stream.Body).ReadString('\n')
	if err != nil || first != `{"text":"Wait "}`+"\n" {
		t.Fatalf("the first part: %q %v", first, err)
	}
	cancel()
	select {
	case <-hold.gone:
	case <-time.After(2 * time.Second):
		t.Error("the model server's call did not end when the browser went away")
	}
	stream.Body.Close()
}

// TestLogChatSchema asks again without response_format when the server refuses
// it, remembers that until the settings change, and reads JSON behind <think>.
func TestLogChatSchema(t *testing.T) {
	url := startStandinModel(t)
	e, _ := chatTestEngine(t, url, nil)
	schemas := func() []bool {
		var found []bool
		for _, call := range chatTestCalls(t, url) {
			found = append(found, call.HasSchema)
		}
		chatTestForget(t, url)
		return found
	}
	ask := chatTestAsk("action", map[string]any{"question": "NO_SCHEMA: what happened?"})
	for i, want := range [][]bool{{true, false}, {false}} {
		reply := chatTestDecode(t, chatTestPost(t, e, ask))
		if got := schemas(); fmt.Sprint(got) != fmt.Sprint(want) || reply.Action != "answer" || reply.Note != "I know enough." {
			t.Errorf("call %d: schemas %v, want %v; %+v", i+1, got, want, reply)
		}
	}
	e.mu.Lock()
	changed := *e.s
	e.s = &changed
	e.mu.Unlock()
	chatTestDecode(t, chatTestPost(t, e, ask))
	if got := schemas(); fmt.Sprint(got) != "[true false]" {
		t.Errorf("after a settings change the schema was sent %v", got)
	}
	reply := chatTestDecode(t, chatTestPost(t, e, chatTestAsk("action", map[string]any{"question": chatTestWhy + " THINK"})))
	if reply.Action != "load" || reply.Target != logsTestRun+"/"+logsTestStep || reply.Problem != "" {
		t.Errorf("JSON behind a think block: %+v", reply)
	}
	for question, problem := range map[string]string{"BROKEN_JSON": "JSON", "TOO_LONG": "cut off"} {
		response := chatTestPost(t, e, chatTestAsk("action", map[string]any{"question": question}))
		reply := chatTestDecode(t, response)
		if response.Code != 200 || !strings.Contains(reply.Problem, problem) || reply.Action != "" || reply.Usage.Prompt == 0 {
			t.Errorf("%s: %d %s", question, response.Code, response.Body)
		}
	}
	for text, want := range map[string]string{
		`{"note":"","action":"tools","sql":"","target":"","question":""}`: "tools",
		`["sql"]`:                           "JSON object",
		`{"action":"sql","sql":"select 1"}`: "",
		"```json\n" + `{"note":"n","action":"read","sql":"","target":"2210","question":""}` + "\n```": "",
		`{"note":1,"action":"sql","sql":"","target":"","question":""}`:                                "note",
	} {
		choice, problem := logChatAction(text, "stop")
		if want == "" && (problem != "" || choice.Action == "") || want != "" && !strings.Contains(problem, want) {
			t.Errorf("%s: %+v %q", text, choice, problem)
		}
	}
}

// TestLogChatTemplate turns the chat off when its template is missing or lacks
// one of its words, and says which.
func TestLogChatTemplate(t *testing.T) {
	text, err := os.ReadFile("templates/logs-chat.txt")
	must(t, err)
	folder := t.TempDir()
	missing := filepath.Join(folder, "missing.txt")
	e, _ := chatTestEngine(t, "http://127.0.0.1:9", func(c config) { c["logs"]["chat_template"] = missing })
	response := chatTestPost(t, e, chatTestAsk("action", nil))
	if reply := chatTestDecode(t, response); response.Code != 503 || !strings.HasPrefix(reply.Error, "The chat template "+missing+" cannot be read: ") || !strings.HasSuffix(reply.Error, ". Set logs.chat_template in Settings › Activity.") {
		t.Errorf("missing file: %d %s", response.Code, response.Body)
	}
	for _, word := range logChatWords {
		template := filepath.Join(folder, strings.Trim(word, "{}")+".txt")
		write(t, template, strings.ReplaceAll(string(text), word, ""))
		e, _ := chatTestEngine(t, "http://127.0.0.1:9", func(c config) { c["logs"]["chat_template"] = template })
		response := chatTestPost(t, e, chatTestAsk("answer", nil))
		if reply := chatTestDecode(t, response); response.Code != 503 || !strings.Contains(reply.Error, word) {
			t.Errorf("without %s: %d %s", word, response.Code, response.Body)
		}
	}
}

// TestLogChatSecrets hides known secrets in everything that the model server gets.
func TestLogChatSecrets(t *testing.T) {
	const token, environment = "tok-chat-4242", "env-chat-secret-99"
	t.Setenv("NIGHTAGENT_CHAT_TEST_TOKEN", environment)
	url := startStandinModel(t)
	e, _ := chatTestEngine(t, url, func(c config) { c["report"]["token"] = token })
	chatTestForget(t, url)
	secret := "the key " + token + " and " + environment
	for _, kind := range logsChatKinds {
		ask := chatTestAsk(kind, map[string]any{"question": chatTestWhy + " " + secret, "results": chatTestRows + "\n2299 | 21:05:00 | " + secret,
			"work": "- sql select '" + token + "': 1 rows", "history": "EARLIER\nQ: " + secret, "overview": chatTestOverview + "\n" + secret})
		if kind == "notes" {
			ask["look_for"] = secret
		}
		if response := chatTestPost(t, e, ask); response.Code != 200 {
			t.Fatalf("%s: %d %s", kind, response.Code, response.Body)
		}
	}
	calls := chatTestCalls(t, url)
	if len(calls) != 3 {
		t.Fatalf("%d calls, want 3", len(calls))
	}
	for _, call := range calls {
		prompt := call.prompt(t)
		if strings.Contains(string(call.Body), token) || strings.Contains(string(call.Body), environment) || strings.Count(prompt, hidden) < 4 {
			t.Errorf("%s: a secret reached the model server:\n%s", call.Kind, prompt)
		}
	}
}

// The two events of the chat (tests.md, section 3, rows C).
var _ = addEventCases(
	eventCase{event: "chat.answered", cause: func(t *testing.T, got *capturedEvents) {
		const question = "Why did 02a-refactor fail? unmistakable-question-7731"
		url := startStandinModel(t)
		e, _ := chatTestEngine(t, url, nil)
		response := chatTestPost(t, e, chatTestAsk("answer", map[string]any{"question": question, "work": chatTestReadOne,
			"spent": map[string]any{"calls": 3, "prompt": 9000, "completion": 300, "ms": 4000}}))
		_, last := chatTestText(chatTestLines(t, response.Body))
		records := got.named("chat.answered")
		if len(records) != 1 || last.Usage == nil {
			t.Fatalf("%d records, last line %+v", len(records), last)
		}
		data := records[0].Data
		if data["calls"] != 4 || data["prompt_tokens"] != 9000+last.Usage.Prompt || data["completion_tokens"] != 300+last.Usage.Completion || chatTestNumber(data["duration_ms"]) < 4000 {
			t.Errorf("chat.answered: %v", data)
		}
		b, _ := json.Marshal(records[0])
		if strings.Contains(string(b), "unmistakable") {
			t.Errorf("the question is in the record: %s", b)
		}
	}},
	chatFailedCase("action"), chatFailedCase("notes"), chatFailedCase("answer"),
)

// chatTestNumber is a whole number of a record's field, or -1.
func chatTestNumber(value any) int64 {
	switch n := value.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return -1
}

// chatFailedCase is a model server that answers 500 to a call of this kind.
func chatFailedCase(kind string) eventCase {
	return eventCase{event: "chat.failed", variant: kind, cause: func(t *testing.T, got *capturedEvents) {
		broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(500)
			fmt.Fprint(w, `{"message":"KV cache full"}`)
		}))
		t.Cleanup(broken.Close)
		e, _ := chatTestEngine(t, broken.URL, nil)
		response := chatTestPost(t, e, chatTestAsk(kind, nil))
		reply := chatTestDecode(t, response)
		if response.Code != 502 || reply.Status != 500 || !strings.Contains(reply.Error, "KV cache full") {
			t.Errorf("%s: %d %s", kind, response.Code, response.Body)
		}
		records := got.named("chat.failed")
		if len(records) != 1 || records[0].Data["kind"] != kind || records[0].Data["status"] != 500 || !strings.Contains(fieldText(records[0].Data["err"]), "KV cache full") {
			t.Errorf("%s: %+v", kind, records)
		}
	}}
}
