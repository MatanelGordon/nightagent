package main

import (
	"fmt"
	"slices"
	"time"
)

// The copy of a prompt runs from the chain whatever becomes of its source. The
// start normally takes the original away as well. When it cannot, because the
// source is skipped or the claim fails, the original stays there, and once the copy
// has left the chain nothing else would know that its text ran. So the step says
// it, in the save that makes the run (step.OriginalLeft). The next starts treat such
// a file as the original of a copy that is still in the chain: they remove it and
// do not run it. The mark ends when the original is gone.

type sourceHold struct {
	source, file, digest string
}

type sourceHoldState struct {
	remove bool // the file goes away; without it, it only does not run now
	files  *filesManifest
	left   bool      // no copy is in the queue: a run had it, and left this file
	ran    time.Time // the start of that run
}

// sourceHolds are the prompts of the sources that do not run by their names.
type sourceHolds struct {
	queue map[sourceHold]sourceHoldState // their copy is in the queue
	left  map[sourceHold]sourceHoldState // their copy ran, and a run left them in the source
}

func (e *engine) sourceHolds() sourceHolds {
	return sourceHolds{queue: sourceQueueHolds(e.queue), left: leftOriginals(e.runs)}
}

// removesOriginal says whether the original of a prompt of the chain goes away
// when its copy runs.
func removesOriginal(entry queueEntry) bool {
	return entry.From == "source" || entry.From == "import" || entry.From == "upgrade"
}

func sourceQueueHolds(queue *queueState) map[sourceHold]sourceHoldState {
	holds := map[sourceHold]sourceHoldState{}
	if queue == nil {
		return holds
	}
	for _, entry := range queue.Entries {
		key := sourceHold{source: entry.Source, file: entry.File, digest: entry.Digest}
		state := holds[key]
		state.remove = state.remove || removesOriginal(entry)
		if entry.Files != nil {
			copy := *entry.Files
			state.files = &copy
		}
		holds[key] = state
	}
	return holds
}

// leftOriginals are the originals that the runs left in their sources. Of two runs
// with the same text of a prompt, the later one counts.
func leftOriginals(runs []*run) map[sourceHold]sourceHoldState {
	left := map[sourceHold]sourceHoldState{}
	for _, r := range runs {
		for _, p := range r.Steps {
			if !p.OriginalLeft || p.Detached || p.SourceDigest == "" {
				continue
			}
			key := sourceHold{source: canonicalWaitingSource(p.Source), file: p.sourceFile(), digest: p.SourceDigest}
			if r.Started.After(left[key].ran) {
				left[key] = sourceHoldState{files: p.Files, left: true, ran: r.Started}
			}
		}
	}
	return left
}

// wasThereBefore says whether a file with this time was in its source before a run
// started. One with a later time is a new upload, and one without a usable time can
// be one. SFTP gives whole seconds, so it must be a second older.
func wasThereBefore(changed, started time.Time) bool {
	return changed.Unix() > 0 && !changed.After(started.Add(-time.Second))
}

// of is the hold on a prompt of a source. One without a digest could not be read:
// then a copy in the queue of any text of it counts, as long as it removes its
// original. The next Begin compares the text before it deletes anything. What a run
// left says nothing about such a file, because no copy of it runs now.
//
// An original that a run left goes away even when a copy is in the queue that does
// not remove it: that is a step which went back to the chain. A young one is held
// without being removed, because an upload can still have it open.
func (h sourceHolds) of(source string, entry sourceEntry) (sourceHoldState, bool) {
	if entry.Digest == "" {
		for key, hold := range h.queue {
			if key.source == source && key.file == entry.Name && hold.remove {
				return hold, true
			}
		}
		return sourceHoldState{}, false
	}
	key := sourceHold{source: source, file: entry.Name, digest: entry.Digest}
	queued, held := h.queue[key]
	if held && queued.remove {
		return queued, true
	}
	if left, ok := h.left[key]; ok && wasThereBefore(entry.Changed, left.ran) {
		left.remove = sftpRested(entry.Changed, time.Now(), 0)
		return left, true
	}
	return queued, held
}

// markOriginals marks the prompts of the chain whose original this start leaves in
// a source that gives its prompts away. The caller saves the marks with the run.
func (e *engine) markOriginals(items []prompt, collected *collectedStart) {
	entries := map[string]queueEntry{}
	for _, entry := range e.queue.Entries {
		entries[entry.ID] = entry
	}
	for i := range items {
		entry, queued := entries[items[i].Entry]
		items[i].OriginalLeft = queued && removesOriginal(entry) && !entry.Detached && e.leavesOriginal(entry, collected)
	}
}

// leavesOriginal says whether the original of this entry stays in its source. One
// that is switched off counts too (so not sourceNamed): it can be switched on again,
// and then the original would run.
func (e *engine) leavesOriginal(entry queueEntry, collected *collectedStart) bool {
	id := entry.Source
	if id == "" {
		id = defaultSourceID
	}
	src, ok := e.currentSources().byID[id]
	if !ok || !src.Config().ScheduleByName || !sourceClaims(src.Config(), e.s) {
		return false
	}
	file := entry.File
	if file == "" {
		file = entry.Name
	}
	at := slices.IndexFunc(collected.items, func(item *sourceCollection) bool {
		return item != nil && item.source.Config().ID == src.Config().ID
	})
	if at < 0 || collected.items[at].dropped {
		return true
	}
	item := collected.items[at]
	if item.listed != nil && !item.listed[file] {
		return false // It was not there.
	}
	return item.reason != "" || !slices.ContainsFunc(item.taken, func(taken sourceEntry) bool {
		// The claim has one that could not be read, and the next Begin compares it.
		return taken.Name == file && (taken.Digest == "" || taken.Digest == entry.Digest)
	})
}

// clearSeenOriginals ends the marks whose original the collection saw to be gone.
// Many programs keep the time of a file that they upload, so without this the same
// prompt would not run when it is uploaded again.
func (e *engine) clearSeenOriginals(collected *collectedStart) {
	e.clearOriginals(collected, func(item *sourceCollection, p *step, started time.Time) bool {
		if item.dropped || item.listed == nil {
			return false
		}
		if !item.listed[p.sourceFile()] {
			return true
		}
		// One that was not read, or that has no usable time, says nothing.
		entry := item.read[p.sourceFile()]
		return entry.Digest != "" && (entry.Digest != p.SourceDigest || entry.Changed.Unix() > 0 && !wasThereBefore(entry.Changed, started))
	})
}

// clearRemovedOriginals ends the marks whose original went away with a saved run.
// left is what finishStart reported.
func (e *engine) clearRemovedOriginals(collected *collectedStart, left map[string][]sourceLeft) {
	e.clearOriginals(collected, func(item *sourceCollection, p *step, _ time.Time) bool {
		return !item.dropped && item.reason == "" && slices.Contains(item.removed(left[item.source.Config().ID]), p.sourceFile())
	})
}

// clearOriginals ends the marks that gone names. One that cannot be saved stays,
// and the next start tries again. That is no failure of this start: the mark only
// says what was true when it was made.
func (e *engine) clearOriginals(collected *collectedStart, gone func(*sourceCollection, *step, time.Time) bool) {
	items := map[string]*sourceCollection{}
	for _, item := range collected.items {
		if item != nil {
			items[canonicalWaitingSource(item.source.Config().ID)] = item
		}
	}
	for _, r := range e.runs {
		var cleared []*step
		for _, p := range r.Steps {
			if item := items[canonicalWaitingSource(p.Source)]; p.OriginalLeft && item != nil && gone(item, p, r.Started) {
				p.OriginalLeft = false
				cleared = append(cleared, p)
			}
		}
		if len(cleared) == 0 {
			continue
		}
		if err := e.writeRunState(r); err != nil {
			for _, p := range cleared {
				p.OriginalLeft = true
			}
		}
	}
}

// removed are the taken prompts that the end of the lease does not name, so they
// are gone. A report without a name can mean any of them.
func (item *sourceCollection) removed(left []sourceLeft) []string {
	named := map[string]bool{}
	for _, kept := range left {
		named[kept.Name] = true
	}
	var gone []string
	for _, entry := range item.taken {
		if !named[""] && !named[entry.Name] && !named[item.reportName(entry.Name)] {
			gone = append(gone, entry.Name)
		}
	}
	return gone
}

// takesOnlyLeft says whether all that a start takes are originals whose copy ran in
// an earlier run.
func (item *sourceCollection) takesOnlyLeft() bool {
	return len(item.prompts) == 0 && len(item.taken) > 0 && !slices.ContainsFunc(item.taken, func(entry sourceEntry) bool {
		return !item.queued[entry.Name].left
	})
}

// finishEmpty ends the lease of a start that runs nothing of this source. The
// originals that earlier runs left go away now: a saved run has their text, and no
// run may be made that they could end with. A claim that Begin had to keep, or a
// prompt that is still written or that the server refused to read, may be the reason
// that nothing runs: then the start found something, so it is an error that names it,
// and the chain tries again soon. A refusal is named first, because only it is a
// failure of the source (sourceUseCounts).
func (item *sourceCollection) finishEmpty(stop <-chan struct{}) {
	waiting, taken := item.left, item.taken
	left := finishSource(item, len(taken) > 0, false, stop)
	item.finished = true
	for _, name := range item.removed(left) {
		delete(item.listed, name)
	}
	item.taken, item.chains = nil, nil
	var refused []sourceLeft
	for _, kept := range left {
		own := slices.ContainsFunc(taken, func(entry sourceEntry) bool {
			return kept.Name == entry.Name || kept.Name == item.reportName(entry.Name)
		})
		if kept.Why == "claim_kept" && !own {
			item.skip("unavailable", "", fmt.Errorf("%s: %w: %w", kept.Name, errSourceClaimKept, kept.Err))
			item.left = left
			return
		}
		if kept.Why == "being_written" && len(taken) > 0 {
			waiting = append(waiting, kept)
		}
		if kept.Why == "read_refused" && len(taken) > 0 {
			refused = append(refused, kept)
		}
	}
	waiting = append(refused, waiting...)
	if len(waiting) > 0 {
		item.left = waiting
		item.skip("unavailable", "", item.leftProblem())
	}
	item.left = left
}
