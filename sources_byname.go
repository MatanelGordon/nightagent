package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// What a start takes from a source by the names of its files, as far as a
// listing tells without reading any file. The start itself (collectSource) and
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
	unread := func(sourceEntry) ([]byte, error) { return []byte("not read"), nil }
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

// byNameRuns counts the files that the next start takes from the folder of src
// by their names. It is for the polls: it reads names only, and the size of a
// file that is also in the queue, to tell whether the queued copy runs instead.
func byNameRuns(s *settings, q *queueState, src source) int {
	folder, ok := src.(*folderSource)
	if !ok || !folder.config.Enabled || !folder.config.ScheduleByName {
		return 0
	}
	sourceID, count := canonicalWaitingSource(folder.config.ID), 0
	for name := range startsByName(s, folder.config, folder.names()) {
		queued := slices.ContainsFunc(q.Entries, func(entry queueEntry) bool {
			if entry.Source != sourceID || entry.File != name {
				return false
			}
			info, err := os.Lstat(filepath.Join(folder.inbox, name))
			return err == nil && info.Size() == entry.Bytes
		})
		if !queued {
			count++
		}
	}
	return count
}
