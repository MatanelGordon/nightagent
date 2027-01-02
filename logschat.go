package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The chat of the Activity page (specification, section 9). The browser runs the
// loop of a question; the server passes single model calls on. It holds the
// token and the instructions, fills the template, hides secrets, counts the
// tokens, lets one call through at a time and keeps no conversation. This file
// reads a call and fills the template; logschat_call.go makes the call.

// logChatWords are the words in braces that the template must keep.
var logChatWords = []string{"{events}", "{overview}", "{history}", "{question}", "{work}", "{results}", "{task}"}

const (
	logChatSmallest = 8000 // below this limit of one call the chat is off
	logChatSpare    = 200  // tokens of each call that stay free
	logChatCalls    = 16   // calls of one question at most, the answer included
	logChatRounds   = 12   // lookups of one question at most, the highest logs.chat_rounds
	logChatParts    = 6    // parts of one scan at most
	logChatBusy     = "Another question is being answered. Try again in a moment."
)

// logChatFields are the texts of a call and their longest length in
// characters. The limit of tokens is checked after they are put together.
var logChatFields = []struct {
	name string
	most int
}{{"overview", 6000}, {"history", 6000}, {"question", 1500}, {"work", 12000}, {"results", 100000}, {"look_for", 300}}

// logChatTasks are the texts of {task}, one for each kind (section 9.5).
var logChatTasks = map[string]string{
	"action": "Choose the next action. Reply with one JSON object with the keys note, action, sql, target and question. Put what the last result showed into note, at most 300 characters. Leave keys that the action does not use empty. Lookups left: {n}.",
	"notes":  `Read the rows in <results>, part {i} of {n}. Write at most 120 words about: {question}. Name the rows as [#id]. Write "nothing" if there is nothing.`,
	"answer": "Write the answer for the operator in the language of the question. Begin with the answer itself. At most 250 words. Name the rows that show it as [#id]. Say what you could not find. If a query would help the operator to look further, add it in an sql code block, at most three.",
}

// logChatAsk is one call of the browser (specification, section 11).
type logChatAsk struct {
	Kind        string       `json:"kind"`
	Overview    string       `json:"overview"`
	History     string       `json:"history"`
	Question    string       `json:"question"`
	Work        string       `json:"work"`
	Results     string       `json:"results"`
	LookupsLeft int          `json:"lookups_left"`
	Part        int          `json:"part"`
	Parts       int          `json:"parts"`
	LookFor     string       `json:"look_for"`
	Spent       logChatSpent `json:"spent"`
}

// logChatSpent is what the question used before this call.
type logChatSpent struct {
	Calls      int   `json:"calls"`
	Prompt     int   `json:"prompt"`
	Completion int   `json:"completion"`
	Ms         int64 `json:"ms"`
}

// logChatTurn lets one call of the chat through at a time, from all tabs and
// browsers together.
var logChatTurn = make(chan struct{}, 1)

var (
	logChatTurnTaken    = func() {}
	logChatTurnReleased = func() {}
)

// logChatMemory is what the chat learned about the model server. It is kept
// until the settings change, which gives the engine new settings.
var logChatMemory struct {
	sync.Mutex
	settings *settings
	noSchema bool   // the server refused response_format
	tokenize string // "messages" (the default), "text" (refuses messages) or "none"
}

// logChatRemembered is what is known about the model server of these settings.
func logChatRemembered(s *settings) (noSchema bool, tokenize string) {
	logChatMemory.Lock()
	defer logChatMemory.Unlock()
	if logChatMemory.settings != s {
		return false, "messages"
	}
	return logChatMemory.noSchema, logChatMemory.tokenize
}

// logChatLearn notes something about the model server of these settings.
func logChatLearn(s *settings, noSchema bool, tokenize string) {
	logChatMemory.Lock()
	defer logChatMemory.Unlock()
	if logChatMemory.settings != s {
		logChatMemory.settings, logChatMemory.noSchema, logChatMemory.tokenize = s, false, "messages"
	}
	logChatMemory.noSchema = logChatMemory.noSchema || noSchema
	if tokenize != "" {
		logChatMemory.tokenize = tokenize
	}
}

// logChatInfo is what GET api/logs says about the chat. Context is L of section
// 9.3, Reply is R, and Limit is what one call may send.
type logChatInfo struct {
	Ready         bool    `json:"ready"`
	Code          string  `json:"code,omitempty"`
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
	model, hasModel := s.modelFor("logs")
	hasModel = hasModel && model.Model != ""
	context := min(s.integer("logs", "chat_context"), model.ContextWindow)
	reply := min(model.ReservedOutput, context/4)
	info := logChatInfo{Model: model.Model, Context: context, Reply: reply, Limit: max(0, context-reply-logChatSpare),
		Rounds: s.integer("logs", "chat_rounds"), Calls: logChatCalls, CharsPerToken: model.CharsPerToken}
	if address, err := url.Parse(model.URL); err == nil {
		info.Host = address.Host
	}
	info.Reason = logChatProblem(s, hasModel, context)
	if !hasModel {
		info.Code = "no_model"
	}
	info.Ready = info.Reason == ""
	return info
}

// logChatProblem is the reason why the chat is off, or "".
func logChatProblem(s *settings, hasModel bool, context int) string {
	if !hasModel {
		return "Choose a model for Activity inquiry in Settings › LLM models."
	}
	if context < logChatSmallest {
		return fmt.Sprintf("The chat needs at least %s tokens for one call, and the limit is %s, the smaller of logs.chat_context and the model's context window.",
			logChatNumber(logChatSmallest), logChatNumber(context))
	}
	name, b, err := s.readTemplate("logs", "chat_template")
	if err != nil {
		return "The chat template " + name + " cannot be read: " + templateProblem(err).Error() + ". Set logs.chat_template in Settings › Activity."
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
	s, model := e.s, e.model
	e.mu.Unlock()
	info := logChatStatus(s)
	if info.Reason != "" {
		if info.Code != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": info.Reason, "code": info.Code})
			return
		}
		apiError(w, http.StatusServiceUnavailable, errors.New(info.Reason))
		return
	}
	ask, err := logChatRead(r.Body)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	select {
	case logChatTurn <- struct{}{}:
		logChatTurnTaken()
		defer func() {
			<-logChatTurn
			logChatTurnReleased()
		}()
	default:
		apiError(w, http.StatusConflict, errors.New(logChatBusy))
		return
	}
	prompt, err := logChatPrompt(s, ask)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, err)
		return
	}
	config, _ := s.modelFor("logs")
	call := &logChatCall{s: s, config: config, info: info, ask: ask, prompt: prompt, model: configuredEngineModel(model, s, config), start: time.Now()}
	call.run(w, r)
}

// configuredEngineModel keeps the engine's model seam for tests while giving
// it the model selected for this use.
func configuredEngineModel(factory func(*settings) *reportModel, s *settings, config modelConfig) *reportModel {
	selected := *s
	selected.values = cloneConfig(s.values)
	selected.setReportModel(config)
	config.Uses = []string{"report"}
	selected.models = []modelConfig{config}
	return factory(&selected)
}

// logChatRead reads a call and refuses one that is wrong, by the name of its field.
func logChatRead(body io.Reader) (logChatAsk, error) {
	var ask logChatAsk
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&ask); err != nil {
		var wrongType *json.UnmarshalTypeError
		switch {
		case errors.As(err, &wrongType) && wrongType.Field != "":
			return ask, logsMistake("%s has the wrong type", wrongType.Field)
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			return ask, logsMistake("%s is not a field of a chat call", strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`))
		}
		return ask, logsMistake("kind must be action, notes or answer, in a JSON object: %v", err)
	}
	return ask, ask.check()
}

// check refuses texts that are too long and numbers that cannot be.
func (a logChatAsk) check() error {
	texts := map[string]string{"overview": a.Overview, "history": a.History, "question": a.Question, "work": a.Work, "results": a.Results, "look_for": a.LookFor}
	for _, f := range logChatFields {
		if utf8.RuneCountInString(texts[f.name]) > f.most {
			return logsMistake("%s is longer than %s characters", f.name, logChatNumber(f.most))
		}
	}
	switch spent := a.Spent; {
	case strings.TrimSpace(a.Question) == "":
		return logsMistake("question is empty")
	case a.LookupsLeft < 0 || a.LookupsLeft > logChatRounds:
		return logsMistake("lookups_left must be from 0 to %d", logChatRounds)
	case spent.Calls < 0 || spent.Calls >= logChatCalls || spent.Prompt < 0 || spent.Completion < 0 || spent.Ms < 0:
		return logsMistake("spent must count from 0, and fewer than %d calls", logChatCalls)
	case a.Kind != "notes":
		return nil
	case a.Parts < 1 || a.Parts > logChatParts || a.Part < 1 || a.Part > a.Parts:
		return logsMistake("part must be from 1 to parts, and parts from 1 to %d", logChatParts)
	case strings.TrimSpace(a.LookFor) == "":
		return logsMistake("look_for is empty, and a notes call needs it")
	}
	return nil
}

// logChatPrompt fills the template with the parts of the call, with known
// secrets hidden. A notes call leaves out overview, history and work so far.
func logChatPrompt(s *settings, ask logChatAsk) (string, error) {
	name, template, err := s.readTemplate("logs", "chat_template")
	if err != nil {
		return "", fmt.Errorf("The chat template %s cannot be read: %v", name, err)
	}
	hide := events.scrubber()
	clean := func(text string) string { return logChatData(hide.fresh().text(text)) }
	overview, history, work := clean(ask.Overview), clean(ask.History), clean(ask.Work)
	task := strings.Replace(logChatTasks[ask.Kind], "{n}", strconv.Itoa(ask.LookupsLeft), 1)
	if ask.Kind == "notes" {
		overview, history, work = "", "", ""
		task = strings.NewReplacer("{i}", strconv.Itoa(ask.Part), "{n}", strconv.Itoa(ask.Parts), "{question}", clean(ask.LookFor)).Replace(logChatTasks["notes"])
	}
	return strings.NewReplacer("{events}", logChatEvents(), "{overview}", overview, "{history}", history, "{question}", clean(ask.Question),
		"{work}", work, "{results}", clean(ask.Results), "{task}", task).Replace(string(template)), nil
}

// logChatTags are <results> and </results> in any case and spacing.
var logChatTags = regexp.MustCompile(`(?i)<\s*(/?)\s*results`)

// logChatData keeps text from the browser from opening or closing the data
// block of the template: <results> becomes < results> and </results> </ results>.
func logChatData(text string) string {
	return logChatTags.ReplaceAllString(text, "<$1 results")
}

// logChatEvents names every event for {events}: a line that says how to read
// the list, then one line per area with each area written once, as
// "step: started done", in the order of the registry and then the session
// rows. The explaining line comes from here and not from the template, so that
// a template that an operator copied earlier, with the old list in mind, still
// explains the new one.
func logChatEvents() string {
	var areas []string
	names := map[string][]string{}
	for _, d := range append(append([]*eventDef{}, eventList...), sessionEvents...) {
		area, name, _ := strings.Cut(d.Name, ".")
		if d.Retired {
			continue
		}
		if names[area] == nil {
			areas = append(areas, area)
		}
		names[area] = append(names[area], name)
	}
	lines := []string{"Each line is area: names. An event is area.name, as in event = 'step.failed'."}
	for _, area := range areas {
		lines = append(lines, area+": "+strings.Join(names[area], " "))
	}
	return strings.Join(lines, "\n")
}
