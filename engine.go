package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

type event struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`
	Note   string    `json:"note,omitempty"`
}
type step struct {
	Name        string    `json:"name"`
	Chain       string    `json:"chain"`
	Slug        string    `json:"slug"`
	Status      string    `json:"status"`
	Session     string    `json:"session,omitempty"`
	Harness     string    `json:"harness,omitempty"`
	Attempts    int       `json:"attempts"`
	Failures    int       `json:"failures"`
	Waits       int       `json:"waits"`
	Started     time.Time `json:"started"`
	Finished    time.Time `json:"finished"`
	Next        time.Time `json:"next"`
	Events      []event   `json:"events"`
	Branch      string    `json:"branch,omitempty"`
	Commits     string    `json:"commits,omitempty"`
	StartCommit string    `json:"start_commit,omitempty"`
	Diff        string    `json:"diff,omitempty"`
	Report      string    `json:"report,omitempty"`
	ReportNext  time.Time `json:"report_next"`
	ReportAt    time.Time `json:"report_at"`      // when the report was last written
	Page        bool      `json:"page,omitempty"` // the answer holds an HTML page
	Options     overrides `json:"options"`
	// Digest pins the archived prompt of a recurring run.
	Digest string `json:"digest,omitempty"`
	// Output says that the step log was cut at its limit or removed by age.
	Output *outputState `json:"output,omitempty"`
}
type run struct {
	ID       string    `json:"id"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Stop     time.Time `json:"stop"`
	Cutoff   time.Time `json:"cutoff"`
	Paused   bool      `json:"paused"`
	Steps    []*step   `json:"steps"`
	// Origin is set on runs started by a recurring prompt.
	Origin *origin `json:"origin,omitempty"`
}
type job struct{ run, step string }
type engine struct {
	mu      sync.Mutex
	s       *settings
	pending *settings
	model   func(*settings) *reportModel
	runs    []*run
	workers map[job]context.CancelFunc
	reports map[job]bool
	lock    *os.File
	wake    chan struct{}
	done    chan struct{}
	stop    chan struct{}
	tasks   sync.WaitGroup
	fault   error
	// recurring is nil unless this process schedules recurring prompts.
	recurring *recurring
	// For the records of the start and the stop: serve or run-now, when the log
	// was opened, and how the stop before went.
	mode     string
	opened   time.Time
	previous lastRecord
	looping  bool // the loop runs, guarded by mu
	ending   sync.Once
	// The nightly start that began in this process, when its marker could not be written.
	nightly string
	// The last removal of old step logs, and the settings it used.
	removedAt  time.Time
	removedFor *settings
}

// openEngine is newEngine with its loop started at once, as the tests use it.
func openEngine(s *settings) (*engine, error) {
	e, err := newEngine(s)
	if err != nil {
		return nil, err
	}
	e.startLoop()
	return e, nil
}

// newEngine locks the results folder, opens the log and recovers the runs, in
// this order, without dispatching. If the recovery fails it closes the log with
// service.failed before it gives the lock back.
func newEngine(s *settings) (*engine, error) {
	if err := s.dirs(); err != nil {
		return nil, err
	}
	lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, fmt.Errorf("results directory is already owned by another NightAgent process: %w", err)
	}
	if err != nil {
		return nil, err
	}
	e := &engine{s: s, pending: s, model: newReportModel, lock: lock, workers: map[job]context.CancelFunc{}, reports: map[job]bool{}, wake: make(chan struct{}, 1), done: make(chan struct{}), stop: make(chan struct{}), mode: "run-now", opened: time.Now()}
	e.previous = events.open(s)
	if err = e.recover(); err != nil {
		events.close(serviceFailed, "NightAgent could not start: "+err.Error(), fields{"phase": "start", "err": err})
		lock.Close()
		return nil, err
	}
	e.noteMissedNight(e.previous.At, e.opened)
	return e, nil
}

// startLoop begins to dispatch. The service does it only once its port is open.
func (e *engine) startLoop() {
	e.mu.Lock()
	e.looping = true
	e.mu.Unlock()
	go e.loop()
}

// lockFile takes an exclusive advisory lock, held until the file is closed.
func lockFile(path string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

func (e *engine) recover() error {
	entries, err := os.ReadDir(e.s.folder("results"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !safeName(entry.Name()) {
			continue
		}
		b, err := os.ReadFile(e.statePath(entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var r run
		if err = json.Unmarshal(b, &r); err != nil {
			return fmt.Errorf("load %s: %w", entry.Name(), err)
		}
		if r.ID != entry.Name() {
			return fmt.Errorf("invalid run ID in %s", entry.Name())
		}
		var steps, reports []string
		for _, p := range r.Steps {
			if p.Status == "running" {
				transition(&r, p, change{state: "queued", note: "Recovered after service restart"}, time.Now())
				steps = append(steps, p.Name)
			}
			if p.Report == "generating" {
				p.Report = "queued"
				reports = append(reports, p.Name)
			}
			if terminal(p.Status) {
				p.Page = resultHasPage(e.s, r.ID, p.Name)
			}
		}
		e.runs = append(e.runs, &r)
		if len(steps)+len(reports) > 0 { // Writing every old run again would slow down each start.
			noteRecovered(&r, steps, reports)
			if err = e.persist(&r); err != nil {
				return err
			}
		}
		// An overview from an earlier release lacks the links to Claude's pages and raw output.
		if _, err = os.Stat(e.indexPath(&r)); err == nil {
			e.updateIndex(&r)
		}
	}
	slices.SortFunc(e.runs, func(a, b *run) int { return b.Started.Compare(a.Started) })
	return nil
}

// noteRecovered writes one run.recovered for the work of a run that a stop
// interrupted: the steps that ran and the reports that were being made.
func noteRecovered(r *run, steps, reports []string) {
	recovered := fields{"err": "the service stopped during the run"}
	if len(steps) > 0 {
		recovered["steps"] = steps
	}
	if len(reports) > 0 {
		recovered["reports"] = reports
	}
	events.emit(runRecovered, where{Run: r.ID}, fmt.Sprintf("Run %s was interrupted by a stop, and %d steps and %d reports are queued again", r.ID, len(steps), len(reports)), recovered)
}

func (e *engine) close() { e.shutdown("finished", nil) }
func (e *engine) statePath(id string) string {
	return filepath.Join(e.s.folder("results"), id, ".state", "run.json")
}
func (e *engine) persist(r *run) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err == nil {
		err = atomic(e.statePath(r.ID), b, 0600)
	}
	if err != nil {
		e.fault = err
		events.emit(runStateFailed, where{Run: r.ID}, fmt.Sprintf("The state of run %s could not be saved, so NightAgent starts no more work until it is restarted", r.ID), fields{"file": e.statePath(r.ID), "err": savedError(e.statePath(r.ID), err)})
	}
	return err
}

// savedError names the file that atomic could not write instead of its
// temporary file, so that the same failure has the same text and its records fold.
func savedError(path string, err error) error {
	var link *os.LinkError
	var file *os.PathError
	switch {
	case errors.As(err, &link):
		return fmt.Errorf("save %s: %w", path, link.Err)
	case errors.As(err, &file) && strings.HasPrefix(filepath.Base(file.Path), ".nightagent-"):
		return fmt.Errorf("save %s: %s: %w", path, file.Op, file.Err)
	}
	return err
}

func (e *engine) notify() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}
func (e *engine) loop() {
	defer close(e.done)
	ticks := time.NewTicker(250 * time.Millisecond)
	defer ticks.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-ticks.C:
		case <-e.wake:
		}
		now := time.Now()
		e.mu.Lock()
		e.dispatch(now)
		// Old step logs go at the start, once an hour and after a save of the settings.
		removing := e.s != e.removedFor || now.Sub(e.removedAt) >= time.Hour
		if removing {
			e.removedFor, e.removedAt = e.s, now
		}
		e.mu.Unlock()
		if removing {
			e.removeStepLogs(now)
		}
	}
}

// slotOwner returns the unfinished run that may launch steps. Only one run works
// at a time. An inbox snapshot taken during a recurring run waits behind it.
func (e *engine) slotOwner() *run {
	for i := len(e.runs) - 1; i >= 0; i-- { // Oldest first.
		if e.runs[i].Finished.IsZero() {
			return e.runs[i]
		}
	}
	return nil
}

// unfinishedInbox returns the inbox run that is active or waiting for the slot.
func (e *engine) unfinishedInbox() *run {
	for _, r := range e.runs {
		if r.Finished.IsZero() && r.Origin == nil {
			return r
		}
	}
	return nil
}

// startError says why a start did not happen. trigger and createRun return it.
type startError struct {
	Reason   string   // run_active, nothing, invalid_prompt or error
	File     string   // the prompt with the mistake, for invalid_prompt
	Leftover []string // folders of the failed start that could not be removed
	Err      error
}

func (e *startError) Error() string { return e.Err.Error() }
func (e *startError) Unwrap() error { return e.Err }

// trigger starts the inbox, by the schedule or by hand. It is the one way to do
// it: the nightly start, POST runs and run-now call it. Any unfinished run
// blocks a manual start. The nightly snapshot waits behind a recurring run.
func (e *engine) trigger(by string, now time.Time) (*run, error) {
	active := e.slotOwner()
	if by == "schedule" {
		active = e.unfinishedInbox()
	}
	if active != nil {
		err := &startError{Reason: "run_active", Err: errors.New("a run is already active")}
		e.noteStartError(by, err)
		return nil, err
	}
	r, err := e.snapshotInbox(now, by)
	if err != nil {
		e.noteStartError(by, err)
	}
	return r, err
}

// noteStartError writes why a start of the inbox did not happen.
func (e *engine) noteStartError(by string, err error) {
	failed := &startError{Reason: "error", Err: err}
	errors.As(err, &failed)
	if failed.Reason == "nothing" {
		events.emit(runNothingToStart, where{}, "Nothing was started, because the inbox has no prompt to run", fields{"trigger": by})
		return
	}
	refused := fields{"trigger": by, "reason": failed.Reason, "err": err}
	if failed.File != "" {
		refused["file"] = failed.File
	}
	if len(failed.Leftover) > 0 {
		refused["leftover"] = failed.Leftover
	}
	message := "The run could not start: " + err.Error()
	if failed.Reason == "run_active" {
		message = "The run was not started, because another run is active"
	}
	events.emit(runNotStarted, where{}, message, refused)
}

// noteMissedNight looks once at the start whether a nightly start lies between
// the last record of the log and now. Of several, it names the newest.
func (e *engine) noteMissedNight(last, now time.Time) {
	due := e.lastNightly(now)
	if last.IsZero() || due.IsZero() || !due.After(last) {
		return
	}
	at := due.In(e.s.zone).Format("15:04")
	events.emit(scheduleMissed, where{}, fmt.Sprintf("NightAgent was not running at %s on %s, so that nightly run was left out", at, due.In(e.s.zone).Format("2006-01-02")), fields{"due_at": due.UTC(), "last_record_at": last.UTC(), "err": "NightAgent was not running at " + at})
}

// lastNightly is the newest nightly start whose minute is over, within a week.
func (e *engine) lastNightly(now time.Time) time.Time {
	local := now.In(e.s.zone)
	for back := 0; back <= 7; back++ {
		day := local.AddDate(0, 0, -back)
		if !slices.Contains(e.s.list("schedule", "days"), day.Weekday().String()) {
			continue
		}
		if due := wall(day, e.s.str("schedule", "start")); !due.Add(time.Minute).After(now) {
			return due
		}
	}
	return time.Time{}
}

func (e *engine) snapshotInbox(now time.Time, by string) (*run, error) {
	items, err := scanPrompts(e.s, e.s.folder("inbox"))
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	var runnable []prompt
	for _, p := range items {
		if p.Ignored {
			continue
		}
		if p.Issue != "" {
			return nil, &startError{Reason: "invalid_prompt", File: p.Name, Err: fmt.Errorf("%s: %s", p.Name, p.Issue)}
		}
		runnable = append(runnable, p)
	}
	if len(runnable) == 0 {
		return nil, &startError{Reason: "nothing", Err: errors.New("no runnable prompts in inbox")}
	}
	r, err := e.createRun(now, runnable, nil, nil, by)
	if err != nil {
		return nil, err
	}
	if e.s.str("folders", "snapshot") == "move" {
		e.clearInbox(r.ID, runnable)
	}
	return r, nil
}

// clearInbox removes the prompts that a run took from the inbox. One that
// changed meanwhile, or that cannot be read or removed, stays and runs again
// next time. One that is gone already is normal.
func (e *engine) clearInbox(id string, items []prompt) {
	for _, p := range items {
		path := filepath.Join(e.s.folder("inbox"), p.Name)
		current, err := os.ReadFile(path)
		why := "unreadable"
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
		case !bytes.Equal(current, p.Raw):
			why, err = "changed", errors.New("the prompt changed after the run took it")
		default:
			if err = os.Remove(path); err == nil {
				continue
			}
			why = "not_removed"
		}
		events.emit(promptKept, where{Run: id}, fmt.Sprintf("%s stayed in the inbox, so it runs again next time", p.Name), fields{"file": p.Name, "why": why, "err": err})
	}
}

// runFolders hold one folder for each run, named after its ID.
var runFolders = []string{"archive", "results", "responses"}

// newRunID formats the start time and adds a suffix when the ID is taken.
func (e *engine) newRunID(now time.Time) (string, error) {
	base := now.In(e.s.zone).Format(e.s.str("folders", "run_id_format"))
	for n := 1; ; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		taken := false
		for _, key := range runFolders {
			_, err := os.Stat(filepath.Join(e.s.folder(key), id))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			taken = taken || err == nil
		}
		if !taken {
			return id, nil
		}
	}
}

// createRun archives the prompts and commits run.json, which is the moment the
// run exists. audit holds extra private files to keep beside run.json. by is
// what started it: schedule, manual or recurring.
func (e *engine) createRun(now time.Time, items []prompt, source *origin, audit map[string][]byte, by string) (*run, error) {
	if e.fault != nil {
		return nil, &startError{Reason: "error", Err: e.fault}
	}
	id, err := e.newRunID(now)
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	r, err := e.writeRun(id, now, items, source, audit)
	if err != nil {
		failed := &startError{Reason: "error", Err: err}
		if _, statErr := os.Stat(e.statePath(id)); errors.Is(statErr, os.ErrNotExist) { // The run was not committed. Leave nothing behind.
			failed.Leftover = e.discardRun(id)
		}
		return nil, failed
	}
	e.runs = append([]*run{r}, e.runs...)
	noteStarted(r, by)
	e.updateIndex(r)
	e.notify()
	return r, nil
}

// noteStarted writes run.started for a run that now exists.
func noteStarted(r *run, by string) {
	chains := map[string]bool{}
	for _, p := range r.Steps {
		chains[p.Chain] = true
	}
	started := fields{"trigger": by, "steps": len(r.Steps), "chains": len(chains)}
	if !r.Stop.IsZero() {
		started["stop_at"] = r.Stop.UTC()
	}
	if !r.Cutoff.IsZero() {
		started["cutoff_at"] = r.Cutoff.UTC()
	}
	at := where{Run: r.ID}
	if r.Origin != nil {
		at.Schedule = r.Origin.ScheduleID
	}
	events.emit(runStarted, at, fmt.Sprintf("Run %s started (%s) with %d steps in %d chains", r.ID, by, len(r.Steps), len(chains)), started)
}

// discardRun removes the folders of a start that failed before its run.json was
// written, and returns those that stayed.
func (e *engine) discardRun(id string) []string {
	var leftover []string
	for _, key := range runFolders {
		folder := filepath.Join(e.s.folder(key), id)
		if err := os.RemoveAll(folder); err != nil {
			leftover = append(leftover, folder)
		}
	}
	return leftover
}

// writeRun writes the folders and the state of a new run.
func (e *engine) writeRun(id string, now time.Time, items []prompt, source *origin, audit map[string][]byte) (*run, error) {
	r := &run{ID: id, Origin: source, Started: now, Stop: e.s.deadline(now, e.s.str("schedule", "stop_after")), Cutoff: e.s.deadline(now, e.s.str("budget", "cutoff"))}
	tmp, err := os.MkdirTemp(e.s.folder("archive"), ".snapshot-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	for _, p := range items {
		if err = atomic(filepath.Join(tmp, p.Name), p.Raw, 0600); err != nil {
			return nil, err
		}
		s := &step{Name: p.Name, Chain: p.Chain, Slug: p.Slug, Options: p.Options, Status: "queued", Events: []event{{At: now, Status: "queued"}}}
		if source != nil {
			s.Digest = digest(p.Raw)
		}
		r.Steps = append(r.Steps, s)
	}
	if err = os.Rename(tmp, filepath.Join(e.s.folder("archive"), id)); err != nil {
		return nil, err
	}
	state := filepath.Dir(e.statePath(id))
	for _, dir := range []string{state, filepath.Join(e.s.folder("responses"), id)} {
		if err = os.MkdirAll(dir, 0750); err != nil {
			return nil, err
		}
	}
	for name, content := range audit {
		if err = atomic(filepath.Join(state, name), content, 0600); err != nil {
			return nil, err
		}
	}
	if err = e.persist(r); err != nil {
		return nil, err
	}
	return r, nil
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func terminal(state string) bool {
	return slices.Contains([]string{"done", "failed", "skipped", "not_started", "canceled"}, state)
}

// change is what happens to a step: its new state, the note on the step page,
// and the record that says so. event is nil only in recover, which writes one
// run.recovered for the whole run.
type change struct {
	event                *eventDef
	state, note, message string
	fields               fields
}

// transition is the one way a step changes its state, so none changes without
// its record.
func transition(r *run, p *step, c change, at time.Time) {
	p.Status = c.state
	p.Events = append(p.Events, event{At: at, Status: c.state, Note: c.note})
	if c.event != nil {
		events.emitFrom(1, c.event, where{Run: r.ID, Step: p.Name}, c.message, c.fields)
	}
	if terminal(c.state) {
		p.Finished = at
		p.Next = time.Time{}
	} else {
		p.Finished = time.Time{}
	}
}
func (e *engine) dispatch(now time.Time) {
	if e.fault != nil {
		return
	}
	owner := e.slotOwner()
	for _, r := range e.runs {
		changed := false
		if r.Finished.IsZero() {
			changed = e.advance(r, r == owner, now)
		}
		if changed {
			e.persist(r)
			e.updateIndex(r)
		}
		for _, p := range r.Steps {
			if e.s.str("report", "url") != "" && p.Report == "queued" && !p.ReportNext.After(now) && len(e.reports) < e.s.integer("report", "parallel") {
				e.launchReport(r, p)
			}
		}
	}
	e.dispatchInbox(now)
	if e.recurring != nil {
		e.recurring.dispatch(now)
	}
}

// advance moves the steps of an unfinished run on: it skips those behind a
// failed step, ends those that ran out of time, launches the next ones, and
// finishes the run when every step has ended. owner says whether the run may
// launch steps.
func (e *engine) advance(r *run, owner bool, now time.Time) bool {
	changed := false
	chainState := map[string]string{}
	blocker := map[string]string{} // the step that blocked its chain
	active := map[string]bool{}
	for _, p := range r.Steps {
		if p.Status == "running" || p.Status == "waiting_for_budget" || p.Status == "retrying" {
			active[p.Chain] = true
		}
	}
	allDone := true
	for _, p := range r.Steps {
		previous := chainState[p.Chain]
		idle := !terminal(p.Status) && e.workers[job{r.ID, p.Name}] == nil
		stopped := !r.Stop.IsZero() && !now.Before(r.Stop)
		moved := true
		switch {
		case previous == "blocked" && (idle || p.Status == "not_started"):
			transition(r, p, change{event: stepSkipped, state: "skipped", note: "Earlier step in this chain failed or was canceled", message: fmt.Sprintf("%s was skipped, because %s did not finish", stepTitle(p), outputName(blocker[p.Chain], "")), fields: fields{"chain": p.Chain, "because": blocker[p.Chain]}}, now)
		case !idle:
			moved = false
		case p.Attempts == 0 && stopped:
			transition(r, p, change{event: stepNotStarted, state: "not_started", note: "Past configured stop time", message: stepTitle(p) + " did not start, because the stop time of the run came first", fields: fields{"chain": p.Chain, "stop_at": r.Stop.UTC(), "err": "stop time reached"}}, now)
		case stopped:
			transition(r, p, change{event: stepFailed, state: "failed", note: "Execution window closed before the next attempt", message: stepTitle(p) + " failed, because the stop time came before its next attempt", fields: endedByTime(p, "stop_time", "the stop time came before the next attempt", now)}, now)
			e.queueReport(p)
		case p.Status == "waiting_for_budget" && !r.Cutoff.IsZero() && !now.Before(r.Cutoff):
			transition(r, p, change{event: stepFailed, state: "failed", note: "Budget retry cutoff reached", message: stepTitle(p) + " failed, because the usage limit did not end before the cutoff", fields: endedByTime(p, "cutoff", "the cutoff came while the step waited for a usage limit", now)}, now)
			e.queueReport(p)
		case previous == "" && owner && !r.Paused && !p.Next.After(now) && (active[p.Chain] || len(active) < e.s.integer("chains", "max_parallel_chains")):
			active[p.Chain] = true
			e.launch(r, p, now)
		default:
			moved = false
		}
		changed = changed || moved
		switch p.Status {
		case "failed", "canceled", "skipped":
			chainState[p.Chain] = "blocked"
			if blocker[p.Chain] == "" {
				blocker[p.Chain] = p.Name
			}
		case "not_started":
			if chainState[p.Chain] == "" {
				chainState[p.Chain] = "pending"
			}
		case "done":
		default:
			allDone = false
			if chainState[p.Chain] == "" {
				chainState[p.Chain] = "pending"
			}
		}
	}
	if allDone {
		r.Finished = now
		changed = true
		noteFinished(r, now)
	}
	return changed
}

// noteFinished writes run.finished with how each step ended.
func noteFinished(r *run, now time.Time) {
	finished := fields{"done": 0, "failed": 0, "skipped": 0, "canceled": 0, "not_started": 0, "duration_s": secondsSince(r.Started, now)}
	counts := map[string]int{}
	for _, p := range r.Steps {
		counts[p.Status]++
	}
	for state, count := range counts {
		finished[state] = count
	}
	events.emit(runFinished, where{Run: r.ID}, fmt.Sprintf("Run %s finished: %d done, %d failed", r.ID, counts["done"], counts["failed"]), finished)
}

// stepTitle names a step in a message: its file without .md.
func stepTitle(p *step) string { return outputName(p.Name, "") }

// endedByTime are the fields of a step that failed because its time ran out.
func endedByTime(p *step, cause, err string, now time.Time) fields {
	return fields{"cause": cause, "err": err, "attempts": p.Attempts, "waits": p.Waits, "duration_s": secondsSince(p.Started, now), "answer_saved": false}
}

// secondsSince is the whole seconds from start to now, or 0 without a start.
func secondsSince(start, now time.Time) int {
	if start.IsZero() {
		return 0
	}
	return int(now.Sub(start).Seconds())
}

// dispatchInbox starts the nightly run once, in its configured minute.
func (e *engine) dispatchInbox(now time.Time) {
	scheduled := wall(now.In(e.s.zone), e.s.str("schedule", "start"))
	if !slices.Contains(e.s.list("schedule", "days"), scheduled.Weekday().String()) || now.Before(scheduled) || now.Sub(scheduled) >= time.Minute {
		return
	}
	key := scheduled.Format(time.RFC3339)
	path := filepath.Join(e.s.folder("results"), ".last-schedule")
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		noteNightlyState(path, err)
	}
	// A marker that cannot be written is remembered here, so the night starts once.
	if string(b) == key || e.nightly == key {
		return
	}
	events.emit(scheduleTriggered, where{}, fmt.Sprintf("The nightly run of %s starts", scheduled.Format("15:04")), fields{"kind": "nightly", "due_at": scheduled.UTC(), "late_s": int(now.Sub(scheduled).Seconds())})
	// Commit the snapshot before the marker, so a crash between them cannot lose
	// the night. trigger writes why nothing started.
	e.trigger("schedule", now)
	e.nightly = key
	if err = atomic(path, []byte(key), 0600); err != nil {
		noteNightlyState(path, savedError(path, err))
		return
	}
	e.cleanup(now)
}

// noteNightlyState writes that the marker of the last nightly start could not
// be read or written.
func noteNightlyState(path string, err error) {
	events.emit(scheduleStateFailed, where{}, "NightAgent could not read or write when the nightly run was last started", fields{"file": path, "err": err})
}

func (e *engine) getRun(id string) *run {
	for _, r := range e.runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}
func (r *run) getStep(name string) *step {
	for _, p := range r.Steps {
		if p.Name == name {
			return p
		}
	}
	return nil
}
func (e *engine) queueReport(p *step) {
	if !p.Options.SkipReport {
		p.Report = "queued"
		p.ReportNext = time.Time{}
	}
}
func resetStep(p *step, now time.Time) {
	p.Session = ""
	p.Harness = ""
	p.Attempts = 0
	p.Waits = 0
	p.Failures = 0
	p.Next = time.Time{}
	p.Started = time.Time{}
	p.Branch = ""
	p.Commits = ""
	p.StartCommit = ""
	p.Diff = ""
	p.Report = ""
	p.ReportNext = time.Time{}
	p.Page = false
}
func (e *engine) control(r *run, p *step, action string) error {
	now := time.Now()
	switch action {
	case "pause", "resume":
		if !r.Finished.IsZero() {
			return errors.New("run has finished")
		}
		if paused := action == "pause"; paused != r.Paused {
			r.Paused = paused
			noteSwitch(r, paused)
		}
	case "cancel":
		if p == nil || terminal(p.Status) {
			return errors.New("step is already finished")
		}
		if cancel := e.workers[job{r.ID, p.Name}]; cancel != nil {
			cancel()
		}
		transition(r, p, change{event: stepCanceled, state: "canceled", note: "Canceled by operator", message: stepTitle(p) + " was canceled by the operator", fields: fields{"was": p.Status}}, now)
	case "retry", "rerun":
		if p == nil || !terminal(p.Status) {
			return errors.New("select a finished step")
		}
		for _, other := range e.runs {
			if other != r && other.Finished.IsZero() {
				return errors.New("another run is active")
			}
		}
		affected := []*step{p}
		after := false
		for _, q := range r.Steps {
			if q == p {
				after = true
				continue
			}
			if q.Chain != p.Chain {
				continue
			}
			if !terminal(q.Status) {
				return errors.New("wait for the chain to finish")
			}
			if !after && q.Status != "done" {
				return errors.New("requeue the first unfinished step in this chain")
			}
			if after && (action == "rerun" || q.Status == "skipped" || q.Status == "not_started") {
				affected = append(affected, q)
			}
		}
		for _, q := range affected {
			j := job{r.ID, q.Name}
			if e.workers[j] != nil || e.reports[j] {
				return errors.New("wait for the step worker or report to finish")
			}
		}
		for _, q := range affected {
			requeued := fields{"action": action}
			if leftover := e.removeResults(r.ID, q.Name); len(leftover) > 0 {
				requeued["leftover"] = leftover
			}
			resetStep(q, now)
			transition(r, q, change{event: stepRequeued, state: "queued", note: "Requeued by operator", message: fmt.Sprintf("%s is queued again for a %s", stepTitle(q), action), fields: requeued}, now)
		}
		r.Finished = time.Time{}
		r.Stop = time.Time{}
		r.Cutoff = time.Time{}
		r.Paused = false
	case "report":
		if p == nil || !terminal(p.Status) || p.Attempts == 0 || e.reports[job{r.ID, p.Name}] {
			return errors.New("report is unavailable or already generating")
		}
		p.Report = "queued"
		p.ReportNext = time.Time{}
		events.emit(reportRequeued, where{Run: r.ID, Step: p.Name}, "The operator asked for a new report of "+stepTitle(p), nil)
	default:
		return errors.New("unknown action")
	}
	if err := e.persist(r); err != nil {
		return err
	}
	e.updateIndex(r)
	e.notify()
	return nil
}

// removeResults removes the answer, the patch and the report of a step that
// runs again, and returns the files that stayed. One that was never there is normal.
func (e *engine) removeResults(id, name string) []string {
	var leftover []string
	for _, path := range []string{
		filepath.Join(e.s.folder("results"), id, outputName(name, ".md")),
		filepath.Join(e.s.folder("results"), id, outputName(name, ".diff")),
		filepath.Join(e.s.folder("responses"), id, outputName(name, ".html")),
	} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			leftover = append(leftover, path)
		}
	}
	return leftover
}

// noteSwitch writes that the operator paused or resumed a run.
func noteSwitch(r *run, paused bool) {
	if paused {
		events.emit(runPaused, where{Run: r.ID}, "The operator paused run "+r.ID, nil)
		return
	}
	events.emit(runResumed, where{Run: r.ID}, "The operator resumed run "+r.ID, nil)
}

func outputName(name, extension string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + extension
}
