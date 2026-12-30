package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// The chain is every prompt that was added, in order: the queue of earlier
// releases, which no night takes or closes. One rule starts it: when a prompt
// in the chain can run, it runs. That is inside the working hours (hours.go)
// while no other run is unfinished. Each start is a run of its own.

// chainRetry is how long the chain waits before it tries again a start that
// failed while nothing changed. A start that waits for a prompt that is being
// added goes ahead regardless after the same time; that prompt is then found
// to have run (scheduleWaiting).
const chainRetry = 5 * time.Minute

// openingFile holds, in the results folder, the opening of the working hours
// whose first start is settled. That start also runs with an empty chain, for
// the files that run by their names.
const openingFile = ".last-schedule"

// chainKey names what a start of the chain depends on besides the clock.
type chainKey struct {
	queue    string // the revision of the chain
	settings *settings
	links    string // how the steps of runs stand that prompts wait for (linksKey)
}

// chainTry is a start that failed: what it saw, when, and how it failed.
type chainTry struct {
	chainKey
	run string // the newest run
	at  time.Time
	err string
}

// chainState is what the engine remembers between two ticks about starting the
// chain. Only opened is saved: after a restart inside the working hours the
// chain just goes on.
type chainState struct {
	// read is the opening of the working hours that openingFile was read for,
	// and opened the newest one whose first start is settled.
	read, opened time.Time
	// busy is since when a start is refused for a moment, or zero.
	busy time.Time
	// failed is the last start that failed. The same one waits chainRetry.
	failed chainTry
	// stays are the entries that the last start left in the chain, for the
	// chain and the settings of staysFor: one that cannot run, with its
	// mistake, and those that wait for it, with "".
	stays    map[string]string
	staysFor chainKey
}

func (e *engine) chainKey() chainKey { return chainKey{e.queue.Revision, e.s, e.linksKey()} }

// chainSeen is what a start at now sees.
func (e *engine) chainSeen(now time.Time) chainTry {
	seen := chainTry{chainKey: e.chainKey(), at: now}
	if len(e.runs) > 0 {
		seen.run = e.runs[0].ID
	}
	return seen
}

// retryAt is when a start that failed is tried again, or zero when the last
// start did not fail or something changed since.
func (e *engine) retryAt(now time.Time) time.Time {
	seen, failed := e.chainSeen(now), e.chain.failed
	if failed.at.IsZero() || failed.chainKey != seen.chainKey || failed.run != seen.run || !now.Before(failed.at.Add(chainRetry)) {
		return time.Time{}
	}
	return failed.at.Add(chainRetry)
}

// chainStays are the entries that the last start left in the chain, while
// neither the chain nor the settings changed.
func (e *engine) chainStays() map[string]string {
	if e.chain.staysFor != e.chainKey() {
		return nil
	}
	return e.chain.stays
}

// keepInChain remembers the entries that a start left in the chain, and writes
// one record for each that cannot run. A later start that leaves the same ones
// writes nothing.
func (e *engine) keepInChain(stays map[string]string) {
	key := e.chainKey()
	if e.chain.staysFor == key && maps.Equal(e.chain.stays, stays) {
		return
	}
	e.chain.stays, e.chain.staysFor = stays, key
	behind := 0
	for _, issue := range stays {
		if issue == "" {
			behind++
		}
	}
	for _, entry := range e.queue.Entries {
		if issue := stays[entry.ID]; issue != "" {
			events.emit(queueHeld, where{}, fmt.Sprintf("%s stays in the chain, because it cannot run: %s", entry.Name, issue), fields{"entry": entry.ID, "file": entry.Name, "behind": behind, "err": issue})
		}
	}
}

// chainDue says since when a start of the chain is due, and in which working
// hours, or zero when none is due: outside the hours, while a run is
// unfinished, while a start that failed waits to be tried again, and when the
// chain has nothing that a start would take. The first start of the hours is
// due since they opened, also with an empty chain, for the files that run by
// their names.
func (e *engine) chainDue(now time.Time) (due time.Time, current hours) {
	current, open := e.s.hoursAt(now)
	if !open || e.fault != nil || e.slotOwner() != nil || !e.retryAt(now).IsZero() {
		return time.Time{}, current
	}
	if !e.openingSettled(current) {
		return current.open, current
	}
	stays := e.chainStays()
	for _, entry := range e.queue.Entries {
		if _, kept := stays[entry.ID]; !kept && (due.IsZero() || entry.Added.Before(due)) {
			due = entry.Added
		}
	}
	if !due.IsZero() && due.Before(current.open) {
		due = current.open
	}
	return due, current
}

// dispatchChain starts what the chain holds as soon as it can run: inside the
// working hours, while no run is unfinished. The first start of the hours also
// takes the files that run by their names; later ones need a prompt in the
// chain and take along those files that their source gives away (takesKept).
func (e *engine) dispatchChain(now time.Time) {
	due, current := e.chainDue(now)
	if due.IsZero() {
		e.chain.busy = time.Time{}
		return
	}
	// A start that failed is tried again quietly: one record says that the
	// chain starts, and one why it could not, until that changes.
	retry := !e.chain.failed.at.IsZero()
	if e.chain.busy.IsZero() && !retry {
		events.emit(scheduleTriggered, where{}, "The chain starts what can run", fields{"kind": "nightly", "due_at": due.UTC(), "late_s": int(now.Sub(due).Seconds())})
	}
	seen := e.chainSeen(now)
	_, err := e.triggerOnce("schedule", now, !e.chain.busy.IsZero() && now.Sub(e.chain.busy) >= chainRetry, nil)
	var failed *startError
	if errors.As(err, &failed) && failed.Busy {
		if e.chain.busy.IsZero() {
			e.chain.busy = now
		}
		return
	}
	e.chain.busy = time.Time{}
	if err != nil && (!retry || e.chain.failed.err != err.Error()) {
		e.noteStartError("schedule", err)
	}
	switch {
	case errors.Is(err, errStopping): // After a quick restart the chain goes on.
	// A start that found only prompts that stay in the chain is as settled as
	// one that found nothing: it is due again when the chain, the settings or
	// the steps they wait for change (chainStays), not by the clock.
	case err == nil, failed != nil && (failed.Reason == "nothing" || failed.Stays):
		e.chain.failed = chainTry{}
		e.settleOpening(current)
	// The hours closed under the start. It is due again when they open, and
	// it took nothing, so the opening is not settled.
	case failed != nil && failed.Reason == "hours_closed":
		e.chain.failed = chainTry{}
	default:
		seen.err = err.Error()
		e.chain.failed = seen
	}
}

// takesKept says whether a start also takes the files of the sources that
// leave them where they are: with folders.snapshot keep or copy, or read-only.
// The first start of the working hours and Run now do. So such a file runs
// once in the hours, and not again with every later start of the chain.
func (e *engine) takesKept(by string, now time.Time) bool {
	current, open := e.s.hoursAt(now)
	return by != "schedule" || !open || !e.openingSettled(current)
}

func (e *engine) openingPath() string { return filepath.Join(e.s.folder("results"), openingFile) }

// openingSettled says whether the first start of these working hours is
// settled: theirs, or that of a later opening, so that an opening does not
// start again when the row of the one after it is removed. The file is read
// once for each opening: it knows a start from before a restart.
func (e *engine) openingSettled(current hours) bool {
	if !e.chain.read.Equal(current.open) {
		e.chain.read = current.open
		b, err := os.ReadFile(e.openingPath())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			noteOpeningState(e.openingPath(), err)
		}
		if settled, err := time.Parse(time.RFC3339, string(b)); err == nil && settled.After(e.chain.opened) {
			e.chain.opened = settled
		}
	}
	return !e.chain.opened.Before(current.open)
}

// settleOpening remembers that the first start of these working hours made
// its run or found nothing. A file that cannot be written is remembered in
// memory, so the start happens once.
func (e *engine) settleOpening(current hours) {
	if e.openingSettled(current) {
		return
	}
	e.chain.opened = current.open
	if err := atomic(e.openingPath(), []byte(current.open.Format(time.RFC3339)), 0600); err != nil {
		noteOpeningState(e.openingPath(), savedError(e.openingPath(), err))
	}
}

// noteOpeningState writes that openingFile could not be read or written.
func noteOpeningState(path string, err error) {
	events.emit(scheduleStateFailed, where{}, "NightAgent could not read or write when the working hours last started", fields{"file": path, "err": err})
}

// heldNightFile is where the releases before the chain kept a start that
// waited behind a run. Nothing reads it any more.
const heldNightFile = ".waiting-schedule"

// dropHeldNight removes heldNightFile, at the start of NightAgent.
func (e *engine) dropHeldNight() {
	path := filepath.Join(e.s.folder("results"), heldNightFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		events.emit(scheduleStateFailed, where{}, "NightAgent could not remove the file in which an older release kept a start that waited", fields{"file": path, "err": err})
	}
}

// noteMissedHours looks once at the start whether the newest working hours
// that are over passed without NightAgent: they opened after the last record
// of the log, and their first start was never settled. Inside working hours
// nothing is missed: the chain goes on.
func (e *engine) noteMissedHours(last, now time.Time) {
	missed := e.s.hoursBefore(now)
	if _, open := e.s.hoursAt(now); open || last.IsZero() || !missed.open.After(last) {
		return
	}
	if marker, err := os.ReadFile(e.openingPath()); err == nil && string(marker) == missed.open.Format(time.RFC3339) {
		return
	}
	if len(e.queue.Entries) > 0 || e.scheduledByName(context.Background(), e.s) {
		e.missed = &missedNight{At: missed.open, Code: "not_running"}
	}
	from, to := missed.open.In(e.s.zone), missed.close.In(e.s.zone)
	problem := fmt.Sprintf("NightAgent was not running from %s to %s", from.Format("15:04"), to.Format("15:04"))
	events.emit(scheduleMissed, where{}, fmt.Sprintf("NightAgent was not running in the working hours that opened at %s on %s, so nothing started in them", from.Format("15:04"), from.Format("2006-01-02")), fields{"due_at": missed.open.UTC(), "last_record_at": last.UTC(), "err": problem})
}

// withoutInvalid splits the prompts of the chain into those that can run and
// those that stay: one with a mistake, by its entry with the mistake, one that
// held names, with what held says, and each one that waits for such a prompt,
// with "".
func withoutInvalid(queued []prompt, held map[string]string) (runnable []prompt, stays map[string]string) {
	names := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, p := range queued {
			if names[p.Name] {
				continue
			}
			kept, issue := p.Issue != "", p.Issue
			if reason, waits := held[p.Entry]; waits && !kept {
				kept, issue = true, reason
			}
			for _, parent := range p.After {
				kept = kept || names[parent]
			}
			if kept {
				if stays == nil {
					stays = map[string]string{}
				}
				names[p.Name], stays[p.Entry], changed = true, issue, true
			}
		}
	}
	for _, p := range queued {
		if !names[p.Name] {
			runnable = append(runnable, p)
		}
	}
	return runnable, stays
}
