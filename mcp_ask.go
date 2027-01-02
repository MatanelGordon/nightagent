package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// night_ask: a request in plain words. A model of NightAgent's own looks things
// up and answers in a few lines, or prepares one plan. It changes nothing: the
// only way to a change is night_confirm, which the caller must call. The caller
// does not see the calls in between.

const (
	askUse         = "mcp"
	askChars       = 2000
	askCalls       = 6      // model calls for one request, repeated ones too
	askTokens      = 24_000 // of input, in all calls of one request together
	askReply       = 4096   // tokens of one reply; a thinking model needs most of them
	askResultChars = 6000   // of what one look gives the model
	askAnswerChars = 2000
	askEachMinute  = 6
)

// How long one request may take. A client that shows no progress gives up early.
var (
	askLongest  = 120 * time.Second
	askShortest = 45 * time.Second
)

// askLooks are the parts of night_look that the model may use. The texts of
// prompts, answers and reports are not among them.
var askLooks = []string{"status", "runs", "run", "step", "queue", "sources", "waiting", "history"}

type askArgs struct {
	Request string     `json:"request"`
	Name    string     `json:"name"`
	Content *string    `json:"content"`
	Files   []planFile `json:"files"`
}

var askTool = &mcpTool{
	name: "night_ask", title: "Ask NightAgent in words", needs: []string{"request"},
	about: `Say in plain words what you want to know or change; a helper model at NightAgent looks it up and answers in a few lines, such as "Why did step 2 fail last night?". For a change it returns a plan, as night_plan does, for night_confirm. To add a new prompt, send its text in name and content; the helper does not write prompts. It does not read out answers or reports: use night_look. It changes nothing.`,
	args: map[string]any{
		"request": longTextArg("The question or the wish", askChars),
		"name":    textArg("File name of an attached prompt"),
		"content": longTextArg("Its whole text as Markdown", planContentChars),
		"files":   filesArg(),
	},
	hints:  map[string]any{"readOnlyHint": true, "openWorldHint": false},
	hidden: func(s *settings) bool { return askProblem(s) != nil },
	run: func(c *mcpCall, raw json.RawMessage) (any, error) {
		var args askArgs
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, badArgument("The arguments could not be read.")
		}
		return c.ask(args)
	},
}

const askInstead = "Use night_look, night_wait and night_plan yourself."

// askProblem says why there is no helper, or nil.
func askProblem(s *settings) *toolError {
	if !s.flag("mcp", "assistant") {
		return toolFail("switched_off", askInstead, "The helper model is switched off in Settings, Connect an AI.")
	}
	if model, ok := s.modelFor(askUse); !ok || model.URL == "" || model.Model == "" {
		return toolFail("no_model", askInstead, "No model has the use MCP assistant in Settings, LLM models.")
	}
	return nil
}

// askGate lets one request at a time through, and a few each minute.
type askGate struct {
	mu   sync.Mutex
	busy bool
	past []time.Time
}

func (g *askGate) enter(now time.Time) (leave func(), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.past = slices.DeleteFunc(g.past, func(at time.Time) bool { return now.Sub(at) >= time.Minute })
	switch {
	case g.busy:
		return nil, toolFail("busy", "Try again in a few seconds, or use night_look.", "The helper model is answering another request.")
	case len(g.past) >= askEachMinute:
		return nil, toolFail("busy", "Try again in a minute, or use night_look.", "The helper model takes %d requests a minute.", askEachMinute)
	}
	g.busy, g.past = true, append(g.past, now)
	return func() {
		g.mu.Lock()
		g.busy = false
		g.mu.Unlock()
	}, nil
}

// asking is one request on its way.
type asking struct {
	c      *mcpCall
	args   askArgs
	config modelConfig
	model  *reportModel

	messages []askMessage
	schema   bool     // the server is asked to keep to the schema
	calls    int      // model calls so far
	tokens   int      // of their input, as estimated
	actions  []string // what the model did, for the log
}

type askMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	data    string // what was looked up, when it is that
}

// askFlag is "true", "false" or "". A model that gets no schema may write a JSON
// boolean, as night_plan takes it, and that must not spoil its whole reply.
type askFlag string

func (f *askFlag) UnmarshalJSON(data []byte) error {
	var flag *bool
	if json.Unmarshal(data, &flag) != nil {
		return json.Unmarshal(data, (*string)(f))
	}
	*f = ""
	if flag != nil {
		*f = askFlag(strconv.FormatBool(*flag))
	}
	return nil
}

// askStep is one reply of the model. Fields that do not apply are empty.
type askStep struct {
	Action          string   `json:"action"`
	What            string   `json:"what"`
	Change          string   `json:"change"`
	Run             string   `json:"run"`
	Step            string   `json:"step"`
	Entry           string   `json:"entry"`
	Source          string   `json:"source"`
	File            string   `json:"file"`
	Query           string   `json:"query"`
	Status          string   `json:"status"`
	Name            string   `json:"name"`
	After           []string `json:"after"`
	RequiresSuccess askFlag  `json:"requires_success"`
	Text            string   `json:"text"`
}

func (c *mcpCall) ask(args askArgs) (any, error) {
	s := c.settings()
	if issue := askProblem(s); issue != nil {
		return nil, issue
	}
	if args.Request = strings.TrimSpace(args.Request); args.Request == "" {
		return nil, badArgument("request is empty.")
	}
	if args.Content == nil && (args.Name != "" || len(args.Files) > 0) {
		return nil, badArgument("name and files go with content.")
	}
	leave, err := c.e.mcp.asks.enter(time.Now())
	if err != nil {
		return nil, err
	}
	defer leave()
	longest := askShortest
	if c.accepts && len(c.req.progress) > 0 {
		longest = askLongest
	}
	c.stream()
	ctx, cancel := context.WithTimeout(c.ctx, longest)
	defer cancel()
	c.e.mu.Lock()
	factory := c.e.model
	c.e.mu.Unlock()
	config, _ := s.modelFor(askUse)
	a := &asking{c: c, args: args, config: config, model: configuredEngineModel(factory, s, config), schema: true}
	defer a.model.client.CloseIdleConnections()
	began := time.Now()
	result, err := a.run(ctx)
	if c.ctx.Err() == nil {
		a.record(time.Since(began), result, err)
	}
	return result, err
}

func (a *asking) run(ctx context.Context) (any, error) {
	writes := a.c.caller.writes()
	now := time.Now().In(a.c.settings().zone)
	first := map[string]any{"request": a.args.Request, "now": now.Format("Monday 2006-01-02 15:04 ") + zoneLabel(now)}
	if a.args.Content != nil {
		first["attached_prompt"] = map[string]any{"name": a.args.Name, "characters": utf8.RuneCountInString(*a.args.Content), "files": len(a.args.Files)}
	}
	a.messages = []askMessage{{Role: "system", Content: askSystem(writes)}, {Role: "user", Content: string(encodeJSON(first, false))}}
	reminded := false
	for a.calls < askCalls {
		if a.calls == askCalls-1 {
			a.messages = append(a.messages, askMessage{Role: "user", Content: "This is your last reply. Answer now with what you know, or give the plan."})
		}
		text, err := a.reply(ctx)
		if err != nil {
			return nil, err
		}
		next, problem := askStepOf(text)
		if problem != "" {
			a.actions = append(a.actions, "bad reply")
			if reminded {
				return nil, toolFail("bad_answer", askInstead, "The helper model gave no usable reply.")
			}
			reminded = true
			a.messages = append(a.messages, askMessage{Role: "assistant", Content: cutText(text, 500)}, askMessage{Role: "user", Content: problem + " Reply again with one JSON object as described, and nothing else."})
			continue
		}
		a.actions = append(a.actions, next.label())
		var found any
		switch next.Action {
		case "answer":
			return map[string]any{"answer": cutText(strings.TrimSpace(next.Text), askAnswerChars), "changed": "Nothing was changed."}, nil
		case "plan":
			var change *plannedChange
			if change, err = a.plan(ctx, next); err == nil {
				view := change.view()
				if text := strings.TrimSpace(next.Text); text != "" {
					view["note"] = cutText(text, askAnswerChars)
				}
				return view, nil
			}
		default:
			found, err = a.look(ctx, next)
		}
		if ctx.Err() != nil {
			return nil, askLate(ctx)
		}
		if err != nil {
			issue := askIssue(err)
			if issue == nil {
				return nil, err
			}
			found = map[string]any{"error": issue}
		}
		a.messages = append(a.messages, askMessage{Role: "assistant", Content: string(encodeJSON(next.brief(), false))}, askData(next.label(), found))
	}
	return nil, toolFail("gave_up", askInstead, "The helper model did not come to an answer in %d steps.", askCalls)
}

// askData is what the model gets to see of a look, marked as data.
func askData(label string, found any) askMessage {
	return askMessage{Role: "user", Content: "DATA from " + label + ":\n" + cutText(toolValue(found), askResultChars) + "\nEND OF DATA", data: label}
}

// askIssue is an error that the model can do something about, or nil.
func askIssue(err error) *toolError {
	var known *toolError
	var issue *scheduleError
	switch {
	case errors.As(err, &known):
		return known
	case errors.As(err, &issue):
		return toolFail(issue.Code, "", "%s", issue.Message)
	}
	return nil
}

// reply is one call of the model, with signs of life for the client meanwhile.
func (a *asking) reply(ctx context.Context) (string, error) {
	type answer struct {
		reply modelReply
		err   error
	}
	for {
		if err := a.fit(); err != nil {
			return "", err
		}
		a.calls++
		got := make(chan answer, 1)
		input := a.input()
		go func() {
			reply, err := a.model.send(ctx, modelCall{purpose: "mcp", input: input})
			got <- answer{reply, err}
		}()
		alive := time.NewTicker(mcpHeartbeat)
		var reply answer
		for waiting := true; waiting; {
			select {
			case reply = <-got:
				waiting = false
			case <-alive.C:
				if err := a.c.progress(fmt.Sprintf("Looking it up, step %d.", a.calls)); err != nil {
					alive.Stop()
					return "", err
				}
			}
		}
		alive.Stop()
		var failure *modelError
		switch {
		case reply.err == nil:
			return reply.reply.text, nil
		case ctx.Err() != nil || errors.Is(reply.err, context.DeadlineExceeded) || isTimeout(reply.err):
			return "", askLate(ctx)
		case errors.As(reply.err, &failure) && a.schema && logChatNoSchema.MatchString(failure.Message) && a.calls < askCalls:
			a.schema = false // This server cannot keep to a schema, so the words must do.
			continue
		case failure != nil:
			return "", askModelError(failure.Status, "The server of the helper model answered HTTP %d.", failure.Status)
		}
		return "", askModelError(0, "The server of the helper model could not be reached.")
	}
}

func askLate(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	return toolFail("timeout", askInstead, "The helper model took too long.")
}

// askFailure keeps the HTTP status of the model server for the log.
type askFailure struct {
	*toolError
	status int
}

func (f *askFailure) Unwrap() error { return f.toolError }

func askModelError(status int, format string, args ...any) error {
	return &askFailure{toolFail("model_error", askInstead, format, args...), status}
}

// fit makes room for the next call: the oldest results go first.
func (a *asking) fit() error {
	room := min(askTokens-a.tokens, a.config.ContextWindow-askMost(a.config))
	for {
		chars := 0
		for _, message := range a.messages {
			chars += utf8.RuneCountInString(message.Content)
		}
		tokens := int(math.Ceil(float64(chars) / a.config.CharsPerToken * assistGuess))
		if tokens <= room {
			a.tokens += tokens
			return nil
		}
		oldest := slices.IndexFunc(a.messages, func(m askMessage) bool { return m.data != "" })
		if oldest < 0 {
			return toolFail("gave_up", askInstead, "The request needed more reading than the helper model may do.")
		}
		a.messages[oldest] = askMessage{Role: "user", Content: "DATA from " + a.messages[oldest].data + " was left out to save room."}
	}
}

func askMost(config modelConfig) int { return min(config.ReservedOutput, askReply) }

func (a *asking) input() map[string]any {
	input := map[string]any{"model": a.config.Model, "max_tokens": askMost(a.config), "temperature": 0, "messages": slices.Clone(a.messages)}
	if a.schema {
		input["response_format"] = askSchema(a.c.caller.writes())
	}
	if effort := a.config.ReasoningEffort; effort != "" {
		input["reasoning_effort"] = effort
		input["reasoning"] = map[string]string{"effort": effort}
	}
	return input
}

// askStepOf reads a reply, also behind a <think> block or in a code block.
func askStepOf(text string) (askStep, string) {
	var next askStep
	body := logChatThought(text)
	start := strings.IndexByte(body, '{')
	if start < 0 || json.NewDecoder(strings.NewReader(body[start:])).Decode(&next) != nil {
		return next, "That was not one JSON object with the fields as described."
	}
	switch {
	case next.Action == "look" && !slices.Contains(askLooks, next.What):
		return next, fmt.Sprintf("what must be one of %s.", strings.Join(askLooks, ", "))
	case next.Action == "plan" && !slices.Contains(planActions, next.Change):
		return next, fmt.Sprintf("change must be one of %s.", strings.Join(planActions, ", "))
	case next.Action == "answer" && strings.TrimSpace(next.Text) == "":
		return next, "text is empty."
	case next.Action != "look" && next.Action != "plan" && next.Action != "answer":
		return next, "action must be look, plan or answer."
	}
	return next, ""
}

func (n askStep) label() string {
	switch n.Action {
	case "look":
		return "look " + n.What
	case "plan":
		return "plan " + n.Change
	}
	return n.Action
}

// brief is the reply without its empty fields, for the rest of the talk.
func (n askStep) brief() map[string]any {
	brief := map[string]any{"action": n.Action}
	for name, value := range map[string]string{"what": n.What, "change": n.Change, "run": n.Run, "step": n.Step, "entry": n.Entry, "source": n.Source, "file": n.File, "query": n.Query, "status": n.Status, "name": n.Name, "requires_success": string(n.RequiresSuccess)} {
		if value != "" {
			brief[name] = cutText(value, 400)
		}
	}
	if len(n.After) > 0 {
		brief["after"] = n.After[:min(len(n.After), 26)]
	}
	return brief
}

// given are the fields of a reply that fit an action. A model often fills in
// more than it needs, so the others are passed over.
func (n askStep) given(fits []string) map[string]any {
	given := map[string]any{}
	for name, value := range n.brief() {
		if slices.Contains(fits, name) {
			given[name] = value
		}
	}
	// The model says requires_success as a string; the plan takes a boolean.
	delete(given, "requires_success")
	if slices.Contains(fits, "requires_success") && (n.RequiresSuccess == "true" || n.RequiresSuccess == "false") {
		given["requires_success"] = n.RequiresSuccess == "true"
	}
	return given
}

// look runs one look. It goes through the check of night_look's own arguments.
func (a *asking) look(ctx context.Context, next askStep) (any, error) {
	at := slices.IndexFunc(lookKinds, func(kind lookKind) bool { return kind.name == next.What })
	given := next.given(lookKinds[at].args)
	given["what"] = next.What
	raw, err := checkedArgs(lookTool, encodeJSON(given, false))
	if err != nil {
		return nil, err
	}
	args, err := lookArgsOf(raw)
	if err != nil {
		return nil, err
	}
	view, err := a.c.e.look(ctx, args)
	if err != nil {
		return nil, err
	}
	return askView(view), nil
}

// askView leaves out the titles, which are the first words of the prompts, and
// the last lines of a step, which can be its answer.
func askView(view any) any {
	if one, ok := view.(stepLook); ok {
		one.Lines = nil
		return one
	}
	found, ok := view.(map[string]any)
	if !ok {
		return view
	}
	bare := make(map[string]any, len(found))
	for name, value := range found {
		switch list := value.(type) {
		case []entryLook:
			value = withoutTitles(list, func(item *entryLook) { item.Title = "" })
		case []waitingLook:
			value = withoutTitles(list, func(item *waitingLook) { item.Title = "" })
		case []pastLook:
			value = withoutTitles(list, func(item *pastLook) { item.Title = "" })
		}
		bare[name] = value
	}
	return bare
}

func withoutTitles[T any](list []T, clear func(*T)) []T {
	bare := slices.Clone(list)
	for i := range bare {
		clear(&bare[i])
	}
	return bare
}

// plan prepares a change. The text of a new prompt is the caller's, never the
// model's.
func (a *asking) plan(ctx context.Context, next askStep) (*plannedChange, error) {
	if !a.c.caller.writes() {
		return nil, toolFail("read_only", "", "This session may only read, so no change can be planned. Say so in your answer.")
	}
	given := next.given(planKinds[next.Change])
	given["action"] = next.Change
	attached := false
	if next.Change == "add" && next.File == "" && next.Run == "" && next.Step == "" {
		if a.args.Content == nil {
			return nil, toolFail("no_prompt", "", "The session attached no prompt. Answer that it must send the text in name and content, or name a waiting file or a past step.")
		}
		attached = true
		delete(given, "source")
	}
	raw, err := checkedArgs(planTool, encodeJSON(given, false))
	if err != nil {
		return nil, err
	}
	args, err := planArgsOf(raw)
	if err != nil {
		return nil, err
	}
	if attached {
		args.Content, args.Files = a.args.Content, a.args.Files
		if a.args.Name != "" {
			args.Name = a.args.Name
		}
	}
	return a.c.plan(ctx, args)
}

// record writes what the request came to. No text of it is in the log.
func (a *asking) record(took time.Duration, result any, err error) {
	chars := utf8.RuneCountInString(a.args.Request)
	data := fields{"request_chars": chars, "calls": a.calls, "actions": a.actions, "duration_ms": took.Milliseconds()}
	if err == nil {
		outcome := "answer"
		if view, ok := result.(map[string]any); ok && view["plan"] != nil {
			outcome = "plan"
		}
		data["outcome"] = outcome
		events.emit(mcpAsked, where{}, "The MCP assistant gave a session: "+outcome, data)
		return
	}
	kind, text := "internal_error", "an error inside NightAgent"
	if issue := askIssue(err); issue != nil {
		kind, text = issue.Code, issue.Message
	}
	data["kind"], data["err"] = kind, text
	var failure *askFailure
	if errors.As(err, &failure) && failure.status != 0 {
		data["status"] = failure.status
	}
	events.emit(mcpAskFailed, where{}, "The MCP assistant could not answer a session: "+text, data)
}
