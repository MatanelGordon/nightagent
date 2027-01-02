package main

import (
	"context"
	"time"
)

type statusStartView struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
}

// statusNightlyView says whether working hours will come for the chain.
// Behind names the unfinished run that the chain waits behind.
type statusNightlyView struct {
	OK     bool         `json:"ok"`
	Code   string       `json:"code,omitempty"`
	Behind string       `json:"behind,omitempty"`
	Missed *missedNight `json:"missed,omitempty"`
}

// missedNight are working hours that passed without NightAgent. Code is
// always not_running.
type missedNight struct {
	At   time.Time `json:"at"`
	Code string    `json:"code"`
}

// statusHoursView says whether the working hours are open now, when they
// really close, when a row opens next, and the rows in force: those of
// schedule.windows, or else the one row that Simple says. Like the two times,
// the rows are left out when there are none.
type statusHoursView struct {
	Open    bool       `json:"open"`
	Closes  *time.Time `json:"closes,omitempty"`
	Opens   *time.Time `json:"opens,omitempty"`
	Windows []string   `json:"windows,omitempty"`
}

func hoursView(s *settings, now time.Time) statusHoursView {
	current, open := s.hoursAt(now)
	return statusHoursView{Open: open, Closes: optionalTime(current.close), Opens: optionalTime(s.next(now)), Windows: s.windowTexts()}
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

// A remote source counts without contacting it. The queue is empty. An original
// that a run left counts too: only a start takes it away, or sees that the files
// beside it make it a new prompt.
func (e *engine) scheduledByName(ctx context.Context, s *settings) bool {
	for _, src := range e.currentSources().list {
		config := src.Config()
		if !config.Enabled || !config.ScheduleByName {
			continue
		}
		if kind, _ := sourceKindNamed(config.Kind); kind.Remote {
			return true
		}
		if _, runs := byNameCounts(ctx, s, nil, sourceHolds{}, src); runs > 0 {
			return true
		}
	}
	return false
}

// nightlyView is what the status says about the working hours to come, and
// when the next ones open. The caller holds e.mu.
func (e *engine) nightlyView(now time.Time) (view statusNightlyView, next time.Time) {
	view.Missed = e.missed
	if owner := e.slotOwner(); owner != nil {
		view.Behind = owner.ID
	}
	next = e.s.next(now)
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
