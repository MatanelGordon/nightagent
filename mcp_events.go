package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

// The two ways a client is told of events outside a tool call. events/* is the
// extension io.modelcontextprotocol/events (SEP-3415), by which Claude Code
// subscribes a running session. subscriptions/listen of 2026-07-28 only says
// that a resource changed.

const (
	mcpEventsExtension = "io.modelcontextprotocol/events"
	eventsPollEvery    = 15 * time.Second
	eventsPageMost     = 200
	subscribedMost     = 50 // resources of one subscriptions/listen
)

var eventAbout = map[string]string{
	"step_finished": "A step of a run ended in any way. status is done, failed, canceled, skipped, not_started, or moved when the working hours closed before it began and it went back to the chain",
	"step_done":     "A step is done, so its answer can be read. Its report comes later",
	"step_failed":   "A step failed for good, or was left out because of a failure or the time",
	"limit_hit":     "A step hit a usage limit and waits. retry_at says until when",
	"run_started":   "A run began",
	"run_finished":  "All steps of a run ended. The event counts them by their end",
	"start_failed":  "A run could not start. status is the reason",
	"report_ready":  "The report of a step can be read",
}

// eventArgs are the filters of a subscription to one kind of event.
func eventArgs(name string) map[string]any {
	properties := map[string]any{}
	if name != "start_failed" && name != "run_started" {
		properties["run"] = textArg("Only this run ID")
	}
	if name != "start_failed" && name != "run_started" && name != "run_finished" {
		properties["step"] = textArg("Only this step name")
	}
	if name == "step_finished" {
		properties["status"] = choiceArg("Only this end", feedStatuses...)
	}
	return map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
}

func eventPayload() map[string]any {
	text := map[string]any{"type": "string"}
	count := map[string]any{"type": "integer"}
	return map[string]any{"type": "object", "required": []string{"event", "time", "status"}, "properties": map[string]any{
		"event": text, "time": text, "status": text, "run": text, "step": text, "retry_at": text,
		"done": count, "failed": count, "skipped": count, "canceled": count, "not_started": count, "moved": count,
	}}
}

func eventTypes() []map[string]any {
	list := make([]map[string]any, 0, len(feedNames))
	for _, name := range feedNames {
		list = append(list, map[string]any{"name": name, "description": eventAbout[name], "delivery": []string{"poll", "push"}, "inputSchema": eventArgs(name), "payloadSchema": eventPayload()})
	}
	return list
}

type eventsParams struct {
	Name        string          `json:"name"`
	Arguments   json.RawMessage `json:"arguments"`
	Cursor      *string         `json:"cursor"`
	MaxAgeMs    *int64          `json:"maxAgeMs"`
	MaxEvents   *int            `json:"maxEvents"`
	HeartbeatMs *int64          `json:"heartbeatMs"`
}

// eventsAsked reads what a client subscribes to.
func (c *mcpCall) eventsAsked() (eventsParams, feedFilter, error) {
	var params eventsParams
	if err := json.Unmarshal(c.req.Params, &params); err != nil {
		return params, feedFilter{}, mcpFail(http.StatusBadRequest, mcpInvalidParams, "The params of %s could not be read.", c.req.Method)
	}
	if !slices.Contains(feedNames, params.Name) {
		issue := mcpFail(http.StatusOK, mcpNotFound, "There is no event %q.", params.Name)
		issue.Data = map[string]any{"kind": "event"}
		return params, feedFilter{}, issue
	}
	schema := eventArgs(params.Name)
	raw, err := checkedArgs(&mcpTool{args: schema["properties"].(map[string]any)}, params.Arguments)
	var filter struct{ Run, Step, Status string }
	if err == nil {
		err = json.Unmarshal(raw, &filter)
	}
	if err != nil {
		return params, feedFilter{}, mcpFail(http.StatusOK, mcpInvalidParams, "%s", err.Error())
	}
	if params.MaxEvents != nil && *params.MaxEvents < 1 || params.MaxAgeMs != nil && *params.MaxAgeMs < 0 {
		return params, feedFilter{}, mcpFail(http.StatusOK, mcpInvalidParams, "maxEvents must be at least 1, and maxAgeMs at least 0.")
	}
	return params, feedFilter{names: []string{params.Name}, run: filter.Run, step: filter.Step, status: filter.Status}, nil
}

// eventsAfter reads the feed for the extension. A client without a cursor
// begins now. An event before maxAgeMs is passed over.
func eventsAfter(params eventsParams, cursor string, filter feedFilter, most int) (feedPage, error) {
	page, err := events.feed.since(cursor, filter, most)
	if err != nil {
		return page, mcpFail(http.StatusOK, mcpInvalidParams, "%s.", err.Error())
	}
	if params.MaxAgeMs != nil {
		oldest := time.Now().Add(-time.Duration(*params.MaxAgeMs) * time.Millisecond)
		page.events = slices.DeleteFunc(page.events, func(e feedEvent) bool { return e.At.Before(oldest) })
	}
	return page, nil
}

func eventOccurrence(name string, e feedEvent) map[string]any {
	return map[string]any{"eventId": events.feed.at(e.seq), "name": name, "timestamp": e.At.UTC().Format(time.RFC3339Nano), "data": feedView(e)}
}

func (c *mcpCall) eventsPoll() (map[string]any, error) {
	params, filter, err := c.eventsAsked()
	if err != nil {
		return nil, err
	}
	answer := map[string]any{"events": []any{}, "cursor": events.feed.cursor(), "truncated": false, "hasMore": false, "nextPollMs": eventsPollEvery.Milliseconds()}
	if params.Cursor == nil {
		return answer, nil
	}
	most := waitEventsAtOnce
	if params.MaxEvents != nil {
		most = min(*params.MaxEvents, eventsPageMost)
	}
	page, err := eventsAfter(params, *params.Cursor, filter, most)
	if err != nil {
		return nil, err
	}
	list := make([]any, 0, len(page.events))
	for _, e := range page.events {
		list = append(list, eventOccurrence(params.Name, e))
	}
	answer["events"], answer["cursor"], answer["truncated"], answer["hasMore"] = list, page.cursor, page.gap, page.more
	return answer, nil
}

// subscribed adds the ID of the subscription to the params of a notification.
func (c *mcpCall) subscribed(params map[string]any) map[string]any {
	params["_meta"] = map[string]any{mcpMetaSubscription: c.req.ID}
	return params
}

// hold makes this request a subscription, which has a limit of its own, and
// begins its stream.
func (c *mcpCall) hold() error {
	if !c.accepts {
		return mcpFail(http.StatusNotAcceptable, mcpInvalidRequest, "%s needs a client that accepts text/event-stream.", c.req.Method)
	}
	if err := c.subscribe(); err != nil {
		issue := mcpFail(http.StatusOK, mcpExhausted, "%s", err.Error())
		issue.Data = map[string]any{"limit": mcpSubscriptions}
		return issue
	}
	if !c.stream() {
		return errMCPGone
	}
	return nil
}

func (c *mcpCall) eventsStream() (map[string]any, error) {
	params, filter, err := c.eventsAsked()
	if err != nil {
		return nil, err
	}
	at := events.feed.cursor()
	if params.Cursor != nil {
		if _, err = eventsAfter(params, *params.Cursor, filter, 1); err != nil {
			return nil, err
		}
		at = *params.Cursor
	}
	if err = c.hold(); err != nil {
		return nil, err
	}
	beat := mcpHeartbeat
	if params.HeartbeatMs != nil {
		beat = min(max(time.Duration(*params.HeartbeatMs)*time.Millisecond, mcpHeartbeat/4), 3*mcpHeartbeat)
	}
	active := func(cursor string, gap bool) error {
		return c.send(mcpNote("notifications/events/active", c.subscribed(map[string]any{"cursor": cursor, "truncated": gap, "heartbeatMs": beat.Milliseconds()})))
	}
	begun := false
	var tell func() error
	tell = func() error {
		page, err := eventsAfter(params, at, filter, eventsPageMost)
		if err != nil {
			return err
		}
		if !begun || page.gap {
			from := at
			if page.gap { // The old cursor is worth nothing any more.
				from = page.cursor
				if len(page.events) > 0 {
					from = events.feed.at(page.events[0].seq - 1)
				}
			}
			if err = active(from, page.gap); err != nil {
				return err
			}
			begun = true
		}
		for _, e := range page.events {
			occurrence := eventOccurrence(params.Name, e)
			occurrence["cursor"] = events.feed.at(e.seq)
			if err = c.send(mcpNote("notifications/events/event", c.subscribed(occurrence))); err != nil {
				return err
			}
		}
		at = page.cursor
		if page.more {
			return tell()
		}
		return nil
	}
	return c.follow(beat, tell, func() error {
		return c.send(mcpNote("notifications/events/heartbeat", c.subscribed(map[string]any{"cursor": at})))
	})
}

// follow calls tell now and after each event, and alive when nothing was sent
// for a while. It ends with the client, the service or the token.
func (c *mcpCall) follow(beat time.Duration, tell, alive func() error) (map[string]any, error) {
	quiet := time.NewTicker(beat)
	defer quiet.Stop()
	for {
		changed := events.feed.changes()
		if err := tell(); err != nil {
			return c.unfollow(err)
		}
		select {
		case <-changed:
		case <-c.ctx.Done():
			return c.unfollow(c.ctx.Err())
		case <-quiet.C:
			if err := alive(); err != nil {
				return c.unfollow(err)
			}
		}
	}
}

// unfollow ends a subscription with its empty result. A client whose token was
// taken back is told so first.
func (c *mcpCall) unfollow(err error) (map[string]any, error) {
	if err == errMCPRevoked && c.req.Method == "events/stream" {
		_ = c.write(mcpNote("notifications/events/terminated", c.subscribed(map[string]any{"error": mcpErrorBody{Code: mcpForbidden, Message: errMCPRevoked.Error()}})))
	}
	return map[string]any{"_meta": map[string]any{mcpMetaSubscription: c.req.ID}}, nil
}

// listen tells a client which of its resources changed.
func (c *mcpCall) listen() (map[string]any, error) {
	var params struct {
		Notifications struct {
			Resources []string `json:"resourceSubscriptions"`
			List      bool     `json:"resourcesListChanged"`
		} `json:"notifications"`
	}
	if err := json.Unmarshal(c.req.Params, &params); err != nil || len(params.Notifications.Resources) > subscribedMost {
		return nil, mcpFail(http.StatusBadRequest, mcpInvalidParams, "subscriptions/listen needs notifications, with at most %d resourceSubscriptions.", subscribedMost)
	}
	asked := params.Notifications
	at := events.feed.cursor()
	if err := c.hold(); err != nil {
		return nil, err
	}
	honored := map[string]any{}
	if asked.List {
		honored["resourcesListChanged"] = true
	}
	if len(asked.Resources) > 0 {
		honored["resourceSubscriptions"] = asked.Resources
	}
	if err := c.send(mcpNote("notifications/subscriptions/acknowledged", c.subscribed(map[string]any{"notifications": honored}))); err != nil {
		return c.unfollow(err)
	}
	every := feedFilter{names: append(slices.Clone(feedNames), feedRunChanged)}
	return c.follow(mcpHeartbeat, func() error {
		page, err := events.feed.since(at, every, feedKept)
		if err != nil {
			return err
		}
		at = page.cursor
		uris, list := changedResources(page)
		for _, uri := range asked.Resources {
			if page.gap || slices.Contains(uris, uri) {
				if err = c.send(mcpNote("notifications/resources/updated", c.subscribed(map[string]any{"uri": uri}))); err != nil {
					return err
				}
			}
		}
		if asked.List && (list || page.gap) {
			return c.send(mcpNote("notifications/resources/list_changed", c.subscribed(map[string]any{})))
		}
		return nil
	}, func() error { return c.comment() })
}

// changedResources are the resources that look different after these events, and
// whether the list of them is another one.
func changedResources(page feedPage) (uris []string, list bool) {
	add := func(uri string) {
		if !slices.Contains(uris, uri) {
			uris = append(uris, uri)
		}
	}
	for _, e := range page.events {
		add(resourceStatus)
		if e.Run != "" {
			add(resourceRun(e.Run))
		}
		switch e.Event {
		case "step_finished":
			add(resourceText(e.Run, e.Step, "answer"))
		case "report_ready":
			add(resourceText(e.Run, e.Step, "report"))
		case "run_started":
			list = true
		}
	}
	return uris, list
}
