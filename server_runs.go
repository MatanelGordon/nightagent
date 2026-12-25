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
	History      *queueHistoryInput      `json:"history"`
	HistorySteps *queueHistoryStepsInput `json:"history_steps"`
}

type immediateRunAnswer struct {
	*run
	Behind string `json:"behind,omitempty"`
}

// postRuns starts either the ordinary inbox or a new run made directly from
// kept History copies. Preparing a history selection reads its copies without
// holding the engine lock; committing the run is serialized with every other
// start.
func (e *engine) postRuns(w http.ResponseWriter, req *http.Request) {
	var input runsPostInput
	if err := readRunsPostBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if input.History != nil && input.HistorySteps != nil {
		respondError(w, req, invalidRequest("Choose history or history_steps, not both."))
		return
	}
	if input.History == nil && input.HistorySteps == nil {
		e.postInboxRun(w, req)
		return
	}
	e.postHistoryRun(w, req, input)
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

func (e *engine) postHistoryRun(w http.ResponseWriter, req *http.Request, input runsPostInput) {
	body, err := e.startHistoryRun(input, nil)
	if err != nil {
		respondError(w, req, err)
		return
	}
	respondCreatedRun(w, body)
}

// startHistoryRun begins a run of kept copies and gives it as JSON. agree, when
// it is set, has a last look at what would run.
func (e *engine) startHistoryRun(input runsPostInput, agree func([]prompt) error) ([]byte, error) {
	queueInput := queuePostInput{History: input.History, HistorySteps: input.HistorySteps, NewChain: true}
	var candidates []queueCandidate
	var err error
	if input.History != nil {
		candidates, err = e.prepareHistoryCandidate("", *input.History)
	} else {
		candidates, err = e.prepareHistoryCandidates(*input.HistorySteps)
	}
	if err != nil {
		e.noteHistoryStartError(err)
		return nil, err
	}
	empty := &queueState{Revision: newQueueRevision(), Chains: []string{}, Entries: []queueEntry{}}
	build, err := e.buildQueueAdditions(empty, queueInput, candidates)
	if err != nil {
		e.noteHistoryStartError(err)
		return nil, err
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	items, err := immediatePrompts(s, candidates, build.entries)
	if err != nil {
		e.noteHistoryStartError(err)
		return nil, err
	}
	if agree != nil {
		if err = agree(items); err != nil {
			return nil, err
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	behind := e.slotOwner()
	if e.stopping() {
		err = &startError{Reason: "error", Err: errStopping}
	} else {
		run, startErr := e.createRun(time.Now(), items, nil, nil, "rerun")
		err = startErr
		if err == nil {
			answer := immediateRunAnswer{run: run}
			if behind != nil {
				answer.Behind = behind.ID
			}
			body, encodeErr := json.Marshal(answer)
			if encodeErr == nil {
				return body, nil
			}
			err = encodeErr
		}
	}
	e.noteStartError("rerun", err)
	return nil, startAPIError(err)
}

func respondCreatedRun(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(body)
}

// immediatePrompts turns the same empty-queue build used by POST /api/queue
// into run prompts. Kept file folders are read before any new run folder is
// made, so a damaged selection leaves nothing behind.
func immediatePrompts(s *settings, candidates []queueCandidate, entries []queueEntry) ([]prompt, error) {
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
		if candidate.historyFiles {
			files, err := archivedFilesDir(s, entry.RerunOf.Run, entry.RerunOf.Step)
			if err != nil {
				return nil, invalidFiles(entry.File, entry.Source, err)
			}
			manifest, err := filesManifestAt(files, limitsOf(s))
			if err != nil {
				return nil, invalidFiles(entry.File, entry.Source, err)
			}
			if manifest == nil {
				return nil, invalidFiles(entry.File, entry.Source, &filesError{Why: "unreadable", Path: entry.RerunOf.Step})
			}
			parsed.Files, parsed.FilesDir = manifest, files
		}
		items = append(items, parsed)
	}
	return items, nil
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

func (e *engine) noteHistoryStartError(err error) {
	failed := &startError{Reason: "error", Err: err}
	var issue *scheduleError
	if errors.As(err, &issue) && issue.Code == "invalid_prompt" {
		failed.Reason = "invalid_prompt"
	}
	e.noteStartError("rerun", failed)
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
