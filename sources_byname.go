package main

import (
	"context"
	"regexp"
)

// What a start takes from a source by the names of its files, as far as a
// listing tells before a run. The start itself (collectSource) and
// everything that shows it beforehand decide here.

// byNameSources says whether a start collects prompts from any source.
func (e *engine) byNameSources() bool {
	for _, src := range e.currentSources().list {
		if config := src.Config(); config.Enabled && config.ScheduleByName {
			return true
		}
	}
	return false
}

// unheldEntries leaves out the held files of a listing, and the files of their
// chains, which wait with them.
func unheldEntries(s *settings, entries []sourceEntry) []sourceEntry {
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	heldChains := map[string]bool{}
	for _, entry := range entries {
		if parsed := parsePrompt(pattern, entry.Name, nil); entry.Held && !parsed.Ignored {
			heldChains[parsed.Chain] = true
		}
	}
	available := make([]sourceEntry, 0, len(entries))
	for _, entry := range entries {
		if !entry.Held && !heldChains[parsePrompt(pattern, entry.Name, nil).Chain] {
			available = append(available, entry)
		}
	}
	return available
}

// sourceStepName is the name in a run of a file of a source, and whether it is
// short enough for one.
func sourceStepName(sourceID, file string) (string, bool) {
	if sourceID != "" {
		file = sourceID + "." + file
	}
	return file, len(file) <= 200
}

// startsByName are the files of a listing that a start takes by their names. A
// name that cannot be a step, such as the second of one step number, makes the
// start skip the whole source. What only the text of a file tells is not known
// here: an invalid prompt, or a copy in the queue that runs instead.
func startsByName(s *settings, config sourceConfig, entries []sourceEntry) map[string]bool {
	if !config.ScheduleByName || len(entries) > maxSourcePrompts {
		return nil
	}
	unread := func(entry sourceEntry) ([]byte, error) {
		if entry.Size == 0 {
			return nil, nil
		}
		return []byte("not read"), nil
	}
	items, err := checkPrompts(s, unheldEntries(s, entries), unread, folderFiles{})
	if err != nil {
		return nil
	}
	taken := map[string]bool{}
	for _, item := range items {
		if item.Ignored {
			continue
		}
		if _, fits := sourceStepName(canonicalWaitingSource(config.ID), item.Name); !fits || item.Issue != "" {
			return nil
		}
		taken[item.Name] = true
	}
	return taken
}

// leftByRun says whether a file is an original that an earlier run left in its
// source. A start takes it away and does not run it, so no list may offer it as a
// prompt that runs. The entry needs the digest and the time of the file as read.
func (h sourceHolds) leftByRun(source string, entry sourceEntry) bool {
	hold, held := h.of(source, entry)
	return held && hold.left
}

// byNameCounts bounds the whole poll, even for the built-in Inbox. Both
// counts use one listing, without settling swaps or contacting remote sources.
func byNameCounts(ctx context.Context, s *settings, q *queueState, holds sourceHolds, src source) (int, int) {
	folder, ok := src.(*folderSource)
	if !ok {
		return 0, 0
	}
	ctx, cancel := sourceTimeout(ctx, folder.config.Timeout)
	defer cancel()
	waiting, runs := 0, 0
	err := folderWork.answer(ctx, "by name "+folder.inbox, func() error {
		list, err := readFolder(folder.inbox)
		if err != nil {
			return err
		}
		waiting = countWaitingPrompts(list)
		if !folder.config.Enabled || !folder.config.ScheduleByName {
			return nil
		}
		entries, err := folder.listed(ctx, list)
		if err != nil {
			return err
		}
		runs, err = folder.byNameRuns(ctx, s, q, holds, entries)
		return err
	})
	if err != nil {
		return 0, 0 // The operation may still be running.
	}
	return waiting, runs
}

// One invalid prompt stops collection from the whole source, even when
// the queue is empty. Read only the files a start would take.
func (f *folderSource) byNameRuns(ctx context.Context, s *settings, q *queueState, holds sourceHolds, entries []sourceEntry) (int, error) {
	runs := startsByName(s, f.config, entries)
	sourceID := canonicalWaitingSource(f.config.ID)
	for _, file := range entries {
		if !runs[file.Name] {
			continue
		}
		raw, current, err := f.read(ctx, file)
		if err != nil {
			return 0, err
		}
		if !validSourcePrompt(s, f.config, file.Name, raw) {
			return 0, nil
		}
		if q.holds(sourceID, file.Name, current.Digest) || holds.leftByRun(sourceID, current) {
			delete(runs, file.Name)
		}
	}
	return len(runs), nil
}
