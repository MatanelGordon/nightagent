package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// night_look: one thing of NightAgent at a time, in few words. The views have
// their own fields, so that nothing new of a run or a source gets out by itself.

const (
	lookChars    = 8000
	lookMaxChars = 32_000
)

type lookKind struct {
	name string
	args []string
}

// lookKinds are what night_look shows, with the arguments that fit each.
var lookKinds = []lookKind{
	{"status", nil},
	{"runs", []string{"limit", "cursor"}},
	{"run", []string{"run"}},
	{"step", []string{"run", "step"}},
	{"queue", nil},
	{"sources", nil},
	{"waiting", []string{"source"}},
	{"history", []string{"run", "query", "status", "limit", "cursor"}},
	{"prompt", []string{"run", "step", "entry", "source", "file", "offset", "max_chars"}},
	{"answer", []string{"run", "step", "offset", "max_chars"}},
	{"report", []string{"run", "step", "offset", "max_chars"}},
}

func lookNames() []string {
	names := make([]string, 0, len(lookKinds))
	for _, kind := range lookKinds {
		names = append(names, kind.name)
	}
	return names
}

type lookArgs struct {
	What     string `json:"what"`
	Run      string `json:"run"`
	Step     string `json:"step"`
	Entry    string `json:"entry"`
	Source   string `json:"source"`
	File     string `json:"file"`
	Query    string `json:"query"`
	Status   string `json:"status"`
	Limit    int    `json:"limit"`
	Cursor   string `json:"cursor"`
	Offset   int    `json:"offset"`
	MaxChars int    `json:"max_chars"`
}

var lookTool = &mcpTool{
	name: "night_look", title: "Look at NightAgent",
	about: `Read one thing. status: the active run, the queue, whether or when the working hours are open. runs, run, step: progress and results; a failed step says why; waits_for lane: no lane is free; project: another prompt works in the same project folder, behind says which; folder: it runs, but its output folder does not answer. queue: the chain, and when each prompt starts. sources, waiting: where prompts wait. history: search past prompts. prompt, answer, report: a text, paged with offset. run may be "latest". Changes nothing.`,
	args: map[string]any{
		"what":      choiceArg("Default: status", lookNames()...),
		"run":       textArg(`Run ID, or "latest"`),
		"step":      textArg("Step name of that run"),
		"entry":     textArg("Entry ID, for a prompt of the chain"),
		"source":    textArg(`Source ID, for waiting or prompt. Default: "default", the inbox`),
		"file":      textArg("File in that source, for prompt"),
		"query":     textArg("Text to search in history"),
		"status":    choiceArg("Only history with this state", append(slices.Clone(historyStatuses), "waiting")...),
		"limit":     numberArg("Items in a list. Default: 10", 1, 50),
		"cursor":    textArg("next_cursor of the previous list"),
		"offset":    numberArg("Character to start a text at", 0, 100_000_000),
		"max_chars": numberArg("Characters of a text. Default: 8000", 1, lookMaxChars),
	},
	hints: map[string]any{"readOnlyHint": true, "openWorldHint": false},
	run: func(c *mcpCall, raw json.RawMessage) (any, error) {
		args, err := lookArgsOf(raw)
		if err != nil {
			return nil, err
		}
		return c.e.look(c.ctx, args)
	},
}

func lookArgsOf(raw json.RawMessage) (lookArgs, error) {
	args := lookArgs{What: "status", Limit: 10, MaxChars: lookChars}
	if err := json.Unmarshal(raw, &args); err != nil {
		return args, badArgument("The arguments could not be read.")
	}
	at := slices.IndexFunc(lookKinds, func(kind lookKind) bool { return kind.name == args.What })
	return args, onlyArgs(raw, "what", args.What, lookKinds[at].args)
}

func keysOfRaw(values map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func (e *engine) look(ctx context.Context, args lookArgs) (any, error) {
	switch args.What {
	case "runs":
		return e.lookRuns(args)
	case "run":
		return e.lookRun(args.Run)
	case "step":
		return e.lookStep(args.Run, args.Step)
	case "queue":
		return e.lookQueue(), nil
	case "sources":
		return e.lookSources(), nil
	case "waiting":
		return e.lookWaiting(ctx, args.Source)
	case "history":
		return e.lookHistory(args)
	case "prompt":
		return e.lookPrompt(ctx, args)
	case "answer", "report":
		return e.lookText(args)
	}
	return e.lookStatus(ctx), nil
}

type runLook struct {
	Run      string         `json:"run"`
	State    string         `json:"state"`
	Trigger  string         `json:"trigger,omitempty"`
	Schedule string         `json:"schedule,omitempty"`
	Started  *time.Time     `json:"started,omitempty"`
	Finished *time.Time     `json:"finished,omitempty"`
	Counts   map[string]int `json:"counts"`
	Steps    []stepLook     `json:"steps,omitempty"`
	Cursor   string         `json:"cursor,omitempty"`
}

type stepLook struct {
	Run      string     `json:"run,omitempty"`
	Step     string     `json:"step"`
	State    string     `json:"state"`
	After    []string   `json:"after,omitempty"`
	Attempts int        `json:"attempts,omitempty"`
	Started  *time.Time `json:"started,omitempty"`
	Finished *time.Time `json:"finished,omitempty"`
	RetryAt  *time.Time `json:"retry_at,omitempty"`
	Report   string     `json:"report,omitempty"`
	Why      string     `json:"why,omitempty"`
	Lines    []string   `json:"last_lines,omitempty"`
	Branch   string     `json:"branch,omitempty"`
	Answer   bool       `json:"has_answer,omitempty"`
	Cursor   string     `json:"cursor,omitempty"`
	// RequiresSuccess says that it runs only if every step it waits for succeeded.
	RequiresSuccess bool `json:"requires_success,omitempty"`
	// WaitsFor is "lane" when only a free lane is missing for it to start,
	// "project" when the step in Behind works in the folder of its project, and
	// "folder" while it is at work but its output folder does not answer.
	WaitsFor string      `json:"waits_for,omitempty"`
	Behind   *folderStep `json:"behind,omitempty"`
}

// stepState names a state as the tools do.
func stepState(status string) string {
	if status == "waiting_for_budget" {
		return "waiting"
	}
	return status
}

// runLookOf is a run without its steps. The caller holds e.mu.
func (e *engine) runLookOf(r *run) runLook {
	view := runLook{Run: r.ID, State: "running", Trigger: r.Trigger, Started: optionalTime(r.Started), Finished: optionalTime(r.Finished), Counts: map[string]int{}}
	if r.Origin != nil {
		view.Schedule = r.Origin.ScheduleID
	}
	switch {
	case !r.Finished.IsZero():
		view.State = "finished"
	case r.Paused:
		view.State = "paused"
	case e.slotOwner() != r:
		view.State = "behind another run"
	}
	for _, p := range r.Steps {
		view.Counts[stepState(p.Status)]++
	}
	return view
}

// stepLookOf is a step in few words. The caller holds e.mu.
func stepLookOf(p *step) stepLook {
	view := stepLook{Step: p.Name, State: stepState(p.Status), After: p.After, Attempts: p.Attempts, Started: optionalTime(p.Started), Finished: optionalTime(p.Finished), Report: p.Report, RequiresSuccess: p.requiresSuccess()}
	if !terminal(p.Status) {
		view.RetryAt = optionalTime(p.Next)
	}
	if slices.Contains(stepFailures, p.Status) || p.Status == "retrying" || p.Status == "waiting_for_budget" {
		view.Why = stepWhy(p)
	}
	return view
}

// stepWhy is the note of the end of a step, or of its last attempt. Notes of its report come later and
// say nothing about it.
func stepWhy(p *step) string {
	for i := len(p.Events) - 1; i >= 0; i-- {
		if p.Events[i].Status == p.Status {
			return cutText(events.scrubber().text(p.Events[i].Note), 600)
		}
	}
	return ""
}

func (e *engine) lookStatus(ctx context.Context) map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	view := map[string]any{"healthy": e.fault == nil && e.queueFault == nil, "now": now.In(e.s.zone).Format(time.RFC3339), "queue": len(e.queue.Entries), "hours": hoursView(e.s, now), "cursor": events.feed.cursor()}
	if owner := e.slotOwner(); owner != nil {
		view["active"] = e.runLookOf(owner)
	}
	for _, r := range e.runs {
		if !r.Finished.IsZero() {
			view["last"] = e.runLookOf(r)
			break
		}
	}
	if next := e.s.next(now); !next.IsZero() {
		view["next_start"] = next.Format(time.RFC3339)
	}
	if start := e.startView(ctx); start.OK {
		view["start"] = "possible"
	} else {
		view["start"] = start.Code
	}
	return view
}

func (e *engine) lookRuns(args lookArgs) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	chosen, next, err := page(e.runs, func(r *run) string { return r.ID }, pageQuery(args))
	if err != nil {
		return nil, err
	}
	list := make([]runLook, 0, len(chosen))
	for _, r := range chosen {
		list = append(list, e.runLookOf(r))
	}
	return withNext(map[string]any{"runs": list}, next), nil
}

func pageQuery(args lookArgs) url.Values {
	query := url.Values{"limit": {strconv.Itoa(args.Limit)}}
	if args.Cursor != "" {
		query.Set("cursor", args.Cursor)
	}
	return query
}

func withNext(view map[string]any, next *string) map[string]any {
	if next != nil {
		view["next_cursor"] = *next
	}
	return view
}

// lookedUpRun finds a run by its ID or as "latest". The caller holds e.mu.
func (e *engine) lookedUpRun(id string) (*run, error) {
	if id == "" {
		return nil, badArgument(`run is missing. Give a run ID, or "latest".`)
	}
	if id == "latest" && len(e.runs) > 0 {
		return e.runs[0], nil
	}
	if r := e.getRun(id); r != nil {
		return r, nil
	}
	return nil, toolFail("not_found", "Call night_look what=runs.", "There is no run %q.", id)
}

// lookedUpStep finds a step by its name, also without .md. The caller holds e.mu.
func (e *engine) lookedUpStep(runID, name string) (*run, *step, error) {
	r, err := e.lookedUpRun(runID)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, 0, len(r.Steps))
	if p := r.getStep(name); p != nil {
		return r, p, nil
	}
	if p := r.getStep(name + ".md"); p != nil {
		return r, p, nil
	}
	for _, p := range r.Steps {
		names = append(names, p.Name)
	}
	if len(r.Steps) == 1 && name == "" {
		return r, r.Steps[0], nil
	}
	listed := strings.Join(names[:min(len(names), 20)], ", ")
	if name == "" {
		return nil, nil, badArgument("step is missing. Run %s has %s.", r.ID, listed)
	}
	return nil, nil, toolFail("not_found", "Use one of these names.", "Run %s has no step %q. It has %s.", r.ID, name, listed)
}

func (e *engine) lookRun(id string) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.lookedUpRun(id)
	if err != nil {
		return nil, err
	}
	view := e.runLookOf(r)
	view.Cursor = events.feed.cursor()
	waits := e.waitWords(r)
	for _, p := range r.Steps {
		item := stepLookOf(p)
		item.WaitsFor, item.Behind = waits[p.Name].WaitsFor, waits[p.Name].Behind
		view.Steps = append(view.Steps, item)
	}
	return view, nil
}

func (e *engine) lookStep(runID, name string) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, p, err := e.lookedUpStep(runID, name)
	if err != nil {
		return nil, err
	}
	view := stepLookOf(p)
	view.Run, view.Branch, view.Cursor = r.ID, p.Branch, events.feed.cursor()
	view.Answer = terminal(p.Status) && p.Attempts > 0
	wait := e.waitWords(r)[p.Name]
	view.WaitsFor, view.Behind = wait.WaitsFor, wait.Behind
	if p.Status == "failed" {
		view.Lines = events.feed.failure(r.ID, p.Name)
	}
	return view, nil
}

type entryLook struct {
	Entry  string    `json:"entry"`
	Label  string    `json:"label"`
	Name   string    `json:"name"`
	Title  string    `json:"title,omitempty"`
	After  []string  `json:"after,omitempty"`
	Source string    `json:"source,omitempty"`
	Files  int       `json:"files,omitempty"`
	Added  time.Time `json:"added"`
	When   queueWhen `json:"when"`
	// RequiresSuccess says that it runs only if every step it waits for succeeded.
	RequiresSuccess bool `json:"requires_success,omitempty"`
}

// queueLook takes e.mu, for when each prompt starts.
func (e *engine) queueLook(s *settings, q *queueState) []entryLook {
	views := e.queueEntryViews(s, q)
	labels := map[string]string{}
	for _, view := range views {
		labels[view.ID] = view.Label
	}
	list := make([]entryLook, 0, len(views))
	for _, view := range views {
		item := entryLook{Entry: view.ID, Label: view.Label, Name: view.Name, Title: view.Title, Source: view.Source, Added: view.Added, When: view.When, RequiresSuccess: view.RequiresSuccess}
		for _, id := range view.After {
			item.After = append(item.After, labels[id])
		}
		if view.Files != nil {
			item.Files = view.Files.Count
		}
		list = append(list, item)
	}
	return list
}

func (e *engine) lookQueue() map[string]any {
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	named := []string{}
	for _, src := range e.currentSources().list {
		if config := src.Config(); config.Enabled && config.ScheduleByName {
			named = append(named, config.ID)
		}
	}
	e.mu.Unlock()
	view := map[string]any{"entries": e.queueLook(s, q)}
	if len(named) > 0 {
		view["also_taken"] = "A start also takes the waiting files of these sources that are named for it: " + strings.Join(named, ", ")
	}
	return view
}

func (e *engine) lookSources() map[string]any {
	type sourceLook struct {
		Source  string `json:"source"`
		Name    string `json:"name,omitempty"`
		Kind    string `json:"kind"`
		Enabled bool   `json:"enabled"`
		ByName  bool   `json:"taken_by_name"`
		Problem bool   `json:"problem,omitempty"`
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	list := []sourceLook{}
	for _, config := range e.s.sourceList() {
		state := e.sourceStates[config.ID]
		list = append(list, sourceLook{Source: config.ID, Name: config.Name, Kind: config.Kind, Enabled: config.Enabled, ByName: config.ScheduleByName, Problem: state.LastReadFailed})
	}
	return map[string]any{"sources": list}
}

type waitingLook struct {
	File     string    `json:"file"`
	Title    string    `json:"title,omitempty"`
	Bytes    int64     `json:"bytes"`
	Modified time.Time `json:"modified"`
	Queued   bool      `json:"queued,omitempty"`
	Files    int       `json:"files,omitempty"`
	Issue    string    `json:"issue,omitempty"`
}

func (e *engine) lookWaiting(ctx context.Context, source string) (any, error) {
	items, err := e.waitingFiles(ctx, source)
	if err != nil {
		return nil, queueSourceError(err)
	}
	const most = 100
	list := make([]waitingLook, 0, len(items))
	for _, item := range items[:min(len(items), most)] {
		view := waitingLook{File: item.Name, Title: item.Title, Bytes: item.Bytes, Modified: item.Modified, Queued: item.Queued, Issue: item.Issue}
		view.Files, _ = item.Files["count"].(int)
		if view.Issue == "" {
			view.Issue = item.FilesIssue
		}
		list = append(list, view)
	}
	if source == "" {
		source = defaultSourceID
	}
	view := map[string]any{"source": source, "files": list}
	if len(items) > most {
		view["not_shown"] = len(items) - most
	}
	return view, nil
}

type pastLook struct {
	Run      string     `json:"run"`
	Step     string     `json:"step"`
	State    string     `json:"state"`
	Title    string     `json:"title,omitempty"`
	Finished *time.Time `json:"finished,omitempty"`
	Source   string     `json:"source,omitempty"`
	Kept     bool       `json:"prompt_kept"`
}

func (e *engine) lookHistory(args lookArgs) (any, error) {
	query := pageQuery(args)
	for name, value := range map[string]string{"q": args.Query, "run": args.Run, "status": args.Status} {
		if value != "" {
			query.Set(name, value)
		}
	}
	if args.Status == "waiting" {
		query.Set("status", "waiting_for_budget")
	}
	if args.Run == "latest" {
		e.mu.Lock()
		if len(e.runs) > 0 {
			query.Set("run", e.runs[0].ID)
		}
		e.mu.Unlock()
	}
	answer, err := e.historyList(nil, &http.Request{URL: &url.URL{RawQuery: query.Encode()}}, historyRef{})
	if err != nil {
		return nil, err
	}
	found := answer.(map[string]any)
	list := []pastLook{}
	for _, item := range found["items"].([]pastPrompt) {
		list = append(list, pastLook{Run: item.Run, Step: item.Step, State: stepState(item.Status), Title: item.Title, Finished: item.Finished, Source: item.Source, Kept: item.Prompt == "kept"})
	}
	next, _ := found["next_cursor"].(*string)
	return withNext(map[string]any{"prompts": list}, next), nil
}
