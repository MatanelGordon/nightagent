package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type runsPostInput struct {
	Name         *string                 `json:"name"`
	Content      *string                 `json:"content"`
	Source       *string                 `json:"source"`
	File         *string                 `json:"file"`
	History      *queueHistoryInput      `json:"history"`
	HistorySteps *queueHistoryStepsInput `json:"history_steps"`
}

type immediateRunAnswer struct {
	*run
	Behind string `json:"behind,omitempty"`
}

// postRuns starts either the ordinary inbox or a new run made directly from
// one queue origin. Preparing an origin reads its source without holding the
// engine lock; committing the run is serialized with every other start.
func (e *engine) postRuns(w http.ResponseWriter, req *http.Request) {
	var input runsPostInput
	if err := readRunsPostBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if !input.direct() {
		e.postInboxRun(w, req)
		return
	}
	e.postDirectRun(w, req, input)
}

func (input runsPostInput) direct() bool {
	return input.Name != nil || input.Content != nil || input.Source != nil || input.File != nil || input.History != nil || input.HistorySteps != nil
}

func (input runsPostInput) queueInput() queuePostInput {
	value := queuePostInput{Content: input.Content, History: input.History, HistorySteps: input.HistorySteps, NewChain: true}
	if input.Name != nil {
		value.Name = *input.Name
	}
	if input.Source != nil {
		value.Source = *input.Source
	}
	if input.File != nil {
		value.File = *input.File
	}
	return value
}

func readRunsPostBody(w http.ResponseWriter, req *http.Request, input *runsPostInput) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxRequestBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
	}
	if err != nil {
		return invalidRequest("The request could not be read.")
	}
	if strings.TrimSpace(string(body)) == "" {
		return nil
	}
	if !utf8.Valid(body) {
		return invalidRequest("The request must be UTF-8 text.")
	}
	if err = strictJSON(body, input); err != nil {
		return invalidRequest("Invalid request: " + err.Error())
	}
	return nil
}

func (e *engine) postInboxRun(w http.ResponseWriter, req *http.Request) {
	e.mu.Lock()
	r, err := e.trigger("manual", time.Now())
	var body []byte
	if err == nil {
		body, err = json.Marshal(r)
		if err != nil {
			e.noteStartError("manual", err)
		}
	}
	e.mu.Unlock()
	if err != nil {
		respondError(w, req, startAPIError(err))
		return
	}
	respondCreatedRun(w, body)
}

func (e *engine) postDirectRun(w http.ResponseWriter, req *http.Request, input runsPostInput) {
	queueInput := input.queueInput()
	trigger := "immediate"
	if input.History != nil || input.HistorySteps != nil {
		trigger = "rerun"
	}
	ran, end := e.scheduleWaiting()
	defer end()
	candidates, err := e.prepareQueuePost(req.Context(), queueInput)
	if err != nil {
		e.noteDirectStartError(trigger, err)
		respondError(w, req, err)
		return
	}
	empty := &queueState{Revision: newQueueRevision(), Chains: []string{}, Entries: []queueEntry{}}
	build, err := e.buildQueueAdditions(empty, queueInput, candidates)
	if err != nil {
		e.noteDirectStartError(trigger, err)
		respondError(w, req, err)
		return
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	staged, err := stageQueueCandidates(req.Context(), s, candidates, &build, false)
	if err != nil {
		e.noteDirectStartError(trigger, err)
		respondError(w, req, err)
		return
	}
	defer removeQueueAPIStages(s, staged)
	items := directPrompts(candidates, build.entries, staged)

	e.mu.Lock()
	behind := e.slotOwner()
	err = e.queueCandidatesKept(s, candidates, build.entries, ran)
	if err == nil && e.stopping() {
		err = &startError{Reason: "error", Err: errStopping}
	} else if err == nil {
		run, startErr := e.createRun(time.Now(), items, nil, nil, trigger)
		err = startErr
		if err == nil {
			answer := immediateRunAnswer{run: run}
			if behind != nil {
				answer.Behind = behind.ID
			}
			body, encodeErr := json.Marshal(answer)
			if encodeErr == nil {
				e.mu.Unlock()
				respondCreatedRun(w, body)
				return
			}
			err = encodeErr
		}
	}
	e.noteDirectStartError(trigger, err)
	e.mu.Unlock()
	var failed *startError
	if errors.As(err, &failed) {
		err = startAPIError(err)
	}
	respondError(w, req, err)
}

func respondCreatedRun(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)
}

// directPrompts turns the same staged empty-queue build used by
// POST /api/queue into run prompts.
func directPrompts(candidates []queueCandidate, entries []queueEntry, staged map[string]string) []prompt {
	byID := map[string]queueEntry{}
	for _, entry := range entries {
		byID[entry.ID] = entry
	}
	items := make([]prompt, 0, len(entries))
	for i, entry := range entries {
		candidate := candidates[i]
		parsed := parsePrompt(snapshotPattern, "0"+entry.Name, candidate.raw)
		parsed.Name = entry.Name
		parsed.Chain = entry.Chain
		parsed.Slug = strings.TrimSuffix(entry.Name, filepath.Ext(entry.Name))
		parsed.Source = entry.Source
		parsed.File = entry.File
		parsed.RerunOf = entry.RerunOf
		for _, parent := range entry.After {
			parsed.After = append(parsed.After, byID[parent].Name)
		}
		if entry.Files != nil {
			parsed.Files, parsed.FilesDir = entry.Files, filepath.Join(staged[entry.ID], "files")
		}
		items = append(items, parsed)
	}
	return items
}

// historyPromptDetached preserves the answer destination decision that a
// queued rerun would make, without adding a temporary entry to the real queue.
// The caller holds e.mu.
func (e *engine) historyPromptDetached(p prompt) bool {
	if p.RerunOf == nil {
		return false
	}
	r := e.getRun(p.RerunOf.Run)
	if r != nil {
		if original := r.getStep(p.RerunOf.Step); original != nil && original.Detached {
			return true
		}
	}
	return canonicalWaitingSource(p.Source) != "" && e.currentSources().byID[p.Source] == nil
}

func (e *engine) noteDirectStartError(trigger string, err error) {
	var failed *startError
	if errors.As(err, &failed) {
		e.noteStartError(trigger, err)
		return
	}
	failed = &startError{Reason: "error", Err: err}
	var issue *scheduleError
	if errors.As(err, &issue) && issue.Code == "invalid_prompt" {
		failed.Reason = "invalid_prompt"
	}
	e.noteStartError(trigger, failed)
}

func startAPIError(err error) *scheduleError {
	var failed *startError
	if !errors.As(err, &failed) {
		return newScheduleError(http.StatusInternalServerError, "start_failed", "The run could not start. The Logs page has the details.")
	}
	switch {
	case failed.Reason == "nothing":
		return newScheduleError(http.StatusConflict, "nothing_scheduled", "Nothing is scheduled. Add a prompt first.")
	case failed.Busy:
		issue := newScheduleError(http.StatusConflict, "start_busy", "NightAgent is still collecting prompts. Try again in a moment.")
		issue.Retryable = true
		return issue
	case failed.Reason == "run_active":
		return newScheduleError(http.StatusConflict, "run_active", "A run is already in progress.")
	case failed.Reason == "invalid_prompt":
		problem := strings.TrimSpace(strings.TrimPrefix(failed.Err.Error(), failed.File+":"))
		message := fmt.Sprintf("%s cannot run: %s.", failed.File, strings.TrimSuffix(problem, "."))
		issue := newScheduleError(http.StatusConflict, "invalid_prompt", message)
		issue.Fields = map[string]string{"file": issue.Message}
		return issue
	default:
		return newScheduleError(http.StatusInternalServerError, "start_failed", "The run could not start. The Logs page has the details.")
	}
}
