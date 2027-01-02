package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// The Settings assistant turns a sentence of the owner into proposed values for
// the Settings form. It only proposes: nothing is saved here. Each proposed
// value passes the check that Save uses, and a value that fails is reported,
// not proposed. The model is the one that the Settings assistant use of the
// LLM models names, called with the same client as the reports and the chat.

const (
	assistRequestChars = 2000       // the longest request, in characters
	assistPromptChars  = 20000      // the longest instructions kept in assistant.prompt
	assistBodyBytes    = 64 << 10   // the largest body of a call
	assistMaxOutput    = 4096       // the most tokens of an answer, also when the model may reserve more
	assistDescribe     = 300        // the longest description of a setting that the browser adds, in characters
	assistGuess        = 1.25       // an estimate of tokens gets a quarter more
	assistUse          = "settings" // the use of the LLM models that the assistant calls
)

// assistTurn lets one call run at a time, as the chat does.
var assistTurn = make(chan struct{}, 1)

// assistNotes are the settings that the assistant may change, with what each
// accepts. Everything else is refused, and assistRefusal says why.
var assistNotes = map[string]string{
	"schedule.days":              `list of English weekday names from Sunday to Saturday; [] means no working hours; not used while schedule.windows has rows`,
	"schedule.start":             `24-hour time "HH:MM", required; working hours begin then on each chosen day; not used while schedule.windows has rows`,
	"schedule.stop_after":        `24-hour time "HH:MM", or "" for 24 hours; working hours end then and nothing new starts after it, and one earlier than schedule.start means the next day; not used while schedule.windows has rows`,
	"schedule.windows":           `list of rows for hours that differ by day, such as ["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]; a row is days, a space and start-stop in 24-hour "HH:MM"; days are Sun, Mon, Tue, Wed, Thu, Fri, Sat as a range (Sun-Thu), a list (Mon,Wed) or "Every day"; a stop that is not later than the start is on the next day; at most 14 rows; while it has rows they are the working hours and schedule.days, schedule.start and schedule.stop_after are not used; [] means those three are used`,
	"schedule.timezone":          `IANA time zone name such as Asia/Jerusalem; the working hours use it`,
	"budget.retry_minutes":       `minutes before a step that hit a usage limit is tried again, more than 0`,
	"budget.cutoff":              `24-hour time "HH:MM", or "" for none; steps still waiting for a usage limit give up then`,
	"budget.max_retries":         `how many more times an ordinary failure is tried, 0 or more`,
	"budget.backoff":             `wait before the first retry, a positive duration such as 15s or 2m`,
	"budget.exit_codes":          `list of whole numbers: exit codes that count as a usage limit`,
	"chains.max_parallel_chains": `how many prompts run at once, at least 1`,
	"chains.branch_pattern":      `text for {branch} in prompts, with {date} and {chain}`,
	"harness.model":              `model name that the harness is asked for, or "" for its own default`,
	"harness.timeout":            `time one attempt may take, a positive duration such as 2h`,
	"report.parallel":            `how many reports are written at the same time, at least 1`,
	"report.retry_interval":      `wait before a failed report is tried again, a positive duration such as 5m`,
	"logs.level":                 `error, warn, info or debug`,
	"logs.file_mb":               `size at which a new log file starts, from 1 to 100`,
	"logs.keep_days":             `days log files are kept, from 0 to 3650; 0 keeps them until the total size is reached`,
	"logs.total_mb":              `most MiB of all log files together, at least twice logs.file_mb`,
	"logs.step_max_mb":           `most MiB of output kept for one attempt, from 0 to 10000`,
	"logs.step_keep_days":        `days the output of steps is kept, from 0 to 3650`,
	"logs.chat_context":          `most tokens one call of Ask on the Activity page may use, from 8000 to 32000`,
	"logs.chat_rounds":           `lookups Ask may make for one question, from 1 to 12`,
	"recurring.enabled":          `whether schedules run`,
	"recurring.scan_interval":    `how often the schedules folder is read, a duration from 1s to 5m`,
	"folders.snapshot":           `what a start does with the inbox prompts: keep, move or copy`,
	"folders.run_id_format":      `Go time layout that names a run; it must make one file name`,
	"folders.schedule_by_name":   `whether every start runs the inbox files ordered by their names`,
	"history.keep_days":          `days the exact prompts of a run are kept, from 0 to 3650; 0 keeps them forever`,
	"files.max_mb":               `most MiB of the files attached to one prompt together, from 1 to 1024`,
	"files.max_count":            `most files attached to one prompt, from 1 to 10000`,
}

// assistSecretName finds the settings that hold a secret by their names, so that
// a secret added later is refused before anyone lists it.
var assistSecretName = regexp.MustCompile(`(?i)token|password|secret|passphrase|api_?key|credential`)

// assistRefusal says why the assistant may not change a setting, or "" when it may.
func assistRefusal(s *settings, key string) string {
	section, name, _ := strings.Cut(key, ".")
	if _, known := defaults()[section][name]; !known {
		return "This is not a setting of NightAgent."
	}
	if variable := s.env[key]; variable != "" {
		return "The environment variable " + variable + " sets it, so it is read-only."
	}
	switch {
	case isSecretSetting(section, name) || assistSecretName.MatchString(name):
		return "It is a secret. The assistant never reads, proposes or changes secrets."
	case assistNotes[key] != "":
		return ""
	case section == "server":
		return "The listener, login and base path need a restart, and a wrong value can lock you out. Change them by hand."
	case section == "assistant":
		return "The assistant does not change its own instructions."
	case key == "recurring.scripts_enabled":
		return "Only the configuration file or the environment can change it."
	case section == "mcp":
		return "It decides what other sessions and hooks may do. Change it on Settings, Connect an AI."
	case section == "folders":
		return "A folder path needs a restart. Change it by hand."
	case section == "report":
		return "The model and its limits are set on the LLM models page."
	case section == "harness" || section == "claude":
		return "It decides which commands run, so it is changed by hand."
	case strings.HasSuffix(name, "pattern") || name == "patterns":
		return "A regular expression is changed by hand."
	case strings.HasSuffix(name, "template"):
		return "It names a file. Change it by hand."
	}
	return "The assistant does not change this setting."
}

// assistType names a stored type the way the owner thinks of it.
func assistType(value any) string {
	switch value.(type) {
	case int:
		return "whole number"
	case float64:
		return "number"
	case bool:
		return "true or false"
	case []string:
		return "list of text"
	case []int:
		return "list of whole numbers"
	}
	return "text"
}

// assistKeys are the settings that the assistant may change now, in order.
func assistKeys(s *settings) []string {
	var keys []string
	for key := range assistNotes {
		if assistRefusal(s, key) == "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// assistLocked are the settings of the list that the environment holds, so the
// model is told not to propose them and no value of them is sent.
func assistLocked(s *settings) []string {
	keys := []string{}
	for key := range assistNotes {
		if s.env[key] != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// assistPrompt is the instructions of the model: assistant.prompt, or else the
// file that assistant.template names, or its built-in copy.
func assistPrompt(s *settings) (string, error) {
	if text := strings.TrimSpace(s.str("assistant", "prompt")); text != "" {
		return text, nil
	}
	return assistTemplate(s)
}

// assistTemplate is the shipped or chosen file, which Reset to default brings back.
func assistTemplate(s *settings) (string, error) {
	name, b, err := s.readTemplate("assistant", "template")
	if err != nil {
		advice := fmt.Sprintf("Correct assistant.template, or set it to %s for the built-in instructions", defaults()["assistant"]["template"])
		if s.defaultTemplate("assistant", "template") {
			advice = "Repair the file, or remove it to use the built-in instructions"
		}
		return "", fmt.Errorf("the assistant's instructions %s cannot be read: %w. %s. You can also write instructions on the Settings assistant tab", name, templateProblem(err), advice)
	}
	if strings.TrimSpace(string(b)) == "" {
		return "", fmt.Errorf("the assistant's instructions %s are empty", name)
	}
	return string(b), nil
}

// assistInfo is what GET api/settings/assist says: whether the assistant can be
// used, which model would be asked, and the shipped instructions.
type assistInfo struct {
	Ready         bool   `json:"ready"`
	Code          string `json:"code,omitempty"`
	Reason        string `json:"reason,omitempty"`
	Model         string `json:"model,omitempty"`
	Host          string `json:"host,omitempty"`
	DefaultPrompt string `json:"default_prompt"`
	RequestChars  int    `json:"request_chars"`
	PromptChars   int    `json:"prompt_chars"`
	Reply         int    `json:"reply"`
	Timeout       string `json:"timeout,omitempty"`
}

func assistStatus(s *settings) assistInfo {
	model, hasModel := s.modelFor(assistUse)
	hasModel = hasModel && model.Model != "" && model.URL != ""
	info := assistInfo{Model: model.Model, RequestChars: assistRequestChars, PromptChars: assistPromptChars, Reply: min(model.ReservedOutput, assistMaxOutput)}
	if address, err := url.Parse(model.URL); err == nil {
		info.Host = address.Host
	}
	if model.RequestTimeout > 0 {
		info.Timeout = model.RequestTimeout.String()
	}
	fallback, fileErr := assistTemplate(s)
	info.DefaultPrompt = fallback
	switch {
	case !hasModel:
		info.Code, info.Reason = "no_model", "Choose a model for Settings assistant in Settings › LLM models."
	case fileErr != nil && strings.TrimSpace(s.str("assistant", "prompt")) == "":
		info.Code, info.Reason = "no_prompt", strings.ToUpper(fileErr.Error()[:1])+fileErr.Error()[1:]+"."
	}
	info.Ready = info.Reason == ""
	return info
}

// assistAsk is the body of a call.
type assistAsk struct {
	Request  string            `json:"request"`
	Section  string            `json:"section"`
	Describe map[string]string `json:"describe"`
}

// assistChange is one proposed value, as the browser gets it.
type assistChange struct {
	Key    string `json:"key"`
	Value  any    `json:"value"`
	Reason string `json:"reason"`
}

// assistRejected is a proposal that was left out, and why. Kind is unknown,
// refused, invalid, unchanged or repeated. A value is never here, so a secret
// that the model made up is not either.
type assistRejected struct {
	Key    string `json:"key"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

func (e *engine) settingsAssistAPI(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	s, pending := e.s, e.pending
	e.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		respond(w, assistStatus(s))
	case http.MethodPost:
		e.assist(w, r, s, pending)
	default:
		respondError(w, r, newScheduleError(http.StatusMethodNotAllowed, "method_not_allowed", "Use GET or POST."))
	}
}

func assistRead(w http.ResponseWriter, r *http.Request) (assistAsk, error) {
	var ask assistAsk
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&ask); err != nil {
		var tooBig *http.MaxBytesError
		var wrongType *json.UnmarshalTypeError
		switch {
		case errors.As(err, &tooBig):
			return ask, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
		case errors.As(err, &wrongType) && wrongType.Field != "":
			return ask, newScheduleError(http.StatusBadRequest, "bad_request", wrongType.Field+" has the wrong type.")
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			return ask, newScheduleError(http.StatusBadRequest, "bad_request", strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)+" is not a field of this call.")
		}
		return ask, newScheduleError(http.StatusBadRequest, "bad_request", "The body must be a JSON object with a request.")
	}
	ask.Request = strings.TrimSpace(ask.Request)
	switch {
	case ask.Request == "":
		return ask, newScheduleError(http.StatusBadRequest, "request_empty", "Write what the settings should do.")
	case utf8.RuneCountInString(ask.Request) > assistRequestChars:
		return ask, newScheduleError(http.StatusBadRequest, "request_too_long", fmt.Sprintf("The request has more than %d characters.", assistRequestChars))
	}
	return ask, nil
}

func (e *engine) assist(w http.ResponseWriter, r *http.Request, s, pending *settings) {
	info := assistStatus(s)
	if info.Reason != "" {
		respondError(w, r, newScheduleError(http.StatusServiceUnavailable, info.Code, info.Reason))
		return
	}
	ask, err := assistRead(w, r)
	if err != nil {
		respondError(w, r, err)
		return
	}
	select {
	case assistTurn <- struct{}{}:
		defer func() { <-assistTurn }()
	default:
		respondError(w, r, newScheduleError(http.StatusConflict, "busy", "Another request to the assistant is being answered. Try again in a moment."))
		return
	}
	system, err := assistPrompt(s)
	if err != nil {
		respondError(w, r, newScheduleError(http.StatusServiceUnavailable, "no_prompt", err.Error()))
		return
	}
	config, _ := s.modelFor(assistUse)
	content := assistContent(s, pending, ask)
	tokens := int(math.Ceil(float64(utf8.RuneCountInString(system)+utf8.RuneCountInString(content)) / config.CharsPerToken * assistGuess))
	if tokens+info.Reply > config.ContextWindow {
		e.assistFailed(ask, 0, "too_long", errors.New("the instructions and the request are more than the model can take"))
		respondError(w, r, newScheduleError(http.StatusRequestEntityTooLarge, "too_long", fmt.Sprintf("The instructions and the request need about %s tokens, more than the model can take with room for its answer. Shorten the instructions.", logChatNumber(tokens))))
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), config.RequestTimeout)
	defer cancel()
	client := newModelClient(config)
	defer client.client.CloseIdleConnections()
	reply, err := client.send(ctx, modelCall{purpose: "settings", input: assistInput(config, system, content, info.Reply)})
	if err != nil {
		if r.Context().Err() != nil { // The browser went away.
			return
		}
		status, kind := 0, "model_error"
		var failure *modelError
		if errors.As(err, &failure) {
			status = failure.Status
		}
		if errors.Is(err, context.DeadlineExceeded) || isTimeout(err) {
			kind = "timeout"
		}
		e.assistFailed(ask, status, kind, errors.New(assistFailureText(kind, status)))
		answer := map[string]any{"error": "The model server failed: " + events.scrubber().text(err.Error()), "code": kind}
		if status != 0 {
			answer["status"] = status
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(answer)
		return
	}
	parsed, problem := assistParse(reply.text, reply.finish)
	if problem != "" {
		e.assistFailed(ask, 0, "bad_answer", errors.New("the answer was not the JSON that the assistant needs"))
		respondError(w, r, newScheduleError(http.StatusBadGateway, "bad_answer", problem+" Try again, or write the request more plainly."))
		return
	}
	changes, rejected := e.assistCheck(s, pending, parsed)
	note := cutText(strings.TrimSpace(events.scrubber().text(parsed.Note)), 1000)
	keys := make([]string, 0, len(changes))
	for _, change := range changes {
		keys = append(keys, change.Key)
	}
	events.emit(settingsAssistAsked, where{}, fmt.Sprintf("The Settings assistant proposed %d changes", len(changes)), fields{
		"slot": assistUse, "request_chars": utf8.RuneCountInString(ask.Request), "changes": len(changes), "rejected": len(rejected), "keys": keys,
		"duration_ms": time.Since(start).Milliseconds(),
	})
	respond(w, map[string]any{"changes": changes, "rejected": rejected, "note": note, "model": config.Model, "use": assistUse})
}

// isTimeout is true for the timeout of the HTTP client of the model, which does not wrap context.DeadlineExceeded.
func isTimeout(err error) bool {
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}

func assistFailureText(kind string, status int) string {
	switch {
	case kind == "timeout":
		return "The model server did not answer in time"
	case status != 0:
		return fmt.Sprintf("The model server answered %d", status)
	}
	return "The model server could not be reached"
}

// assistFailed writes settings.assist_failed. It holds only lengths, the use and a fixed text.
func (e *engine) assistFailed(ask assistAsk, status int, kind string, err error) {
	f := fields{"slot": assistUse, "request_chars": utf8.RuneCountInString(ask.Request), "kind": kind, "err": err}
	if status != 0 {
		f["status"] = status
	}
	events.emit(settingsAssistFailed, where{}, "The Settings assistant could not answer: "+err.Error(), f)
}

// assistSections are the tabs of the Settings page, which the browser may name as a hint.
var assistSections = []string{"schedule", "budget", "harness", "models", "logs", "recurring", "folders", "server", "history", "sources", "assistant"}

// assistContent is the message of the owner: the request, the schema and the
// current values of the settings that may be changed. Secrets are not in it,
// nor the settings that the environment holds.
func assistContent(s, pending *settings, ask assistAsk) string {
	type entry struct {
		Key         string `json:"key"`
		Type        string `json:"type"`
		Note        string `json:"note"`
		Description string `json:"description,omitempty"`
	}
	hide := events.scrubber()
	schema := []entry{}
	current := map[string]any{}
	for _, key := range assistKeys(s) {
		section, name, _ := strings.Cut(key, ".")
		item := entry{Key: key, Type: assistType(defaults()[section][name]), Note: assistNotes[key]}
		if text := strings.TrimSpace(ask.Describe[key]); text != "" {
			item.Description = cutText(hide.fresh().text(text), assistDescribe)
		}
		schema = append(schema, item)
		current[key] = pending.values[section][name]
	}
	focus := ""
	if slices.Contains(assistSections, ask.Section) {
		focus = ask.Section
	}
	b, _ := json.Marshal(map[string]any{"request": ask.Request, "focus": focus, "schema": schema, "current": current, "locked": assistLocked(s)})
	return string(b)
}

// assistInput is the body of the call: the instructions, the message, the cap on
// the answer, and the reasoning effort as the reports and the chat send it.
func assistInput(config modelConfig, system, content string, reply int) map[string]any {
	input := map[string]any{"model": config.Model, "max_tokens": reply, "temperature": 0,
		"messages": []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": content}}}
	if effort := config.ReasoningEffort; effort != "" {
		input["reasoning_effort"] = effort
		input["reasoning"] = map[string]string{"effort": effort}
	}
	return input
}

// assistAnswer is what the instructions ask the model for.
type assistAnswer struct {
	Changes []assistProposal `json:"changes"`
	Note    string           `json:"note"`
}

type assistProposal struct {
	Key    string          `json:"key"`
	Value  json.RawMessage `json:"value"`
	Reason string          `json:"reason"`
}

// assistParse reads the answer as one JSON object, also behind a <think> block
// or in a code block, and says what is wrong with an answer that cannot be used.
func assistParse(text, finish string) (assistAnswer, string) {
	var answer assistAnswer
	if finish == "length" {
		return answer, "The answer was cut off at its token limit."
	}
	body := logChatThought(text)
	start := strings.IndexByte(body, '{')
	if start < 0 {
		return answer, "The answer is not a JSON object."
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(strings.NewReader(body[start:])).Decode(&raw); err != nil {
		return answer, "The answer is not a JSON object."
	}
	_, hasChanges := raw["changes"]
	_, hasNote := raw["note"]
	if !hasChanges && !hasNote {
		return answer, `The answer has neither "changes" nor "note".`
	}
	if hasChanges && string(raw["changes"]) != "null" {
		if err := json.Unmarshal(raw["changes"], &answer.Changes); err != nil {
			return answer, `The answer's "changes" is not a list of changes.`
		}
	}
	if hasNote && string(raw["note"]) != "null" {
		if err := json.Unmarshal(raw["note"], &answer.Note); err != nil {
			return answer, `The answer's "note" is not text.`
		}
	}
	return answer, ""
}

// assistCheck gives each proposal the check that Save gives the settings, on top
// of the settings that the earlier proposals already passed. What fails is
// reported, and what passes is returned as it would be stored.
func (e *engine) assistCheck(s, pending *settings, answer assistAnswer) ([]assistChange, []assistRejected) {
	changes, rejected := []assistChange{}, []assistRejected{}
	hide := events.scrubber()
	stored, after := cloneConfig(pending.stored), pending
	seen := map[string]bool{}
	for _, proposal := range answer.Changes {
		key := strings.TrimSpace(proposal.Key)
		reject := func(kind, reason string) {
			rejected = append(rejected, assistRejected{Key: cutText(key, 120), Kind: kind, Reason: reason})
		}
		section, name, dotted := strings.Cut(key, ".")
		switch {
		case key == "" || !dotted:
			reject("unknown", "The proposal names no setting.")
			continue
		case seen[key]:
			reject("repeated", "The assistant proposed it twice. The first proposal stands.")
			continue
		}
		seen[key] = true
		if why := assistRefusal(s, key); why != "" {
			kind := "refused"
			if _, known := defaults()[section][name]; !known {
				kind = "unknown"
			}
			reject(kind, why)
			continue
		}
		value, why := assistValue(defaults()[section][name], proposal.Value)
		if why != "" {
			reject("invalid", why)
			continue
		}
		trial := cloneConfig(stored)
		if err := merge(trial, config{section: {name: value}}); err != nil {
			reject("invalid", assistProblem(err))
			continue
		}
		next, err := effectiveWith(pending.file, trial, pending.contextSet, pending.storedSources, pending.storedModels)
		if err == nil {
			err = outputSaveRefusal(after, next)
		}
		if err != nil {
			reject("invalid", assistProblem(err))
			continue
		}
		if sameValue(pending.values[section][name], next.values[section][name]) {
			reject("unchanged", "It already has this value.")
			continue
		}
		stored, after = trial, next
		changes = append(changes, assistChange{Key: key, Value: next.values[section][name], Reason: cutText(strings.TrimSpace(hide.fresh().text(proposal.Reason)), 300)})
	}
	if !after.advanced() {
		return changes, rejected
	}
	// With all proposals rows are the working hours: one for a setting of
	// Simple would change nothing that anybody sees, wherever it stands.
	return slices.DeleteFunc(changes, func(change assistChange) bool {
		unused := slices.Contains(simpleHours, change.Key)
		if unused {
			rejected = append(rejected, assistRejected{Key: change.Key, Kind: "refused", Reason: "The rows of schedule.windows are the working hours, so this setting is not in use. Change the rows, or propose schedule.windows as [] to use it again."})
		}
		return unused
	}), rejected
}

// assistProblem is the error of a check, for the owner.
func assistProblem(err error) string {
	return cutText(events.scrubber().text(strings.ReplaceAll(err.Error(), "\n", " ")), 300)
}

// assistValue reads a proposed value as the type that the setting is stored in,
// and refuses a different type instead of converting it.
func assistValue(like any, raw json.RawMessage) (any, string) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, "The proposal has no value."
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, "The value is not JSON."
	}
	wrong := fmt.Sprintf("The value must be a %s.", assistType(like))
	whole := func(item any) bool {
		number, ok := item.(float64)
		return ok && number == math.Trunc(number) && math.Abs(number) < 1<<31
	}
	switch like.(type) {
	case string:
		text, ok := value.(string)
		if !ok || utf8.RuneCountInString(text) > 500 {
			return nil, wrong
		}
		return text, ""
	case int:
		if !whole(value) {
			return nil, wrong
		}
		return int(value.(float64)), ""
	case float64:
		if _, ok := value.(float64); !ok {
			return nil, wrong
		}
		return value, ""
	case bool:
		if _, ok := value.(bool); !ok {
			return nil, wrong
		}
		return value, ""
	case []string:
		list, ok := value.([]any)
		if !ok || len(list) > 100 {
			return nil, wrong
		}
		texts := make([]string, 0, len(list))
		for _, item := range list {
			text, ok := item.(string)
			if !ok || utf8.RuneCountInString(text) > 500 {
				return nil, wrong
			}
			texts = append(texts, text)
		}
		return texts, ""
	case []int:
		list, ok := value.([]any)
		if !ok || len(list) > 100 {
			return nil, wrong
		}
		numbers := make([]int, 0, len(list))
		for _, item := range list {
			if !whole(item) {
				return nil, wrong
			}
			numbers = append(numbers, int(item.(float64)))
		}
		return numbers, ""
	}
	return nil, wrong
}
