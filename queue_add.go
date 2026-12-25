package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"time"
)

// Adding to the queue: copying prompts and their files into it from an upload,
// a source or History. The page and the MCP tools share it.

func (e *engine) buildQueueAdditions(q *queueState, input queuePostInput, candidates []queueCandidate) (queueBuild, error) {
	next := cloneQueue(q)
	if len(candidates) == 1 && input.HistorySteps == nil {
		after, err := queueResolve(next, input.After)
		if err != nil {
			return queueBuild{}, err
		}
		chain := queueNewChain(next)
		if !input.NewChain {
			parents := map[string]bool{}
			for _, id := range after {
				parents[id] = true
			}
			for _, entry := range next.Entries {
				if parents[entry.ID] {
					chain = entry.Chain
					break
				}
			}
		}
		entry := newQueueAPIEntry(next, candidates[0], chain, after)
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
		chain := queueHistoryChain(next, after, chains[candidate.chain])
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
		Digest: digest(candidate.raw), Bytes: int64(len(candidate.raw)), Added: time.Now().UTC(), From: candidate.from, Source: candidate.source, File: candidate.file, RerunOf: candidate.rerun, Detached: candidate.detached}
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
	queueSetTag(w, added.queue)
	status := http.StatusCreated
	if input.DryRun {
		status = http.StatusOK
	}
	return queueAddAnswer(added.s, added.queue, added.entries), status, nil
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
}

func (e *engine) addToQueue(ctx context.Context, add queueAddition) (queueAdditionResult, error) {
	input, tag := add.input, add.tag
	ran, end := e.scheduleWaiting()
	defer end()
	candidates, err := e.prepareQueuePost(ctx, input)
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
		staged := map[string]string{}
		for i, entry := range build.entries {
			candidate := candidates[i]
			if candidate.files != nil {
				var manifest *filesManifest
				staged[entry.ID], manifest, err = queueStageSource(ctx, s, candidate, input.DryRun)
				if err != nil {
					removeQueueAPIStages(s, staged)
					var issue *filesError
					if errors.As(err, &issue) {
						return queueAdditionResult{}, invalidFiles(entry.File, entry.Source, err)
					}
					return queueAdditionResult{}, queueSourceError(waitingSourceError(ctx, err))
				}
				if input.DryRun {
					delete(staged, entry.ID)
				}
				build.entries[i].Files = manifest
				for j := range build.next.Entries {
					if build.next.Entries[j].ID == entry.ID {
						build.next.Entries[j].Files = manifest
					}
				}
				continue
			}
			var path string
			switch {
			case entry.From == "source":
				path = filepath.Join(s.folder("inbox"), filesFolder(entry.File))
			case entry.From == "upload":
				path = add.files
			case candidate.historyFiles:
				path, err = archivedFilesDir(s, entry.RerunOf.Run, entry.RerunOf.Step)
			}
			var manifest *filesManifest
			if err == nil && input.DryRun {
				if path != "" {
					manifest, err = filesManifestAt(path, limitsOf(s))
				}
			} else if err == nil {
				staged[entry.ID], manifest, err = queueStageFiles(s, candidate.raw, path, limitsOf(s))
			}
			if err == nil && candidate.historyFiles && manifest == nil {
				err = &filesError{Why: "unreadable", Path: entry.RerunOf.Step}
			}
			if err != nil {
				removeQueueAPIStages(s, staged)
				return queueAdditionResult{}, invalidFiles(entry.File, entry.Source, err)
			}
			build.entries[i].Files = manifest
			for j := range build.next.Entries {
				if build.next.Entries[j].ID == entry.ID {
					build.next.Entries[j].Files = manifest
				}
			}
		}
		queueFilesStaged()
		if input.DryRun {
			removeQueueAPIStages(s, staged)
			return queueAdditionResult{s: s, base: revision, queue: build.next, entries: build.entries}, nil
		}
		e.mu.Lock()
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
		err = waitingSourcesKept(s.folder("inbox"), candidates, build.entries, limitsOf(s))
		for i := 0; err == nil && i < len(candidates); i++ {
			err = e.queueSourceKept(candidates[i].files)
			if err == nil && candidates[i].from == "source" && ran(candidates[i].source, candidates[i].file, digest(candidates[i].raw)) {
				err = errJustRan
			}
		}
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
		return queueAdditionResult{s: s, base: revision, queue: q, entries: build.entries}, nil
	}
}

func queueAddAnswer(s *settings, q *queueState, entries []queueEntry) map[string]any {
	answer := map[string]any{"queue": queueView(s, q)}
	views := make([]queueEntryView, 0, len(entries))
	for _, entry := range entries {
		view, _ := queueEntryViewOf(s, q, entry.ID)
		views = append(views, view)
	}
	if len(views) == 1 {
		answer["entry"] = views[0]
	} else {
		answer["entries"] = views
	}
	return answer
}
