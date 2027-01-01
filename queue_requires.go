package main

import (
	"fmt"
	"net/http"
	"slices"
)

// requires_success on the prompts of the chain: where a new prompt gets its
// value from, the switch of the Queue, and the queue file from before the key.

// statedRequires is what the front matter of a prompt says about
// requires_success, or nil when it does not say it.
func statedRequires(raw []byte) *bool {
	_, options, _ := parseMarkdown(raw)
	return options.RequiresSuccess
}

// requiresSuccess is the value a new prompt of the chain starts with, when the
// request does not state it: that of the step that History runs again, else
// what its front matter says, else false.
func (c queueCandidate) requiresSuccess() bool {
	if c.requires != nil {
		return *c.requires
	}
	if stated := statedRequires(c.raw); stated != nil {
		return *stated
	}
	return false
}

// queueKeepsOldRule takes a queue file of version 1 over: its prompts were
// queued under the rule that a failure skips what waits for it, so each keeps
// it. The file is written once in the current version.
func queueKeepsOldRule(s *settings, q *queueState) error {
	for i := range q.Entries {
		q.Entries[i].RequiresSuccess = true
	}
	return writeQueue(s, q)
}

func countTrue(values ...bool) int {
	count := 0
	for _, value := range values {
		if value {
			count++
		}
	}
	return count
}

// queueRequire sets whether a prompt of the chain runs only if every step it
// waits for succeeded. The text of the prompt stays as it is.
func (e *engine) queueRequire(w http.ResponseWriter, id, tag string, value bool) (any, int, error) {
	e.mu.Lock()
	if e.queueFault != nil {
		fault := e.queueFault
		e.mu.Unlock()
		return nil, 0, queueUnavailableError(fault)
	}
	if err := queueCheckTag(e.queue, tag); err != nil {
		e.mu.Unlock()
		return nil, 0, err
	}
	next := cloneQueue(e.queue)
	at := slices.IndexFunc(next.Entries, func(entry queueEntry) bool { return entry.ID == id })
	if at < 0 {
		e.mu.Unlock()
		return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This prompt is not in the chain.")
	}
	entry := &next.Entries[at]
	entry.RequiresSuccess, next.Revision = value, newQueueRevision()
	err := e.queueCommit(next, nil)
	if err == nil {
		message := "%s now also runs after a step that failed"
		if value {
			message = "%s now runs only if the steps it waits for succeeded"
		}
		events.emit(queueChanged, where{}, fmt.Sprintf(message, entry.Name), fields{"entry": id, "file": entry.Name, "bytes": entry.Bytes, "requires_success": value})
	}
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	if err != nil {
		return nil, 0, err
	}
	view, _ := e.queueEntryViewOf(s, q, id)
	queueSetTag(w, q)
	return view, 0, nil
}
