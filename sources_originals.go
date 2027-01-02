package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The copy of a prompt runs from the chain whatever becomes of its source. The
// start normally takes the original away as well. When it cannot, because the
// source is skipped or the claim fails, the original stays there, and once the copy
// has left the chain nothing else would know that its text ran. So the step says
// it, in the save that makes the run (step.OriginalLeft). The next starts treat such
// a file as the original of a copy that is still in the chain: they remove it and
// do not run it. The mark ends when the original is gone, or when it is a new prompt
// because its text, its time or its files are not those of the run any more.

// errOriginalChanged is a start that took nothing but originals of earlier runs, and
// found another text or other files. The source itself is well.
var errOriginalChanged = errors.New("it or its files changed after a run had its text, so it is a new prompt now")

type sourceHold struct {
	source, file, digest string
}

type sourceHoldState struct {
	remove bool // the file goes away; without it, it only does not run now
	files  *filesManifest
	left   bool      // no copy is in the queue: a run had it, and left this file
	ran    time.Time // the start of that run
	run    string    // its ID
}

// sourceHolds are the prompts of the sources that do not run by their names.
type sourceHolds struct {
	queue map[sourceHold]sourceHoldState // their copy is in the queue
	left  map[sourceHold]sourceHoldState // their copy ran, and a run left them in the source
}

func (e *engine) sourceHolds() sourceHolds {
	return sourceHolds{queue: sourceQueueHolds(e.queue), left: leftOriginals(e.runs, e.originalPlaces())}
}

// originalPlace names the folder of a source in the marks of its originals, or is
// empty for a source that keeps its files: what stays there is no original that was
// left, and it runs at every start. The ID of a source is not enough, because the
// source can show another folder later, where an equal file is a prompt of its own.
// The account of an SFTP source is part of it, because each can have its own root.
// It has no other part that can change while the folder stays the same, and no secret.
func originalPlace(config sourceConfig, s *settings) string {
	if !sourceClaims(config, s) {
		return ""
	}
	parts := []string{config.Kind}
	inbox, isFolder := folderInbox(config, s)
	switch {
	case isFolder:
		parts = append(parts, inbox)
	case config.Kind == "sftp":
		port := "22"
		if value := config.Fields["port"]; value != nil {
			port = fmt.Sprint(value)
		}
		parts = append(parts, strings.ToLower(fieldText(config.Fields["host"])), port, fieldText(config.Fields["user"]), fieldText(config.Fields["path"]))
	case config.Kind == "s3":
		for _, key := range []string{"endpoint", "bucket", "prefix", "inbox"} {
			parts = append(parts, fieldText(config.Fields[key]))
		}
	}
	return digest(fmt.Appendf(nil, "%q", parts))
}

// originalPlaces are the places of the sources whose prompts run by their names now.
// Of another one no start takes an original, so there its marks wait.
func (e *engine) originalPlaces() map[string]string {
	places := map[string]string{}
	for id, src := range e.currentSources().byID {
		if src.Config().ScheduleByName {
			places[canonicalWaitingSource(id)] = originalPlace(src.Config(), e.s)
		}
	}
	return places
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
// with the same text of a prompt, the later one counts. Only the place of the source
// decides whether a mark counts now, also for a source that was removed and added.
func leftOriginals(runs []*run, places map[string]string) map[sourceHold]sourceHoldState {
	left := map[sourceHold]sourceHoldState{}
	for _, r := range runs {
		for _, p := range r.Steps {
			source := canonicalWaitingSource(p.Source)
			if p.OriginalLeft == "" || p.OriginalLeft != places[source] || p.SourceDigest == "" {
				continue
			}
			key := sourceHold{source: source, file: p.sourceFile(), digest: p.SourceDigest}
			if r.Started.After(left[key].ran) {
				left[key] = sourceHoldState{files: p.Files, left: true, ran: r.Started, run: r.ID}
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
		items[i].OriginalLeft = ""
		if queued && removesOriginal(entry) && !entry.Detached {
			items[i].OriginalLeft = e.leavesOriginal(entry, collected)
		}
	}
}

// leavesOriginal is the place where the original of this entry stays, or empty when
// the start took it or it was not there. When the source changed during the
// collection, that is the place where the start looked. A source that is switched
// off or not scheduled by name counts too: it can be switched on again, and then
// the original would run.
func (e *engine) leavesOriginal(entry queueEntry, collected *collectedStart) string {
	id := entry.Source
	if id == "" {
		id = defaultSourceID
	}
	src, ok := e.currentSources().byID[id]
	if !ok {
		return ""
	}
	place := originalPlace(src.Config(), e.s)
	file := entry.File
	if file == "" {
		file = entry.Name
	}
	at := slices.IndexFunc(collected.items, func(item *sourceCollection) bool {
		return item != nil && item.source.Config().ID == src.Config().ID
	})
	if at < 0 {
		return place
	}
	item := collected.items[at]
	if item.listed != nil && !item.listed[file] {
		return "" // It was not there.
	}
	if item.dropped {
		return item.place
	}
	if item.reason == "" && slices.ContainsFunc(item.taken, func(taken sourceEntry) bool {
		// The claim has one that could not be read, and the next Begin compares it.
		return taken.Name == file && (taken.Digest == "" || taken.Digest == entry.Digest)
	}) {
		return ""
	}
	return place
}

// clearSeenOriginals ends the marks whose original the collection saw to be gone.
// Many programs keep the time of a file that they upload, so without this the same
// prompt would not run when it is uploaded again.
func (e *engine) clearSeenOriginals(collected *collectedStart) {
	e.clearOriginals(collected, func(item *sourceCollection, p *step, started time.Time) bool {
		if item.dropped || item.listed == nil {
			return false
		}
		if !item.listed[p.sourceFile()] || slices.Contains(item.ended, p.sourceFile()) {
			return true
		}
		// One that was not read, or that has no usable time, says nothing.
		entry := item.read[p.sourceFile()]
		return entry.Digest != "" && (entry.Digest != p.SourceDigest || entry.Changed.Unix() > 0 && !wasThereBefore(entry.Changed, started))
	})
}

// clearRemovedOriginals ends the marks whose original went away with a saved run, or
// is a new prompt. left is what finishStart reported.
func (e *engine) clearRemovedOriginals(collected *collectedStart, left map[string][]sourceLeft) {
	e.clearOriginals(collected, func(item *sourceCollection, p *step, _ time.Time) bool {
		reports := left[item.source.Config().ID]
		return !item.dropped && item.reason == "" &&
			(slices.Contains(item.removed(reports), p.sourceFile()) || slices.Contains(item.endedOriginals(reports), p.sourceFile()))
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
		var places []string
		for _, p := range r.Steps {
			item := items[canonicalWaitingSource(p.Source)]
			// A mark of another place says nothing about the folder that was looked at.
			if p.OriginalLeft != "" && item != nil && p.OriginalLeft == item.place && gone(item, p, r.Started) {
				cleared, places = append(cleared, p), append(places, p.OriginalLeft)
				p.OriginalLeft = ""
			}
		}
		if len(cleared) == 0 {
			continue
		}
		if err := e.writeRunState(r); err != nil {
			for i, p := range cleared {
				p.OriginalLeft = places[i]
			}
		}
	}
}

// removed are the taken prompts that the end of the lease does not name, so they
// are gone. A report without a name can mean any of them, and one of a file that was
// set aside is about the claim of an earlier start.
func (item *sourceCollection) removed(left []sourceLeft) []string {
	named := map[string]bool{}
	for _, kept := range left {
		if kept.Why != "set_aside" {
			named[kept.Name] = true
		}
	}
	var gone []string
	for _, entry := range item.taken {
		if !named[""] && !named[entry.Name] && !named[item.reportName(entry.Name)] {
			gone = append(gone, entry.Name)
		}
	}
	return gone
}

// endedOriginals are the taken prompts that were given up, because their text or
// their files are not those that were taken. Their files are of no run, so the
// prompt is a new one.
func (item *sourceCollection) endedOriginals(left []sourceLeft) []string {
	var ended []string
	for _, kept := range left {
		if entry, ok := item.takenAs(kept.Name); ok && kept.Why == "changed" {
			ended = append(ended, entry.Name)
		}
	}
	return ended
}

// takenAs is the taken prompt that a report names, which may hide a part of its name.
func (item *sourceCollection) takenAs(name string) (sourceEntry, bool) {
	at := slices.IndexFunc(item.taken, func(entry sourceEntry) bool {
		return name == entry.Name || name == item.reportName(entry.Name)
	})
	if at < 0 {
		return sourceEntry{}, false
	}
	return item.taken[at], true
}

// noteRemoved writes which originals of earlier runs went away, each with the run
// that had its text. Nothing else shows it, and a wrong match would be unseen.
func (item *sourceCollection) noteRemoved(left []sourceLeft) {
	removed := item.removed(left)
	for _, entry := range item.taken {
		if !entry.Left || !slices.Contains(removed, entry.Name) {
			continue
		}
		name, id := item.reportName(entry.Name), item.source.Config().ID
		data := fields{"file": name}
		if id != defaultSourceID {
			data["source"] = id
		}
		events.emit(promptDeleted, where{Run: item.queued[entry.Name].run}, fmt.Sprintf("%s was removed from its source, because this run had its text already", name), data)
	}
}

// noteRemovedOriginals is noteRemoved for the sources that a saved run ended. left is
// what finishStart reported.
func noteRemovedOriginals(collected *collectedStart, left map[string][]sourceLeft) {
	for _, item := range collected.items {
		if item != nil && !item.dropped && item.reason == "" {
			item.noteRemoved(left[item.source.Config().ID])
		}
	}
}

// takesOnlyLeft says whether all that a start takes are originals whose copy ran in
// an earlier run.
func (item *sourceCollection) takesOnlyLeft() bool {
	return len(item.prompts) == 0 && len(item.taken) > 0 && !slices.ContainsFunc(item.taken, func(entry sourceEntry) bool {
		return !entry.Left
	})
}

// finishEmpty ends the lease of a start that runs nothing of this source. The
// originals that earlier runs left go away now: a saved run has their text, and no
// run may be made that they could end with. A claim that Begin had to keep, or a
// prompt that is still written or that the server refused to read, may be the reason
// that nothing runs: then the start found something, so it is an error that names it,
// and the chain tries again soon. A refusal is named first, because only it is a
// failure of the source (sourceUseCounts). An original that could not be removed is
// reported with the run that left it. The removal has no more time than the collection
// waits for it: one that ends later is seen by nobody, and its mark would stay.
func (item *sourceCollection) finishEmpty(stop <-chan struct{}) {
	waiting, taken := item.left, len(item.taken) > 0
	left := finishSourceWithin(item, taken, false, finishLeast, stop)
	item.finished = true
	for _, name := range item.removed(left) {
		delete(item.listed, name)
	}
	item.noteRemoved(left)
	item.ended = item.endedOriginals(left)
	item.chains = nil
	var refused, others []sourceLeft
	for _, kept := range left {
		entry, own := item.takenAs(kept.Name)
		if own && slices.Contains([]string{"not_removed", "unreadable", "unreachable", "claim_kept"}, kept.Why) {
			noteSourceLeft(item.queued[entry.Name].run, map[string][]sourceLeft{item.source.Config().ID: {kept}})
			continue
		}
		others = append(others, kept)
	}
	left = others
	for _, kept := range left {
		entry, own := item.takenAs(kept.Name)
		if kept.Why == "claim_kept" {
			item.skip("unavailable", "", fmt.Errorf("%s: %w: %w", kept.Name, errSourceClaimKept, kept.Err))
			item.left = left
			return
		}
		if kept.Why == "being_written" && taken {
			waiting = append(waiting, kept)
		}
		if kept.Why == "read_refused" && taken {
			refused = append(refused, kept)
		}
		if own && kept.Why == "changed" { // The next start runs it, so the chain tries again soon.
			waiting = append(waiting, sourceLeft{Name: kept.Name, Why: kept.Why, Err: fmt.Errorf("%s: %w: %w", item.reportName(entry.Name), errOriginalChanged, kept.Err)})
		}
	}
	item.taken = nil
	waiting = append(refused, waiting...)
	if len(waiting) > 0 {
		item.left = waiting
		item.skip("unavailable", "", item.leftProblem())
	}
	item.left = left
}
