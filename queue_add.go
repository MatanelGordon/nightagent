package main

import (
	"context"
	"net/http"
	"slices"
	"time"
)

// Adding to the chain: copying prompts and their files into it from an upload,
// a source or History. The page and the MCP tools share it.

func (e *engine) buildQueueAdditions(q *queueState, input queuePostInput, candidates []queueCandidate) (queueBuild, error) {
	next := cloneQueue(q)
	if len(candidates) == 1 && input.HistorySteps == nil {
		after, err := queueResolve(next, input.After)
		if err == nil {
			err = e.checkStepLinks(input.AfterSteps, nil, addRequires(input, candidates[0]))
		}
		if err != nil {
			return queueBuild{}, err
		}
		entry := newQueueAPIEntry(next, candidates[0], queueLineFor(next, after, ""), after)
		entry.AfterSteps = slices.Clone(input.AfterSteps)
		entry.RequiresSuccess = addRequires(input, candidates[0])
		e.carryOn(next, &entry)
		next, err = queueWith(next, entry)
		if err != nil {
			return queueBuild{}, err
		}
		return queueBuild{next: next, entries: []queueEntry{entry}}, nil
	}

	ids, chains := map[string]string{}, map[string]string{}
	var build queueBuild
	for _, candidate := range candidates {
		var after []string
		for _, parent := range candidate.parents {
			if id := ids[parent]; id != "" {
				after = append(after, id)
			}
		}
		chain := queueLineFor(next, after, chains[candidate.chain])
		if chains[candidate.chain] == "" {
			chains[candidate.chain] = chain
		}
		entry := newQueueAPIEntry(next, candidate, chain, after)
		var err error
		next, err = queueWith(next, entry)
		if err != nil {
			return queueBuild{}, err
		}
		ids[candidate.rerun.Step] = entry.ID
		build.entries = append(build.entries, entry)
	}
	build.next = next
	return build, nil
}

func newQueueAPIEntry(q *queueState, candidate queueCandidate, chain string, after []string) queueEntry {
	return queueEntry{ID: newQueueEntryID(q), Name: candidate.name, Chain: chain, Title: promptTitle(candidate.raw), After: slices.Clone(after),
		Digest: digest(candidate.raw), Bytes: int64(len(candidate.raw)), Added: time.Now().UTC(), From: candidate.from, Source: candidate.source, File: candidate.file, RerunOf: candidate.rerun, Detached: candidate.detached, RequiresSuccess: candidate.requiresSuccess(), Project: candidate.project}
}

// checkQueueRun checks the same start the page showed, under the queue lock.
func (e *engine) checkQueueRun(required bool) error {
	if !required {
		return nil
	}
	nightly, _ := e.nightlyView(time.Now())
	if nightly.OK {
		return nil
	}
	message := "No weekday is chosen for the working hours. Choose a weekday and try again."
	if nightly.Code == "fault" {
		message = "NightAgent could not save its state. Restart it and check the Activity page."
	}
	return newScheduleError(http.StatusConflict, "no_run", message)
}

func (e *engine) queueAdd(w http.ResponseWriter, r *http.Request, _ string) (any, int, error) {
	var input queuePostInput
	if err := readScheduleBody(w, r, &input); err != nil {
		return nil, 0, err
	}
	tag, err := queueOptionalTag(r)
	if err != nil {
		return nil, 0, err
	}
	added, err := e.addToQueue(r.Context(), queueAddition{input: input, tag: tag})
	if err != nil {
		return nil, 0, err
	}
	warnings := e.projectWarnings(r.Context(), added.s, added.options...)
	queueSetTag(w, added.queue)
	status := http.StatusCreated
	if input.DryRun {
		status = http.StatusOK
	}
	answer := e.queueAddAnswer(added.s, added.queue, added.entries)
	if len(warnings) > 0 {
		answer["warnings"] = warnings
	}
	return answer, status, nil
}

// queueAddition is what is added to the queue, and under which conditions.
type queueAddition struct {
	input queuePostInput
	tag   string                   // the revision that the queue must have, or "" for any
	files string                   // the folder with the files of input.Content, or ""
	agree func([]queueEntry) error // a last look at the copies before they are committed; called under e.mu
}

// queueAdditionResult is the queue after an addition, or after a dry run as it would be.
type queueAdditionResult struct {
	s       *settings
	base    string // the revision that it was made from
	queue   *queueState
	entries []queueEntry // the new ones
	options []overrides  // of the new ones, each with its choice of a project
}

func (e *engine) addToQueue(ctx context.Context, add queueAddition) (queueAdditionResult, error) {
	input, tag := add.input, add.tag
	chosen, err := input.Project.asked()
	if err != nil {
		return queueAdditionResult{}, err
	}
	e.mu.Lock()
	err = e.checkQueueRun(input.RequireRun)
	e.mu.Unlock()
	if err != nil {
		return queueAdditionResult{}, err
	}
	ran, end := e.scheduleWaiting()
	defer end()
	candidates, err := e.prepareQueuePost(ctx, input)
	if err != nil {
		return queueAdditionResult{}, err
	}
	options := make([]overrides, len(candidates))
	for i := range candidates {
		candidates[i].uploadFiles = add.files
		if input.Project != nil {
			candidates[i].project = chosen
		}
		if candidates[i], err = candidates[i].withOptions(); err != nil {
			return queueAdditionResult{}, err
		}
		options[i] = candidates[i].options
	}
	e.mu.Lock()
	err = e.projectsListed(candidates...)
	usable := e.projectsUsable(options...)
	e.mu.Unlock()
	if err != nil {
		return queueAdditionResult{}, err
	}
	queueSourceRead()
	for {
		e.mu.Lock()
		if e.queueFault != nil {
			fault := e.queueFault
			e.mu.Unlock()
			return queueAdditionResult{}, queueUnavailableError(fault)
		}
		if err = queueCheckTag(e.queue, tag); err != nil {
			e.mu.Unlock()
			return queueAdditionResult{}, err
		}
		revision, s := e.queue.Revision, e.s
		build, buildErr := e.buildQueueAdditions(e.queue, input, candidates)
		e.detachUnknownSources(build)
		e.mu.Unlock()
		if buildErr != nil {
			return queueAdditionResult{}, buildErr
		}
		staged, stageErr := stageQueueCandidates(ctx, s, candidates, &build, input.DryRun)
		if stageErr != nil {
			return queueAdditionResult{}, stageErr
		}
		e.mu.Lock()
		if err = e.checkQueueRun(input.RequireRun); err == nil {
			err = e.projectsGone(usable)
		}
		if err != nil || input.DryRun {
			e.mu.Unlock()
			removeQueueAPIStages(s, staged)
			if err != nil {
				return queueAdditionResult{}, err
			}
			return queueAdditionResult{s: s, base: revision, queue: build.next, entries: build.entries, options: options}, nil
		}
		if e.queueFault != nil {
			fault := e.queueFault
			e.mu.Unlock()
			removeQueueAPIStages(s, staged)
			return queueAdditionResult{}, queueUnavailableError(fault)
		}
		if e.queue.Revision != revision {
			current := e.queue.Revision
			e.mu.Unlock()
			removeQueueAPIStages(s, staged)
			if tag != "" {
				return queueAdditionResult{}, queueCheckTag(&queueState{Revision: current}, tag)
			}
			continue
		}
		err = e.queueCandidatesKept(s, candidates, build.entries, ran)
		if err == nil && add.agree != nil {
			err = add.agree(build.entries)
		}
		if err != nil {
			e.mu.Unlock()
			removeQueueAPIStages(s, staged)
			return queueAdditionResult{}, err
		}
		e.detachUnknownSources(build)
		err = e.queueCommit(build.next, staged)
		q := cloneQueue(e.queue)
		e.mu.Unlock()
		removeQueueAPIStages(s, staged)
		if err != nil {
			return queueAdditionResult{}, err
		}
		return queueAdditionResult{s: s, base: revision, queue: q, entries: build.entries, options: options}, nil
	}
}

func (e *engine) queueAddAnswer(s *settings, q *queueState, entries []queueEntry) map[string]any {
	answer := map[string]any{"queue": e.queueView(s, q)}
	views := make([]queueEntryView, 0, len(entries))
	for _, entry := range entries {
		view, _ := e.queueEntryViewOf(s, q, entry.ID)
		views = append(views, view)
	}
	if len(views) == 1 {
		answer["entry"] = views[0]
	} else {
		answer["entries"] = views
	}
	return answer
}
