package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

var scheduleStates = []string{"invalid", "disabled", "suspended", "blocked", "calculating", "waiting", "scheduled"}

// scheduleView is the live summary of one schedule. It never contains prompt or
// script text.
type scheduleView struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Revision      string         `json:"revision"`
	Enabled       bool           `json:"enabled"`
	Timezone      string         `json:"timezone"`
	Type          string         `json:"type"`
	Summary       string         `json:"summary"`
	Schedule      *scheduleRule  `json:"schedule"`
	State         string         `json:"state"`
	NextAt        *time.Time     `json:"next_at"`
	ActiveRun     *runReference  `json:"active_run"`
	LastRun       *runReference  `json:"last_run"`
	BlockingRunID string         `json:"blocking_run_id,omitempty"`
	Issue         *scheduleError `json:"issue"`
	// Project is the project that the front matter of prompt.md names. A schedule without one has no key.
	Project *scheduleProject `json:"project,omitempty"`
}

type scheduleProject struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// projectOf says which project the prompt names and what the list alone says against using it. It looks at no
// disk. The caller holds e.mu.
func (r *recurring) projectOf(o overrides) *scheduleProject {
	id, err := o.projectID()
	if err != nil || id == "" {
		return nil
	}
	p, problem := listedProject(r.e.s, r.e.projects.Projects, r.e.projectsFault, o)
	shown := &scheduleProject{ID: id, Name: p.Name}
	if problem != nil {
		shown.Problem = "The project cannot be used: " + strings.TrimSuffix(problem.text, ".") + "."
	}
	return shown
}

type runReference struct {
	ID           string     `json:"id"`
	Step         string     `json:"step"`
	Revision     string     `json:"revision"`
	Status       string     `json:"status"`
	ScheduledFor time.Time  `json:"scheduled_for"`
	Started      *time.Time `json:"started"`
}

func referTo(r *run) *runReference {
	if r == nil {
		return nil
	}
	p := r.Steps[0]
	return &runReference{ID: r.ID, Step: p.Name, Revision: r.Origin.Revision, Status: p.Status, ScheduledFor: r.Origin.ScheduledFor, Started: optionalTime(p.Started)}
}

// latestRuns finds the active and last finished run of every schedule in one pass.
type scheduleRuns struct{ active, last *run }

// workingUntil returns when the latest run stopped working, or now if it has not.
// A scheduled run has one step. Its end is exact, while the end of the run may
// only be recorded after a restart.
func (runs scheduleRuns) workingUntil(now time.Time) time.Time {
	switch {
	case runs.active != nil:
		return now
	case runs.last != nil:
		return runs.last.Steps[0].Finished
	}
	return time.Time{}
}

func (r *recurring) latestRuns() map[string]scheduleRuns {
	latest := map[string]scheduleRuns{}
	for _, run := range r.e.runs {
		if run.Origin == nil {
			continue
		}
		runs := latest[run.Origin.ScheduleID]
		if run.Finished.IsZero() {
			runs.active = run
		} else if runs.last == nil || run.Finished.After(runs.last.Finished) {
			runs.last = run
		}
		latest[run.Origin.ScheduleID] = runs
	}
	return latest
}

// visible returns a schedule whose folder exists. Retired ones stay hidden.
func (r *recurring) visible(id string) *scheduleItem {
	if item := r.items[id]; item != nil && item.definition.Revision != "" {
		return item
	}
	return nil
}

func (r *recurring) view(item *scheduleItem, latest map[string]scheduleRuns, now time.Time) scheduleView {
	d := item.definition
	runs := latest[d.ID]
	state, issue := r.state(item, now)
	view := scheduleView{
		ID: d.ID, Name: d.Settings.Name, Revision: d.Revision, Enabled: d.Settings.Enabled, Timezone: d.Settings.Timezone,
		Type: d.Settings.Schedule.Type, Summary: d.Settings.Schedule.summary(), State: state, Issue: issue,
		NextAt: r.nextAt(item), ActiveRun: referTo(runs.active), LastRun: referTo(runs.last),
	}
	if view.Name == "" {
		view.Name = d.ID
	}
	view.Schedule = shownRule(d.Settings.Schedule)
	view.Project = r.projectOf(d.Options)
	if owner := r.e.slotOwner(); state == "waiting" && owner != nil && owner != runs.active {
		view.BlockingRunID = owner.ID
	}
	return view
}

// shownRule returns a copy of the rule, or nil when settings.json gave none.
func shownRule(rule scheduleRule) *scheduleRule {
	if rule.Type == "" {
		return nil
	}
	shown := rule
	shown.Days = slices.Clone(rule.Days)
	return &shown
}

// nextAt is the next date that a schedule runs. A missing one has none.
func (r *recurring) nextAt(item *scheduleItem) *time.Time {
	if item.missing {
		return nil
	}
	return optionalTime(item.record.Next)
}

// errSchedulesAway says that a schedule is missing since the start.
func errSchedulesAway() *scheduleError {
	return newScheduleError(http.StatusServiceUnavailable, "storage_unavailable", schedulesAway)
}

// errSchedulesElsewhere says that the scheduled folder is not the one that was opened.
func errSchedulesElsewhere() *scheduleError {
	issue := newScheduleError(http.StatusServiceUnavailable, "storage_unavailable", schedulesElsewhere)
	issue.Retryable = true
	return issue
}

// issue is what stops all schedules, or nil. The caller holds e.mu.
func (r *recurring) issue() *scheduleError {
	switch {
	case r.outage != nil:
		return r.outage
	case r.away:
		return errSchedulesAway()
	}
	return nil
}

// state picks the first state that applies, in the order of scheduleStates.
func (r *recurring) state(item *scheduleItem, now time.Time) (string, *scheduleError) {
	d, record := item.definition, item.record
	switch {
	case item.missing:
		return "blocked", errSchedulesAway()
	case d.Issue != nil:
		return "invalid", d.Issue
	case d.Settings.Version == 0 && r.outage != nil: // Known from an earlier run, and not read while the folder fails.
		return "suspended", r.outage
	case d.Settings.Version == 0: // Known from an earlier run, but not read yet.
		return "calculating", nil
	case !d.Settings.Enabled:
		return "disabled", nil
	case !r.e.s.flag("recurring", "enabled"):
		return "suspended", newScheduleError(http.StatusConflict, "scheduling_disabled", "Automatic scheduling is off.")
	case r.outage != nil:
		return "suspended", r.outage
	case item.damaged != nil:
		return "blocked", item.damaged
	case !r.armed(d):
		return "blocked", errScriptsDisabled()
	case record.Issue != nil:
		return "blocked", record.Issue
	case record.Next.IsZero():
		return "calculating", nil
	case record.due(now):
		return "waiting", nil
	}
	return "scheduled", nil
}

func (r *recurring) handleStatus(_ http.ResponseWriter, _ *http.Request, id string) (any, error) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	item := r.visible(id)
	if item == nil {
		return nil, notFound()
	}
	return r.view(item, r.latestRuns(), time.Now()), nil
}

func (r *recurring) handleList(_ http.ResponseWriter, req *http.Request, _ string) (any, error) {
	query := req.URL.Query()
	search, state, ruleType := query.Get("q"), query.Get("state"), query.Get("type")
	if state != "" && state != "problem" && !slices.Contains(scheduleStates, state) {
		return nil, invalidRequest("Unknown state.")
	}
	if _, known := ruleFields[ruleType]; ruleType != "" && !known {
		return nil, invalidRequest("Unknown type.")
	}
	now := time.Now()
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	views := []scheduleView{}
	for _, view := range r.views(now) {
		if matchesText(search, view.ID, view.Name) && (ruleType == "" || view.Type == ruleType) &&
			(state == "" || view.State == state || state == "problem" && view.hasProblem()) {
			views = append(views, view)
		}
	}
	items, next, err := page(views, func(v scheduleView) string { return fmt.Sprint(v.ID, v.NextAt) }, query)
	if err != nil {
		return nil, err
	}
	return map[string]any{"server_time": now.UTC(), "capabilities": r.capabilities(), "items": items, "next_cursor": next}, nil
}

// views returns every schedule, the next due first and undated ones last.
func (r *recurring) views(now time.Time) []scheduleView {
	latest := r.latestRuns()
	var views []scheduleView
	for id := range r.items {
		if item := r.visible(id); item != nil {
			views = append(views, r.view(item, latest, now))
		}
	}
	slices.SortFunc(views, func(a, b scheduleView) int {
		switch {
		case a.NextAt != nil && b.NextAt != nil && !a.NextAt.Equal(*b.NextAt):
			return a.NextAt.Compare(*b.NextAt)
		case a.NextAt != nil && b.NextAt == nil:
			return -1
		case a.NextAt == nil && b.NextAt != nil:
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return views
}

func (v scheduleView) hasProblem() bool { return v.State == "invalid" || v.State == "blocked" }

func (r *recurring) capabilities() map[string]any {
	s := r.e.s
	return map[string]any{
		"enabled": s.flag("recurring", "enabled"), "scripts_enabled": s.flag("recurring", "scripts_enabled"),
		"service_timezone": s.str("schedule", "timezone"), "default_time": s.firstStart(),
		"scan_interval": s.str("recurring", "scan_interval"), "last_scan_at": optionalTime(r.lastScan),
		"scan_issues": append([]scanIssue{}, r.scanIssues...), "issue": r.issue(),
	}
}

type historyEntry struct {
	ID             string     `json:"id"`
	Step           string     `json:"step"`
	Revision       string     `json:"revision"`
	ScheduledFor   time.Time  `json:"scheduled_for"`
	Timezone       string     `json:"timezone"`
	ScheduledLocal string     `json:"scheduled_local"`
	Summary        string     `json:"summary"`
	Started        *time.Time `json:"started"`
	Finished       *time.Time `json:"finished"`
	Status         string     `json:"status"`
	Attempts       int        `json:"attempts"`
	Report         string     `json:"report"`
}

// handleHistory also serves retired schedules, as long as their runs remain.
func (r *recurring) handleHistory(_ http.ResponseWriter, req *http.Request, id string) (any, error) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	entries := []historyEntry{}
	for _, run := range r.e.runs {
		if run.Origin == nil || run.Origin.ScheduleID != id {
			continue
		}
		o, p := run.Origin, run.Steps[0]
		entries = append(entries, historyEntry{
			ID: run.ID, Step: p.Name, Revision: o.Revision, ScheduledFor: o.ScheduledFor, Timezone: o.Timezone, ScheduledLocal: o.ScheduledLocal,
			Summary: o.Summary, Started: optionalTime(p.Started), Finished: optionalTime(p.Finished), Status: p.Status, Attempts: p.Attempts, Report: p.Report,
		})
	}
	if len(entries) == 0 && r.visible(id) == nil {
		return nil, notFound()
	}
	slices.SortFunc(entries, func(a, b historyEntry) int {
		if order := b.ScheduledFor.Compare(a.ScheduledFor); order != 0 {
			return order
		}
		return strings.Compare(b.ID, a.ID)
	})
	items, next, err := page(entries, func(entry historyEntry) string { return entry.ID }, req.URL.Query())
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "next_cursor": next}, nil
}

// recurringOverview is the compact part of GET /api/status. The caller holds mu.
func (e *engine) recurringOverview(now time.Time) map[string]any {
	overview := map[string]any{"enabled": false, "next_at": nil, "waiting_count": 0, "problem_count": 0, "pending_inbox_at": nil, "issue": nil}
	if inbox := e.unfinishedInbox(); inbox != nil && inbox != e.slotOwner() {
		overview["pending_inbox_at"] = inbox.Started
	}
	if e.recurring == nil {
		if e.s.flag("recurring", "enabled") {
			overview["issue"] = errNotRunning()
		}
		return overview
	}
	waiting, problems := 0, 0
	var next *time.Time
	for _, item := range e.recurring.items {
		if item.definition.Revision == "" {
			continue
		}
		state, _ := e.recurring.state(item, now)
		switch state {
		case "waiting":
			waiting++
		case "invalid", "blocked":
			problems++
		}
		if due := e.recurring.nextAt(item); due != nil && (next == nil || due.Before(*next)) {
			next = due
		}
	}
	overview["enabled"], overview["waiting_count"], overview["problem_count"] = e.s.flag("recurring", "enabled"), waiting, problems
	overview["next_at"], overview["issue"] = next, e.recurring.issue()
	return overview
}
