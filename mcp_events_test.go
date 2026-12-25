package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEventsList(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	status, answer := askMCP(t, e, read, "events/list", nil)
	list, _ := answer.Result["events"].([]any)
	if status != 200 || len(list) != len(feedNames) {
		t.Fatalf("%d %+v", status, answer)
	}
	for i, item := range list {
		item := item.(map[string]any)
		if item["name"] != feedNames[i] || item["description"] == "" || fmt.Sprint(item["delivery"]) != "[poll push]" || item["inputSchema"].(map[string]any)["type"] != "object" || item["payloadSchema"].(map[string]any)["type"] != "object" {
			t.Errorf("event: %v", item)
		}
	}
	response := send(e, "POST", "/mcp", oldBody("events/list", ""), bearer(read))
	if answer := lastMCPAnswer(t, response.Body.String()); answer.Error == nil || answer.Error.Code != mcpNoMethod {
		t.Errorf("an earlier version has the extension: %s", response.Body)
	}
}

func TestEventsPoll(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	poll := func(params map[string]any) mcpAnswer {
		_, answer := askMCP(t, e, read, "events/poll", params)
		return answer
	}
	first := poll(map[string]any{"name": "step_failed", "arguments": map[string]any{"run": "p1"}, "cursor": nil})
	if len(first.Result["events"].([]any)) != 0 || first.Result["cursor"] == "" || first.Result["nextPollMs"].(float64) < 1000 {
		t.Fatalf("first: %+v", first)
	}
	events.feed.take(feedRecord("step.done", "p1", "1a.md", nil))
	events.feed.take(feedRecord("step.failed", "p1", "2a.md", nil))
	events.feed.take(feedRecord("step.failed", "p2", "1a.md", nil))
	events.feed.take(feedRecord("step.failed", "p1", "3a.md", nil))
	next := poll(map[string]any{"name": "step_failed", "arguments": map[string]any{"run": "p1"}, "cursor": first.Result["cursor"], "maxEvents": 1})
	got := next.Result["events"].([]any)
	if len(got) != 1 || next.Result["hasMore"] != true || next.Result["truncated"] != false {
		t.Fatalf("next: %+v", next)
	}
	occurrence := got[0].(map[string]any)
	if occurrence["name"] != "step_failed" || occurrence["eventId"] == "" || occurrence["data"].(map[string]any)["step"] != "2a.md" {
		t.Errorf("occurrence: %v", occurrence)
	}
	if _, err := time.Parse(time.RFC3339Nano, occurrence["timestamp"].(string)); err != nil {
		t.Error(err)
	}
	rest := poll(map[string]any{"name": "step_failed", "arguments": map[string]any{"run": "p1"}, "cursor": next.Result["cursor"]})
	if got := rest.Result["events"].([]any); len(got) != 1 || rest.Result["hasMore"] != false {
		t.Errorf("rest: %+v", rest)
	}
	// A client may ask for new ones only; those of the tests are old.
	if old := poll(map[string]any{"name": "step_failed", "arguments": map[string]any{}, "cursor": first.Result["cursor"], "maxAgeMs": 1}); len(old.Result["events"].([]any)) != 0 {
		t.Errorf("old events: %+v", old)
	}
	if gap := poll(map[string]any{"name": "step_failed", "arguments": map[string]any{}, "cursor": newEventFeed().cursor()}); gap.Result["truncated"] != true {
		t.Errorf("after a restart: %+v", gap)
	}
	for _, test := range []struct {
		params map[string]any
		code   int
	}{
		{map[string]any{"name": "step.done"}, mcpNotFound},
		{map[string]any{"name": "step_done", "arguments": map[string]any{"chain": "1"}}, mcpInvalidParams},
		{map[string]any{"name": "step_done", "arguments": map[string]any{"run": 5}}, mcpInvalidParams},
		{map[string]any{"name": "step_done", "cursor": "x"}, mcpInvalidParams},
		{map[string]any{"name": "step_done", "maxEvents": 0}, mcpInvalidParams},
	} {
		if answer := poll(test.params); answer.Error == nil || answer.Error.Code != test.code {
			t.Errorf("%v: %+v, want %d", test.params, answer.Error, test.code)
		}
	}
}

func TestEventsStream(t *testing.T) {
	quickHeartbeat(t)
	e, read, _ := mcpTestEngine(t, nil)
	server := httptest.NewServer(e.handler())
	defer server.Close()
	start := events.feed.cursor()
	events.feed.take(feedRecord("step.done", "s1", "1a.md", nil))
	messages, stop := openMCP(t, server, read, "events/stream", map[string]any{"name": "step_finished", "arguments": map[string]any{"run": "s1"}, "cursor": start})
	defer stop()
	next := func(method string) map[string]any {
		t.Helper()
		for began := time.Now(); ; {
			if time.Since(began) > 10*time.Second {
				t.Fatalf("only heartbeats, want %s", method)
			}
			message := nextMCP(t, messages)
			params, _ := message["params"].(map[string]any)
			if message["method"] == "notifications/events/heartbeat" && method != "heartbeat" {
				continue
			}
			if message["method"] != "notifications/events/"+method || params["_meta"].(map[string]any)[mcpMetaSubscription] != float64(7) {
				t.Fatalf("message %v, want %s", message, method)
			}
			return params
		}
	}
	if active := next("active"); active["cursor"] != start || active["truncated"] != false || active["heartbeatMs"].(float64) <= 0 {
		t.Errorf("active: %v", active)
	}
	if event := next("event"); event["data"].(map[string]any)["step"] != "1a.md" || event["cursor"] == nil {
		t.Errorf("replayed: %v", event)
	}
	events.feed.take(feedRecord("step.failed", "s2", "1a.md", nil))
	events.feed.take(feedRecord("step.failed", "s1", "2a.md", nil))
	if event := next("event"); event["data"].(map[string]any)["step"] != "2a.md" || event["data"].(map[string]any)["status"] != "failed" {
		t.Errorf("live: %v", event)
	}
	if beat := next("heartbeat"); beat["cursor"] != events.feed.cursor() {
		t.Errorf("heartbeat: %v", beat)
	}
	swapSettings(t, e, func(c config) { c["mcp"]["enabled"] = false })
	next("terminated")
	last := nextMCP(t, messages)
	if last["id"] != float64(7) || last["result"].(map[string]any)["_meta"].(map[string]any)[mcpMetaSubscription] != float64(7) {
		t.Errorf("last: %v", last)
	}
}

func TestSubscriptionsListen(t *testing.T) {
	quickHeartbeat(t)
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "l1")
	server := httptest.NewServer(e.handler())
	defer server.Close()
	report := resourceText("l1", "1b-build.md", "report")
	messages, stop := openMCP(t, server, read, "subscriptions/listen", map[string]any{"notifications": map[string]any{"resourceSubscriptions": []string{resourceStatus, report}, "resourcesListChanged": true, "toolsListChanged": true}})
	defer stop()
	ack := nextMCP(t, messages)
	if got := fmt.Sprint(ack["params"].(map[string]any)["notifications"]); ack["method"] != "notifications/subscriptions/acknowledged" || !strings.Contains(got, "resourceSubscriptions") || strings.Contains(got, "toolsListChanged") {
		t.Fatalf("acknowledgment: %v", ack)
	}
	events.feed.take(feedRecord("report.ready", "l1", "1b-build.md", nil))
	var uris []string
	for range 2 {
		message := nextMCP(t, messages)
		if message["method"] != "notifications/resources/updated" {
			t.Fatalf("message: %v", message)
		}
		uris = append(uris, message["params"].(map[string]any)["uri"].(string))
	}
	if uris[0] != resourceStatus || uris[1] != report {
		t.Errorf("uris: %v", uris)
	}
	events.feed.take(feedRecord("run.started", "l2", "", nil))
	if message := nextMCP(t, messages); message["params"].(map[string]any)["uri"] != resourceStatus {
		t.Errorf("message: %v", message)
	}
	if message := nextMCP(t, messages); message["method"] != "notifications/resources/list_changed" {
		t.Errorf("message: %v", message)
	}
}

func TestResources(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	_, list := askMCP(t, e, read, "resources/list", nil)
	if got := fmt.Sprint(list.Result["resources"]); !strings.Contains(got, "nightagent://v1/status") || !strings.Contains(got, "nightagent://v1/runs/r1/steps/1a-plan.md/report") || strings.Contains(got, "1b-build.md/report") {
		t.Errorf("list: %v", list.Result)
	}
	if _, templates := askMCP(t, e, read, "resources/templates/list", nil); len(templates.Result["resourceTemplates"].([]any)) != 3 {
		t.Errorf("templates: %+v", templates)
	}
	for uri, want := range map[string]string{
		resourceStatus:                             `"healthy":true`,
		"nightagent://v1/runs/r1":                  `"step":"1b-build.md"`,
		resourceText("r1", "1a-plan.md", "answer"): "The answer.",
		resourceText("r1", "1a-plan.md", "report"): "What happened",
	} {
		_, answer := askMCP(t, e, read, "resources/read", map[string]any{"uri": uri})
		contents, _ := answer.Result["contents"].([]any)
		if len(contents) != 1 || !strings.Contains(contents[0].(map[string]any)["text"].(string), want) || contents[0].(map[string]any)["uri"] != uri {
			t.Errorf("%s: %+v", uri, answer)
		}
	}
	for _, uri := range []string{"nightagent://v1/", "nightagent://v2/status", "file:///etc/passwd", "nightagent://v1/runs/nowhere", "nightagent://v1/runs/r1/steps/1b-build.md/answer", "nightagent://v1/runs/..%2F..%2Fx/steps/y/answer"} {
		if _, answer := askMCP(t, e, read, "resources/read", map[string]any{"uri": uri}); answer.Error == nil || answer.Error.Code != mcpInvalidParams {
			t.Errorf("%s: %+v", uri, answer)
		}
	}
}

// More events than one page were waiting: all of them come at once, not one page
// for each later event.
func TestEventsStreamSendsEveryPage(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	server := httptest.NewServer(e.handler())
	defer server.Close()
	start := events.feed.cursor()
	const count = eventsPageMost + 5
	for i := range count {
		events.feed.take(feedRecord("step.done", "many", fmt.Sprintf("%d.md", i), nil))
	}
	messages, stop := openMCP(t, server, read, "events/stream", map[string]any{"name": "step_finished", "arguments": map[string]any{"run": "many"}, "cursor": start})
	defer stop()
	for seen := 0; seen < count; {
		if message := nextMCP(t, messages); message["method"] == "notifications/events/event" {
			seen++
		}
	}
}

// A file name can hold a secret. It is in no list and in no error.
func TestResourcesHideSecretNames(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	pastRun(t, e, "r1")
	saved := events.secrets
	events.secrets = map[string]bool{"hunter2-hunter2": true}
	t.Cleanup(func() { events.secrets = saved })
	e.mu.Lock()
	e.runs[0].Steps[0].Name = "1a-hunter2-hunter2.md"
	e.mu.Unlock()
	_, list := askMCP(t, e, read, "resources/list", nil)
	_, missing := askMCP(t, e, read, "resources/read", map[string]any{"uri": resourceText("r1", "none", "answer")})
	if text := fmt.Sprint(list.Result, missing.Error); strings.Contains(text, "hunter2") || !strings.Contains(text, "has no step") {
		t.Errorf("answers: %s", text)
	}
}
