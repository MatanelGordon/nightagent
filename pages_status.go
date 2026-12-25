package main

import "time"

type statusStartView struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
}

// statusNightlyView says whether a nightly start will come. Behind names the
// unfinished inbox run that the queue is not in.
type statusNightlyView struct {
	OK     bool         `json:"ok"`
	Code   string       `json:"code,omitempty"`
	Behind string       `json:"behind,omitempty"`
	Missed *missedNight `json:"missed,omitempty"`
}

// missedNight is a nightly start that did not happen.
type missedNight struct {
	At   time.Time `json:"at"`
	Code string    `json:"code"`
}

// startView is a cheap answer for the Run now control. The caller holds e.mu.
func (e *engine) startView() statusStartView {
	switch {
	case e.fault != nil:
		return statusStartView{Code: "fault"}
	case e.slotOwner() != nil:
		return statusStartView{Code: "run_active"}
	case !e.anythingScheduled():
		return statusStartView{Code: "nothing_scheduled"}
	}
	return statusStartView{OK: true}
}

// anythingScheduled says whether a start has something to take. Local sources
// are listed by file name only; a remote one is never contacted here, so it
// counts. The caller holds e.mu.
func (e *engine) anythingScheduled() bool {
	if len(e.queue.Entries) > 0 {
		return true
	}
	for _, src := range e.currentSources().list {
		config := src.Config()
		kind, _ := sourceKindNamed(config.Kind)
		if kind.Remote && config.Enabled && config.ScheduleByName || byNameRuns(e.s, e.queue, src) > 0 {
			return true
		}
	}
	return false
}

// nightlyView is what the status says about the next nightly start, and when
// that is. A night that waits for a moment is still the next one. The caller
// holds e.mu.
func (e *engine) nightlyView(now time.Time) (view statusNightlyView, next time.Time) {
	view.Missed = e.missed
	if unfinished := e.unfinishedInbox(); unfinished != nil {
		view.Behind = unfinished.ID
	}
	next = e.s.next(now)
	if e.waitingNight != nil {
		next = e.waitingNight.due()
	}
	switch {
	case e.fault != nil:
		view.Code = "fault"
	case next.IsZero():
		view.Code = "no_days"
	default:
		view.OK = true
	}
	return view, next
}

// missNight remembers why the nightly start of due was given up, by the reason
// of a startError or not_running. It is no miss when nothing was scheduled.
func (e *engine) missNight(due time.Time, code string) {
	switch code {
	case "nothing":
		return
	case "run_active", "not_running": // No start has looked for prompts.
		if !e.anythingScheduled() {
			return
		}
	case "error":
		code = "failed"
	}
	e.missed = &missedNight{At: due, Code: code}
}
