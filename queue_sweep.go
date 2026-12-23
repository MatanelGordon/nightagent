package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// queueStagingBegin marks a queue change that stages prompts outside the lock,
// until the function it returns is called. The hourly sweep leaves staging
// folders alone meanwhile, because an import of many large prompts can stage
// for longer than an hour.
func (e *engine) queueStagingBegin() func() {
	e.mu.Lock()
	e.queueStaging++
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		e.queueStaging--
		e.mu.Unlock()
	}
}

// queueSweep removes, once an hour, what queue changes left behind. It decides
// under the lock from the queue as it is, since a change can commit while the
// sweep looks, and removes outside it. A faulted queue keeps everything for the
// restart: it may not be the queue on disk.
func (e *engine) queueSweep() {
	e.mu.Lock()
	var doomed []string
	if e.queueFault == nil {
		staleBefore := time.Time{}
		if e.queueStaging == 0 {
			staleBefore = time.Now().Add(-time.Hour)
		}
		for _, path := range queueLeftovers(e.s, e.queue, false, staleBefore) {
			// An entry's folder moves out of the way first, so that no change can
			// take its name before it is gone.
			if name := filepath.Base(path); queueIDPattern.MatchString(name) {
				aside, err := queueTemporary(e.s, ".removing-"+name+"-*")
				if err != nil || os.Rename(path, aside) != nil {
					continue
				}
				path = aside
			}
			doomed = append(doomed, path)
		}
	}
	dir := queueDir(e.s)
	e.mu.Unlock()
	for _, path := range doomed {
		_ = os.RemoveAll(path)
	}
	if len(doomed) > 0 {
		_ = syncFolder(dir)
	}
}

// queueSweepNow removes, at the start, every folder that the loaded queue does
// not need, after its copies have been recovered.
func queueSweepNow(s *settings, q *queueState) {
	for _, path := range queueLeftovers(s, q, true, time.Time{}) {
		_ = os.RemoveAll(path)
	}
	_ = syncFolder(queueDir(s))
}

// queueLeftovers lists the folders in the queue folder that q does not need:
// the folders of entries it does not hold, the earlier copies of such entries,
// and staging folders made before staleBefore (none when it is zero). At the
// start every earlier copy and staging folder is a leftover, since the recovery
// has settled the copies and no change is staging yet. An earlier copy of a
// queued entry otherwise waits for that recovery. Nothing is listed until a sync
// of the folder works, so a copy goes only once the queue that does not name it
// is sure to last.
func queueLeftovers(s *settings, q *queueState, start bool, staleBefore time.Time) []string {
	dir := queueDir(s)
	if syncQueueFolder(dir) != nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	held := map[string]bool{}
	for _, entry := range q.Entries {
		held[entry.ID] = true
	}
	var found []string
	for _, entry := range entries {
		name, leftover := entry.Name(), false
		switch {
		case strings.HasPrefix(name, ".staging-"):
			info, err := entry.Info()
			leftover = start || !staleBefore.IsZero() && err == nil && info.ModTime().Before(staleBefore)
		case strings.HasPrefix(name, ".removing-"):
			leftover = start || !held[queueTransactionID(name)]
		default:
			leftover = queueIDPattern.MatchString(name) && !held[name]
		}
		if leftover {
			found = append(found, filepath.Join(dir, name))
		}
	}
	return found
}
