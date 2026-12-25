package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	enqueueSucceededEvent = define(eventDef{Name: "prompt.enqueued", Level: "info",
		Meaning: "A past prompt was put back as a waiting file in its source",
		Fields: []fieldDef{
			field("file", "The name of the waiting file"),
			field("source?", "The source that now holds the waiting file; absent for folders.inbox"),
			field("renamed", "Whether conflict handling changed the file name"),
			field("edited", "Whether the operator changed the prompt text"),
		}})
	enqueueFailedEvent = define(eventDef{Name: "prompt.enqueue_failed", Level: "error",
		Meaning: "A past prompt could not be put back as a waiting file",
		Hint:    "Check the permissions and free space of the inbox folder.",
		Fields: []fieldDef{
			field("file", "The file name NightAgent tried"),
			field("source?", "The source that was meant to hold the waiting file; absent for folders.inbox"),
		}})
	enqueueRefusedEvent = define(eventDef{Name: "prompt.enqueue_refused", Level: "info",
		Meaning: "A past prompt was not put back, because its name or step number is taken or cannot be used",
		Hint:    "Choose another name, or a step number that is free.",
		Fields: []fieldDef{
			field("file", "The file name NightAgent tried"),
			field("source?", "The source that was meant to hold the waiting file; absent for folders.inbox"),
			field("why", "name_taken, position_taken, no_free_name or invalid_name"),
		}})
)

type enqueueRequest struct {
	Items      []enqueueRequestItem `json:"items"`
	OnConflict string               `json:"on_conflict"`
	Draft      bool                 `json:"draft"`
}

type enqueueRequestItem struct {
	Run     string  `json:"run"`
	Step    string  `json:"step"`
	Content *string `json:"content"`
	Name    *string `json:"name"`
	Source  *string `json:"source"`
}

type enqueueResponse struct {
	Message string          `json:"message"`
	Items   []enqueueResult `json:"items"`
	Failed  *enqueueFailure `json:"failed"`
}

type enqueueResult struct {
	Run     string `json:"run"`
	Step    string `json:"step"`
	Name    string `json:"name"`
	Source  string `json:"source"`
	Renamed bool   `json:"renamed"`
	Edited  bool   `json:"edited"`
}

type enqueueFailure struct {
	Index  int               `json:"index"`
	Run    string            `json:"run"`
	Step   string            `json:"step"`
	Code   string            `json:"code"`
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

type enqueueCandidate struct {
	name    string
	chain   string
	renamed bool
}

// historyEnqueue puts archived prompts back as waiting files. It holds e.mu
// only to find the run and copy the step and settings; it reads the archived
// copy after e.mu is released. enqueuePrompt owns the check and write, and is
// always called after e.mu is released.
func (e *engine) historyEnqueue(w http.ResponseWriter, req *http.Request, _ historyRef) (any, error) {
	var input enqueueRequest
	if err := readScheduleBody(w, req, &input); err != nil {
		return nil, err
	}
	if len(input.Items) == 0 || len(input.Items) > 200 {
		return nil, invalidRequest("Use 1 to 200 items.")
	}
	if input.OnConflict == "" {
		input.OnConflict = "fail"
	}
	if input.OnConflict != "fail" && input.OnConflict != "rename" {
		return nil, invalidRequest("on_conflict must be fail or rename.")
	}
	seen := map[string]bool{}
	for _, item := range input.Items {
		key := item.Run + "\x00" + item.Step
		if seen[key] {
			return nil, invalidRequest("Each run and step may appear only once.")
		}
		seen[key] = true
	}

	answer := enqueueResponse{Message: "Put back as " + input.waitsAs() + ".", Items: []enqueueResult{}}
	chosenChains := map[string]string{}
	for i, item := range input.Items {
		result, issue := e.enqueueItem(req, input, i, chosenChains)
		if issue == nil {
			answer.Items = append(answer.Items, result)
			continue
		}
		if len(answer.Items) == 0 {
			return nil, issue
		}
		answer.Failed = &enqueueFailure{Index: i, Run: item.Run, Step: item.Step, Code: issue.Code, Error: issue.Message, Fields: issue.Fields}
		return answer, nil
	}
	return answer, nil
}

// waitsAs says what the prompts of the request become.
func (input enqueueRequest) waitsAs() string {
	if input.Draft {
		return "a draft"
	}
	return "a waiting file"
}

func (e *engine) enqueueItem(req *http.Request, input enqueueRequest, index int, chosenChains map[string]string) (enqueueResult, *scheduleError) {
	item := input.Items[index]
	e.mu.Lock()
	_, found, err := e.historyStep(item.Run, item.Step)
	var st step
	var s *settings
	if err == nil {
		st = *found
		s = e.s
	}
	e.mu.Unlock()
	if err != nil {
		return enqueueResult{}, enqueueIssue(req, err)
	}
	if st.Detached && item.Source == nil {
		return enqueueResult{}, enqueueStorageIssue(errSourceGone, index, st.Name)
	}
	raw, _, err := historyCopy(s, item.Run, item.Step, 0)
	if err != nil {
		return enqueueResult{}, enqueueIssue(req, err)
	}
	if item.Content != nil {
		raw = []byte(*item.Content)
	}
	target := st.Source
	if item.Source != nil {
		target = *item.Source
	}
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	byName := s.flag("folders", "schedule_by_name") && !input.Draft
	base, issue := enqueueBase(pattern, st, item.Name, index, byName)
	if issue != nil {
		return enqueueResult{}, issue
	}
	if src, ok := e.sourceNamed(target); ok && input.Draft {
		base = draftName(pattern, src.Config().ScheduleByName, base)
	}
	baseChain, _, err := inboxPosition(pattern, base, byName)
	if err != nil {
		return enqueueResult{}, enqueueFieldError(http.StatusUnprocessableEntity, "invalid_name", enqueueField(index, "name"), err.Error())
	}
	candidates, err := enqueueCandidates(pattern, base, input.OnConflict, chosenChains[baseChain], byName)
	if err != nil {
		return enqueueResult{}, enqueueFieldError(http.StatusUnprocessableEntity, "invalid_name", enqueueField(index, "name"), err.Error())
	}

	for _, candidate := range candidates {
		parsed := historyPrompt(s, candidate.name, &st, raw)
		if parsed.Issue != "" {
			field := enqueueField(index, "")
			if item.Content != nil {
				field = enqueueField(index, "content")
			}
			return enqueueResult{}, enqueueFieldError(http.StatusUnprocessableEntity, "invalid_prompt", field, parsed.Issue)
		}
		files := ""
		err = nil
		if st.Files != nil {
			files, err = archivedFilesDir(s, item.Run, item.Step)
		}
		if err == nil {
			err = e.enqueuePrompt(req.Context(), target, candidate.name, raw, files, input.Draft)
		}
		var refusal *filesError
		if errors.As(err, &refusal) {
			return enqueueResult{}, noteNotEnqueued(item, target, candidate.name, filesRefusal(candidate.name, target, refusal), err)
		}
		if err == nil {
			chosenChains[baseChain] = candidate.chain
			edited := item.Content != nil
			data := fields{"file": candidate.name, "renamed": candidate.renamed, "edited": edited}
			if target != "" {
				data["source"] = target
			}
			events.emit(enqueueSucceededEvent, where{Run: item.Run, Step: item.Step}, candidate.name+" was put back as "+input.waitsAs(), data)
			return enqueueResult{Run: item.Run, Step: item.Step, Name: candidate.name, Source: target, Renamed: candidate.renamed, Edited: edited}, nil
		}
		if input.OnConflict == "rename" && (errors.Is(err, fs.ErrExist) || errors.Is(err, errPositionTaken)) {
			continue // Only a put back that ends without a file is a failure.
		}
		return enqueueResult{}, noteNotEnqueued(item, target, candidate.name, enqueueStorageIssue(err, index, candidate.name), err)
	}
	issue = enqueueFieldError(http.StatusConflict, "no_free_name", enqueueField(index, "name"), "No free prompt name was found.")
	return enqueueResult{}, noteNotEnqueued(item, target, candidates[len(candidates)-1].name, issue, err)
}

func enqueueBase(pattern *regexp.Regexp, st step, given *string, index int, byName bool) (string, *scheduleError) {
	if given != nil {
		if _, _, err := inboxPosition(pattern, *given, byName); err != nil {
			return "", enqueueFieldError(http.StatusUnprocessableEntity, "invalid_name", enqueueField(index, "name"), err.Error())
		}
		return *given, nil
	}
	base := st.sourceFile()
	if _, _, err := inboxPosition(pattern, base, byName); err == nil {
		return base, nil
	}
	base = "1" + st.Chain + "-" + st.Slug + ".md"
	if _, _, err := inboxPosition(pattern, base, byName); err != nil {
		return "", enqueueFieldError(http.StatusUnprocessableEntity, "name_required", enqueueField(index, "name"), "Give this prompt a name that matches chains.pattern.")
	}
	return base, nil
}

func enqueueCandidates(pattern *regexp.Regexp, base, onConflict, preferred string, byName bool) ([]enqueueCandidate, error) {
	chain, order, err := inboxPosition(pattern, base, byName)
	if err != nil {
		return nil, err
	}
	result := []enqueueCandidate{{name: base, chain: chain}}
	if onConflict != "rename" {
		return result, nil
	}
	if !byName {
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		for n := 2; n <= 21; n++ {
			result = append(result, enqueueCandidate{name: fmt.Sprintf("%s-%d%s", stem, n, ext), renamed: true})
		}
		return result, nil
	}
	match := pattern.FindStringSubmatchIndex(base)
	if len(match) < 6 || match[2] < 0 || match[3] < 0 || match[4] < 0 || match[5] < 0 {
		return result, nil
	}
	seen := map[string]bool{base: true}
	add := func(name, wantChain string, wantOrder int) {
		if seen[name] {
			return
		}
		gotChain, gotOrder, err := inboxPosition(pattern, name, true)
		if err != nil || gotChain != wantChain || gotOrder != wantOrder {
			return
		}
		seen[name] = true
		result = append(result, enqueueCandidate{name: name, chain: gotChain, renamed: name != base})
	}
	addChain := func(next string) {
		if len(next) != 1 || next[0] < 'a' || next[0] > 'z' || next == chain {
			return
		}
		add(base[:match[4]]+next+base[match[5]:], next, order)
	}
	addChain(preferred)
	for letter := 'a'; letter <= 'z'; letter++ {
		addChain(string(letter))
	}
	for next := order + 1; next <= order+20; next++ {
		name := base[:match[2]] + strconv.Itoa(next) + base[match[3]:]
		add(name, chain, next)
	}
	return result, nil
}

// noteNotEnqueued writes why an item was not put back, and returns issue, which
// is its answer. A name is for the person to change, so it is no failure.
func noteNotEnqueued(item enqueueRequestItem, source, name string, issue *scheduleError, err error) *scheduleError {
	data := fields{"file": name}
	if source != "" {
		data["source"] = source
	}
	at := where{Run: item.Run, Step: item.Step}
	switch issue.Code {
	case "name_taken", "position_taken", "no_free_name", "invalid_name":
		data["why"] = issue.Code
		events.emit(enqueueRefusedEvent, at, name+" was not put back: "+issue.Message, data)
	default:
		data["err"] = err
		events.emit(enqueueFailedEvent, at, name+" could not be put back as a waiting file: "+err.Error(), data)
	}
	return issue
}

func enqueueStorageIssue(err error, index int, name string) *scheduleError {
	field := enqueueField(index, "name")
	switch {
	case errors.Is(err, fs.ErrExist):
		return enqueueFieldError(http.StatusConflict, "name_taken", field, waitingNameTaken(name))
	case errors.Is(err, errPositionTaken):
		return enqueueFieldError(http.StatusConflict, "position_taken", field, "Another waiting file already has this step position.")
	case errors.Is(err, errSourceGone):
		return enqueueFieldError(http.StatusConflict, "source_gone", enqueueField(index, "source"), "This source is no longer available. Choose the Inbox and try again.")
	case errors.Is(err, errSourceUnavailable):
		issue := enqueueFieldError(http.StatusServiceUnavailable, "source_unavailable", enqueueField(index, "source"), "This source cannot be reached now. Try putting the waiting file back later.")
		issue.Retryable = true
		return issue
	}
	var bad wrongInput
	if errors.As(err, &bad) {
		return enqueueFieldError(http.StatusUnprocessableEntity, "invalid_name", field, bad.Error())
	}
	return enqueueFieldError(http.StatusInternalServerError, "internal_error", field, "The prompt could not be put back as a waiting file. See the service log.")
}

// enqueueIssue is the answer to an item whose copy could not be found or read.
// An error of the share is written as request.failed, which the answer points to.
func enqueueIssue(req *http.Request, err error) *scheduleError {
	var issue *scheduleError
	if errors.As(err, &issue) {
		return issue
	}
	failedRequest(req, http.StatusInternalServerError, err)
	return newScheduleError(http.StatusInternalServerError, "internal_error", "The history copy could not be read. See the service log.")
}

func enqueueFieldError(status int, code, field, message string) *scheduleError {
	issue := newScheduleError(status, code, message)
	if field != "" {
		issue.Fields = map[string]string{field: issue.Message}
	}
	return issue
}

func enqueueField(index int, name string) string {
	field := fmt.Sprintf("items[%d]", index)
	if name != "" {
		field += "." + name
	}
	return field
}
