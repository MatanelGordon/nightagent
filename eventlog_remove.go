package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
)

// Removal of old files by age and by total size, outside every lock of the
// engine.

// removal is what one round of removing old files needs, taken under mu.
type removal struct {
	limits  logLimits
	current string
}

// oldFile is a file that a round removes, and why.
type oldFile struct {
	entry   logEntry
	because string
}

// remove removes files older than keep_days by the time in their name, then
// the oldest until all together are at most total_mb. Never the file in use.
// It runs outside mu and writes one log.removed and one log.remove_failed.
func (l *eventLog) remove(p removal, now time.Time) {
	if !l.removing.TryLock() {
		return
	}
	defer l.removing.Unlock()
	entries, err := listLogFiles(p.limits.folder)
	if err != nil {
		return // a folder that is missing has nothing to remove
	}
	var removed, failed []oldFile
	var size int64
	var firstErr error
	for _, old := range chooseOld(entries, p, now) {
		err := os.Remove(old.entry.path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, old)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed = append(removed, old)
		size += old.entry.size
	}
	if len(removed) > 0 {
		l.note(logRemoved, fmt.Sprintf("Removed %d old log files", len(removed)), fields{"kind": "records", "files": len(removed), "bytes": size, "because": causes(removed)})
	}
	if len(failed) > 0 {
		paths := make([]string, 0, maxRemovedPaths)
		for _, old := range failed[:min(len(failed), maxRemovedPaths)] {
			paths = append(paths, old.entry.path)
		}
		l.note(logRemoveFailed, fmt.Sprintf("%d old log files could not be removed", len(failed)), fields{"kind": "records", "files": len(failed), "paths": paths, "err": firstErr})
	}
}

// chooseOld picks the files of a round of removal, oldest first.
func chooseOld(entries []logEntry, p removal, now time.Time) []oldFile {
	maxAge := time.Duration(p.limits.keepDays) * 24 * time.Hour
	var chosen []oldFile
	var kept []logEntry
	total := int64(0)
	for _, e := range entries {
		switch {
		case e.path == p.current:
			total += e.size
		case p.limits.keepDays > 0 && now.Sub(e.at) > maxAge:
			chosen = append(chosen, oldFile{e, "age"})
		case e.regular:
			total += e.size
			kept = append(kept, e)
		}
	}
	for _, e := range kept {
		if total <= p.limits.totalMax {
			break
		}
		chosen = append(chosen, oldFile{e, "size"})
		total -= e.size
	}
	return chosen
}

// causes are the reasons of a round: age, size, or both as "age, size".
func causes(removed []oldFile) string {
	var found []string
	for _, because := range []string{"age", "size"} {
		if slices.ContainsFunc(removed, func(old oldFile) bool { return old.because == because }) {
			found = append(found, because)
		}
	}
	return strings.Join(found, ", ")
}

// note writes a record of the log itself, outside mu.
func (l *eventLog) note(d *eventDef, message string, f fields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.record(l.make(d, where{}, message, f, 2))
}
