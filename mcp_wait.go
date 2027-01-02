package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// night_wait: a call that returns when something happened. Any client can use
// it. One that shows progress may wait for hours; for the others it returns
// before they give the call up.

const (
	waitSeconds      = 45    // the default, and the most for a client without progress
	waitMostSeconds  = 14400 // 4 hours
	waitEventsAtOnce = 20
)

type waitArgs struct {
	Events  []string `json:"events"`
	Run     string   `json:"run"`
	Step    string   `json:"step"`
	Status  string   `json:"status"`
	Cursor  string   `json:"cursor"`
	Seconds int      `json:"seconds"`
}

func (a waitArgs) filter() feedFilter {
	return feedFilter{names: a.Events, run: a.Run, step: a.Step, status: a.Status}
}

// feedStatuses are the states that an event can have, for the filters.
var feedStatuses = []string{"done", "failed", "canceled", "skipped", "not_started", "moved"}

var waitTool = &mcpTool{
	name: "night_wait", title: "Wait for NightAgent",
	about: `Return when a step, report or run finishes, instead of asking night_look again and again. Give run (and step) to wait for one; without them any event counts. events: step_finished (any end), step_done, step_failed, limit_hit, run_started, run_finished, start_failed, report_ready. Returns at once if it already happened. Pass the returned cursor next time, so that nothing is missed. timed_out only means: nothing yet, call again. Set seconds high for a long wait in the background. Changes nothing.`,
	args: map[string]any{
		"events":  listArg("Default: every event", len(feedNames), choiceArg("", feedNames...)),
		"run":     textArg(`Run ID, or "latest"`),
		"step":    textArg("Step name of that run"),
		"status":  choiceArg("Only step_finished with this end", feedStatuses...),
		"cursor":  textArg("cursor of an earlier result: go on from there"),
		"seconds": numberArg("Longest wait. Default 45. Over 45 needs a client that shows progress", 0, waitMostSeconds),
	},
	hints: map[string]any{"readOnlyHint": true, "openWorldHint": false},
	run: func(c *mcpCall, raw json.RawMessage) (any, error) {
		args := waitArgs{Seconds: waitSeconds}
		if err := json.Unmarshal(raw, &args); err != nil {
			return nil, badArgument("The arguments could not be read.")
		}
		return c.wait(args)
	},
}

// wait returns the events after the cursor, or what is waited for as it is now
// when it ended before, or that the time is up.
func (c *mcpCall) wait(args waitArgs) (any, error) {
	at := args.Cursor
	if at == "" { // Before the state is read, so that nothing between the two is lost.
		at = events.feed.cursor()
	}
	if err := c.e.waitTarget(&args); err != nil {
		return nil, err
	}
	most, note := args.Seconds, ""
	patient := c.accepts && len(c.req.progress) > 0
	if !patient && most > waitSeconds {
		most, note = waitSeconds, fmt.Sprintf("This client asked for no progress, so one call waits %d seconds at most. Call again with this cursor.", waitSeconds)
	}
	if most > 0 {
		c.stream()
	}
	began := time.Now()
	over := time.NewTimer(time.Duration(most) * time.Second)
	defer over.Stop()
	alive := time.NewTicker(mcpHeartbeat)
	defer alive.Stop()
	for {
		changed := events.feed.changes()
		result, err := c.e.waited(args, at)
		if err != nil || result != nil {
			return result, err
		}
		page, err := events.feed.since(at, args.filter(), 1)
		if err != nil {
			return nil, err
		}
		if len(page.events) == 0 {
			at = page.cursor
		}
		select {
		case <-changed:
		case <-c.ctx.Done():
			return nil, nil
		case <-alive.C:
			if err = c.progress(c.e.waitMessage(time.Since(began))); err != nil {
				return nil, err
			}
		case <-over.C:
			if result, err = c.e.waited(args, at); err != nil || result != nil {
				return result, err
			}
			late := map[string]any{"timed_out": true, "cursor": at}
			if note != "" {
				late["note"] = note
			}
			if active := c.e.activeRun(); active != nil {
				late["active"] = active
			}
			return late, nil
		}
	}
}

// waitTarget turns the run and the step that a caller named into their IDs.
func (e *engine) waitTarget(args *waitArgs) error {
	if args.Run == "" {
		if args.Step != "" {
			return badArgument(`step needs run. Give the run ID, or "latest".`)
		}
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if args.Step == "" {
		r, err := e.lookedUpRun(args.Run)
		if err == nil {
			args.Run = r.ID
		}
		return err
	}
	r, p, err := e.lookedUpStep(args.Run, args.Step)
	if err == nil {
		args.Run, args.Step = r.ID, p.Name
	}
	return err
}

// waited is the result of a wait, or nil while there is none. An event may come
// between reading the feed and the state, so the feed is read once more.
func (e *engine) waited(args waitArgs, at string) (any, error) {
	for range 2 {
		page, err := events.feed.since(at, args.filter(), waitEventsAtOnce)
		if err != nil {
			return nil, toolFail("bad_cursor", "Call night_wait without cursor.", "%s.", err.Error())
		}
		if len(page.events) > 0 || page.gap {
			return waitedEvents(e, args, page), nil
		}
		now := e.settled(args)
		if now == nil {
			return nil, nil
		}
		if page, err = events.feed.since(at, args.filter(), 1); err != nil {
			return nil, err
		} else if len(page.events) == 0 {
			return map[string]any{"now": now, "cursor": page.cursor}, nil
		}
	}
	return nil, nil
}

func waitedEvents(e *engine, args waitArgs, page feedPage) map[string]any {
	views := make([]map[string]any, 0, len(page.events))
	for _, event := range page.events {
		views = append(views, feedView(event))
	}
	result := map[string]any{"events": views, "cursor": page.cursor}
	if page.more {
		result["more"] = true
	}
	if page.gap {
		result["gap"] = true
		result["note"] = "NightAgent restarted or too much happened since that cursor, so events may be missing. Look at the present state."
		if now := e.settled(args); now != nil {
			result["now"] = now
		}
	}
	return result
}

// settled is the present state of a run or a step from which no more events of
// the kind will come: it ended, and with it whatever else was waited for. While
// one may still come, and without a run, it is nil.
func (e *engine) settled(args waitArgs) any {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(args.Run)
	if r == nil {
		return nil
	}
	only := func(name string) bool { return len(args.Events) == 1 && args.Events[0] == name }
	// A report comes after the end. It is waited for when nothing else that was
	// asked for is true already.
	reported := func(p *step) bool {
		if p.Report != "queued" && p.Report != "generating" || !slices.Contains(args.Events, "report_ready") {
			return true
		}
		return slices.ContainsFunc(args.Events, func(name string) bool {
			return name != "report_ready" && feedNamed(name, feedEvent{Event: "step_finished", Status: stepState(p.Status)})
		})
	}
	if args.Step != "" {
		p := r.getStep(args.Step)
		if p == nil || !terminal(p.Status) || !reported(p) {
			return nil
		}
		view := stepLookOf(p)
		view.Run = r.ID
		return view
	}
	if only("run_started") { // It has an ID, so it did.
		return e.runLookOf(r)
	}
	if r.Finished.IsZero() || !slices.Contains(args.Events, "run_finished") && slices.ContainsFunc(r.Steps, func(p *step) bool { return !reported(p) }) {
		return nil
	}
	return e.runLookOf(r)
}

func (e *engine) activeRun() any {
	e.mu.Lock()
	defer e.mu.Unlock()
	if owner := e.slotOwner(); owner != nil {
		return e.runLookOf(owner)
	}
	return nil
}

func (e *engine) waitMessage(passed time.Duration) string {
	text := fmt.Sprintf("Waiting for %s.", humanDuration(passed.Round(time.Second)))
	view, active := e.activeRun().(runLook)
	if !active {
		return text + " No run is active."
	}
	var parts []string
	for _, state := range []string{"done", "running", "waiting", "queued", "failed"} {
		if view.Counts[state] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", view.Counts[state], state))
		}
	}
	return fmt.Sprintf("%s Run %s: %s.", text, view.Run, strings.Join(parts, ", "))
}
