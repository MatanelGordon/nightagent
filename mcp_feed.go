package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The feed is what sessions, streams and hooks are told of the log: a few events
// of the registry under plain names, without their messages or texts. The log
// hands each record over before its level filter. The feed's lock comes after
// that of the log, and under it nothing waits.

const (
	feedKept       = 2048 // events that a slow client can still catch up on
	feedRunChanged = "run_changed"
)

// feedNames are the names that a client may ask for. step_done and step_failed
// are shorthands for step_finished with a status.
var feedNames = []string{"step_finished", "step_done", "step_failed", "limit_hit", "run_started", "run_finished", "start_failed", "report_ready"}

type feedKind struct{ event, status string }

var feedKinds = map[string]feedKind{
	"step.done":        {"step_finished", "done"},
	"step.failed":      {"step_finished", "failed"},
	"step.canceled":    {"step_finished", "canceled"},
	"step.skipped":     {"step_finished", "skipped"},
	"step.not_started": {"step_finished", "not_started"},
	"step.moved":       {"step_finished", "moved"},
	"step.waiting":     {"limit_hit", "waiting"},
	"run.started":      {"run_started", "started"},
	"run.finished":     {"run_finished", "finished"},
	"run.not_started":  {"start_failed", "error"},
	"report.ready":     {"report_ready", "ready"},
	// These only say that a run looks different now, for those who watch it.
	"step.started":         {feedRunChanged, "running"},
	"step.folder_waiting":  {feedRunChanged, "running"},
	"step.folder_answered": {feedRunChanged, "running"},
	"step.retrying":        {feedRunChanged, "retrying"},
	"step.requeued":        {feedRunChanged, "queued"},
	"run.paused":           {feedRunChanged, "paused"},
	"run.resumed":          {feedRunChanged, "resumed"},
}

// stepFailures are the ends of a step that leave its prompt without an answer.
var stepFailures = []string{"failed", "skipped", "not_started"}

type feedEvent struct {
	seq                      uint64
	At                       time.Time
	Event, Run, Step, Status string
	RetryAt                  time.Time
	Counts                   map[string]int // the steps of a finished run by their end
	lines                    []string       // the last lines of a failed step; only night_look shows them
}

type eventFeed struct {
	mu      sync.Mutex
	boot    string
	last    uint64 // the sequence of the newest event; the first is 1
	ring    []feedEvent
	ended   map[job]bool    // the steps whose end was told and that did not begin again
	over    map[string]bool // the finished runs among them
	changed chan struct{}   // closed at the next event
}

func newEventFeed() *eventFeed {
	var boot [4]byte
	if _, err := rand.Read(boot[:]); err != nil {
		panic(err)
	}
	return &eventFeed{boot: hex.EncodeToString(boot[:]), ended: map[job]bool{}, over: map[string]bool{}, changed: make(chan struct{})}
}

// take adds a record, if it is one that sessions are told of.
func (f *eventFeed) take(r record) {
	kind, known := feedKinds[r.Event]
	if !known {
		return
	}
	e := feedEvent{At: r.Time, Event: kind.event, Run: r.Run, Step: r.Step, Status: kind.status}
	switch r.Event {
	case "step.waiting":
		e.RetryAt, _ = r.Data["retry_at"].(time.Time)
	case "step.failed":
		e.lines, _ = r.Data["last_lines"].([]string)
	case "run.not_started":
		if reason, ok := r.Data["reason"].(string); ok {
			e.Status = reason
		}
	case "run.finished":
		e.Counts = map[string]int{}
		for _, name := range []string{"done", "failed", "skipped", "canceled", "not_started", "moved"} {
			e.Counts[name], _ = r.Data[name].(int)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.once(&e)
	f.last++
	e.seq = f.last
	if len(f.ring) < feedKept {
		f.ring = append(f.ring, e)
	} else {
		f.ring[(e.seq-1)%feedKept] = e
	}
	close(f.changed)
	f.changed = make(chan struct{})
}

// once lets a step end once for each time it runs. One that was not started and
// is then skipped has a second record, which only says that the run changed.
func (f *eventFeed) once(e *feedEvent) {
	step := job{e.Run, e.Step}
	switch {
	case e.Event == "run_finished":
		f.over[e.Run] = true
	case e.Event == "run_started": // Steps of a finished run have no second record any more; another run can still go on.
		for ended := range f.ended {
			if f.over[ended.run] && ended.run != e.Run {
				delete(f.ended, ended)
			}
		}
		clear(f.over)
	case e.Event == "step_finished" && f.ended[step]:
		e.Event = feedRunChanged
	case e.Event == "step_finished":
		f.ended[step] = true
	case e.Event == feedRunChanged || e.Event == "limit_hit":
		delete(f.ended, step)
	}
}

// failure gives the last lines of the newest failure of a step, if the feed
// still has it. Secrets are hidden in them already.
func (f *eventFeed) failure(run, step string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for seq := f.last; seq > f.last-uint64(len(f.ring)); seq-- {
		if e := f.ring[(seq-1)%feedKept]; e.Run == run && e.Step == step && e.Status == "failed" {
			return e.lines
		}
	}
	return nil
}

// changes is closed at the next event. Take it before reading, or an event
// between the two is missed.
func (f *eventFeed) changes() <-chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.changed
}

func (f *eventFeed) cursor() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.at(f.last)
}

func (f *eventFeed) at(seq uint64) string { return f.boot + "-" + strconv.FormatUint(seq, 10) }

// feedFilter chooses events. Empty fields let everything through, but
// run_changed only when it is asked for by name.
type feedFilter struct {
	names             []string
	run, step, status string
}

func (f feedFilter) keeps(e feedEvent) bool {
	if f.run != "" && f.run != e.Run || f.step != "" && f.step != e.Step || f.status != "" && f.status != e.Status {
		return false
	}
	if len(f.names) == 0 {
		return e.Event != feedRunChanged
	}
	return slices.ContainsFunc(f.names, func(name string) bool { return feedNamed(name, e) })
}

func feedNamed(name string, e feedEvent) bool {
	switch name {
	case "step_done":
		return e.Event == "step_finished" && e.Status == "done"
	case "step_failed":
		return e.Event == "step_finished" && slices.Contains(stepFailures, e.Status)
	}
	return e.Event == name
}

type feedPage struct {
	events []feedEvent
	cursor string // the position after them, and after those that did not fit
	gap    bool   // events before the first one here may be missing
	more   bool
}

var errFeedCursor = errors.New("this cursor is not one that NightAgent gave")

// since gives the events after a cursor. One from before a restart is older
// than everything here, so all of this process is new to it.
func (f *eventFeed) since(cursor string, filter feedFilter, limit int) (feedPage, error) {
	boot, text, _ := strings.Cut(cursor, "-")
	after, err := strconv.ParseUint(text, 10, 64)
	if err != nil || len(boot) != 8 {
		return feedPage{}, errFeedCursor
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	page := feedPage{}
	if boot != f.boot {
		if _, err = hex.DecodeString(boot); err != nil {
			return feedPage{}, errFeedCursor
		}
		after, page.gap = 0, true
	}
	if after > f.last {
		return feedPage{}, errFeedCursor
	}
	if oldest := f.last - uint64(len(f.ring)); after < oldest {
		after, page.gap = oldest, true
	}
	for after < f.last {
		e := f.ring[after%feedKept]
		if filter.keeps(e) {
			if len(page.events) == limit {
				page.more = true
				break
			}
			page.events = append(page.events, e)
		}
		after++
	}
	page.cursor = f.at(after)
	return page, nil
}

// feedView is an event as a client gets it.
func feedView(e feedEvent) map[string]any {
	view := map[string]any{"event": e.Event, "time": e.At.UTC().Format(time.RFC3339), "status": e.Status}
	if e.Run != "" {
		view["run"] = e.Run
	}
	if e.Step != "" {
		view["step"] = e.Step
	}
	if !e.RetryAt.IsZero() {
		view["retry_at"] = e.RetryAt.UTC().Format(time.RFC3339)
	}
	for name, count := range e.Counts {
		if count > 0 {
			view[name] = count
		}
	}
	return view
}

// feedSentence is an event in words, for a channel or a hook. It is made of
// names and counts only.
func feedSentence(e feedEvent) string {
	switch e.Event {
	case "step_finished":
		return fmt.Sprintf("Step %s of run %s ended: %s.", e.Step, e.Run, statusLabel(e.Status))
	case "limit_hit":
		return fmt.Sprintf("Step %s of run %s waits for a usage limit.", e.Step, e.Run)
	case "run_started":
		return fmt.Sprintf("Run %s started.", e.Run)
	case "run_finished":
		var parts []string
		for _, name := range []string{"done", "failed", "skipped", "canceled", "not_started", "moved"} {
			if e.Counts[name] > 0 {
				parts = append(parts, fmt.Sprintf("%d %s", e.Counts[name], statusLabel(name)))
			}
		}
		if len(parts) == 0 {
			return fmt.Sprintf("Run %s finished.", e.Run)
		}
		return fmt.Sprintf("Run %s finished: %s.", e.Run, strings.Join(parts, ", "))
	case "start_failed":
		return "A run could not start: " + statusLabel(e.Status) + "."
	case "report_ready":
		return fmt.Sprintf("The report of step %s of run %s is ready.", e.Step, e.Run)
	}
	return e.Event + " " + e.Run
}
