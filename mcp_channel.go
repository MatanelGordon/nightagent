package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The bridge as a Claude Code channel: it waits for events with night_wait and
// puts each into the running session. Channels are a research preview of Claude
// Code, so this is off unless --channel is given.

const channelInstructions = `
Events of NightAgent arrive as <channel source="..." event="..." run="..." step="..." status="...">. They need no reply. When the user is waiting for one, look with night_look what=step, answer or run and tell them.`

func channelEvents(text string) ([]string, error) {
	var names []string
	for _, name := range strings.Split(text, ",") {
		if name = strings.TrimSpace(name); name == "" || slices.Contains(names, name) {
			continue
		}
		if !slices.Contains(feedNames, name) {
			return nil, fmt.Errorf("--events knows no %q, only %s", name, strings.Join(feedNames, ", "))
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil, errors.New("--events names no event")
	}
	return names, nil
}

func declareChannel(result map[string]any) {
	capabilities, ok := result["capabilities"].(map[string]any)
	if !ok {
		capabilities = map[string]any{}
		result["capabilities"] = capabilities
	}
	capabilities["experimental"] = map[string]any{"claude/channel": map[string]any{}}
	text, _ := result["instructions"].(string)
	result["instructions"] = text + channelInstructions
}

// channelEvent is an event as night_wait gives it.
type channelEvent struct {
	Event  string `json:"event"`
	Run    string `json:"run"`
	Step   string `json:"step"`
	Status string `json:"status"`

	Done       int `json:"done"`
	Failed     int `json:"failed"`
	Skipped    int `json:"skipped"`
	Canceled   int `json:"canceled"`
	NotStarted int `json:"not_started"`
	Moved      int `json:"moved"`
}

func (e channelEvent) note() []byte {
	meta := map[string]string{"event": e.Event, "status": e.Status}
	if e.Event == "gap" {
		return mcpNote("notifications/claude/channel", map[string]any{"content": "NightAgent restarted or much happened at once, so some events may be missing. Look with night_look.", "meta": map[string]string{"event": "gap"}})
	}
	next := ""
	if e.Run != "" {
		meta["run"] = e.Run
		next = fmt.Sprintf(" Look with night_look what=run, run=%s.", e.Run)
	}
	if e.Step != "" {
		meta["step"] = e.Step
		next = fmt.Sprintf(" Look with night_look what=step, run=%s, step=%s.", e.Run, e.Step)
	}
	text := feedSentence(feedEvent{Event: e.Event, Run: e.Run, Step: e.Step, Status: e.Status, Counts: map[string]int{
		"done": e.Done, "failed": e.Failed, "skipped": e.Skipped, "canceled": e.Canceled, "not_started": e.NotStarted, "moved": e.Moved,
	}})
	return mcpNote("notifications/claude/channel", map[string]any{"content": text + next, "meta": meta})
}

// push follows the events until the context ends. After a broken connection it
// goes on from the last cursor, so that nothing is lost or told twice.
func (b *mcpBridge) push(ctx context.Context) {
	cursor, pause, told := "", bridgeWait, false
	for ctx.Err() == nil {
		found, next, err := b.waitOnce(ctx, cursor)
		if err == nil {
			for _, e := range found {
				b.say(e.note())
			}
			cursor, pause, told = next, bridgeWait, false
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if !told { // Once for each time it breaks.
			_, _ = fmt.Fprintln(b.log, "nightagent mcp: events are not followed:", err)
			told = true
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return
		}
		pause = min(2*pause, bridgeMost)
	}
}

// waitOnce is one call of night_wait. The first has no cursor and returns at
// once: it only learns from where to go on.
func (b *mcpBridge) waitOnce(ctx context.Context, cursor string) ([]channelEvent, string, error) {
	args := map[string]any{"events": b.channel, "seconds": 0}
	if cursor != "" {
		args["cursor"], args["seconds"] = cursor, waitMostSeconds
	}
	body := encodeJSON(map[string]any{"jsonrpc": "2.0", "id": "channel", "method": "tools/call", "params": map[string]any{
		"name": waitTool.name, "arguments": args, "_meta": map[string]any{"progressToken": "channel"},
	}}, false)
	var answer struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *mcpErrorBody `json:"error"`
	}
	answered := false
	err := b.ask(ctx, bridgeCall{Method: "tools/call"}, body, func(message []byte) {
		var kind bridgeCall
		if json.Unmarshal(message, &kind) == nil && kind.Method == "" {
			answered = json.Unmarshal(message, &answer) == nil
		}
	})
	switch {
	case err != nil:
		return nil, "", err
	case !answered || answer.Error == nil && len(answer.Result.Content) == 0:
		return nil, "", errors.New("the connection to NightAgent ended")
	case answer.Error != nil:
		return nil, "", errors.New(answer.Error.Message)
	case answer.Result.IsError:
		return nil, "", errors.New(answer.Result.Content[0].Text)
	}
	var waited struct {
		Events []channelEvent `json:"events"`
		Cursor string         `json:"cursor"`
		Gap    bool           `json:"gap"`
	}
	if err = json.Unmarshal([]byte(answer.Result.Content[0].Text), &waited); err != nil || waited.Cursor == "" {
		return nil, "", errors.New("night_wait gave an answer that could not be read")
	}
	if waited.Gap && cursor != "" {
		waited.Events = append([]channelEvent{{Event: "gap"}}, waited.Events...)
	}
	return waited.Events, waited.Cursor, nil
}
