package main

import (
	"context"
	"time"
)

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

// startView releases e.mu for folder I/O, before status takes its snapshot.
func (e *engine) startView(ctx context.Context) statusStartView {
	byName := false
	if e.fault == nil && e.slotOwner() == nil && len(e.queue.Entries) == 0 {
		byName = e.pollByName(ctx)
	}
	switch {
	case e.fault != nil:
		return statusStartView{Code: "fault"}
	case e.slotOwner() != nil:
		return statusStartView{Code: "run_active"}
	case len(e.queue.Entries) == 0 && !byName:
		return statusStartView{Code: "nothing_scheduled"}
	}
	return statusStartView{OK: true}
}

// pollByName is for callers holding e.mu. Startup needs no lock.
func (e *engine) pollByName(ctx context.Context) bool {
	s := e.s
	e.mu.Unlock()
	defer e.mu.Lock()
	return e.scheduledByName(ctx, s)
}

// A remote source counts without contacting it. The queue is empty.
func (e *engine) scheduledByName(ctx context.Context, s *settings) bool {
	for _, src := range e.currentSources().list {
		config := src.Config()
		if !config.Enabled || !config.ScheduleByName {
			continue
		}
		if kind, _ := sourceKindNamed(config.Kind); kind.Remote {
			return true
		}
		if _, runs := byNameCounts(ctx, s, nil, src); runs > 0 {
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
	// A held start can still be finishing up after its attempt failed.
	// It cannot authorize new scheduling once the last weekday is gone.
	if e.waitingNight != nil && !next.IsZero() {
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
	case "run_active":
		if len(e.queue.Entries) == 0 && !e.pollByName(context.Background()) {
			return
		}
	case "not_running":
		if len(e.queue.Entries) == 0 && !e.scheduledByName(context.Background(), e.s) {
			return
		}
	case "error":
		code = "failed"
	}
	e.missed = &missedNight{At: due, Code: code}
}
