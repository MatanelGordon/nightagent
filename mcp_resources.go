package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// Resources: the state, the runs and the texts of their steps under addresses
// that a client can show, attach and subscribe to. v1 is the form of what they
// hold.

const (
	resourceRoot   = "nightagent://v1/"
	resourceStatus = resourceRoot + "status"
	resourceRuns   = 10 // runs in the list; older ones have an address too
)

func resourceRun(run string) string { return resourceRoot + "runs/" + url.PathEscape(run) }

func resourceText(run, step, kind string) string {
	return resourceRun(run) + "/steps/" + url.PathEscape(step) + "/" + kind
}

func (e *engine) resourceList() []map[string]any {
	list := []map[string]any{{"uri": resourceStatus, "name": "status", "title": "NightAgent now", "mimeType": "application/json"}}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.runs[:min(len(e.runs), resourceRuns)] {
		list = append(list, map[string]any{"uri": resourceRun(r.ID), "name": "run " + r.ID, "mimeType": "application/json"})
		for _, p := range r.Steps {
			// An address must be exact, so a name with a known secret in it is left out.
			if p.Report == "ready" && len(list) < 50 && events.scrubber().text(p.Name) == p.Name {
				list = append(list, map[string]any{"uri": resourceText(r.ID, p.Name, "report"), "name": "report of " + p.Name + ", run " + r.ID, "mimeType": "text/plain"})
			}
		}
	}
	return list
}

func resourceTemplates() []map[string]any {
	return []map[string]any{
		{"uriTemplate": resourceRoot + "runs/{run}", "name": "run", "description": "The steps of a run and their states", "mimeType": "application/json"},
		{"uriTemplate": resourceRoot + "runs/{run}/steps/{step}/answer", "name": "answer", "description": "The answer of a step", "mimeType": "text/plain"},
		{"uriTemplate": resourceRoot + "runs/{run}/steps/{step}/report", "name": "report", "description": "The report of a step as text", "mimeType": "text/plain"},
	}
}

func (c *mcpCall) readResource() (map[string]any, error) {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(c.req.Params, &params); err != nil || params.URI == "" {
		return nil, mcpFail(http.StatusBadRequest, mcpInvalidParams, "resources/read needs uri.")
	}
	args, known := resourceArgs(params.URI)
	if !known {
		return nil, c.noResource(params.URI, "")
	}
	value, err := c.e.look(c.ctx, args)
	var issue *toolError
	if errors.As(err, &issue) {
		return nil, c.noResource(params.URI, issue.Message)
	}
	if err != nil {
		return nil, err
	}
	kind, text := "application/json", ""
	if args.What == "answer" || args.What == "report" {
		kind, text = "text/plain", value.(map[string]any)["text"].(string)
	} else {
		text = toolValue(value)
	}
	return map[string]any{"contents": []any{map[string]any{"uri": params.URI, "mimeType": kind, "text": text}}, "ttlMs": 0, "cacheScope": "private"}, nil
}

func (c *mcpCall) noResource(uri, why string) error {
	issue := mcpFail(http.StatusOK, mcpInvalidParams, "There is no resource %q.", uri)
	if c.req.legacy {
		issue.Code = -32002
	}
	if why != "" {
		issue.Message = why
	}
	hide := events.scrubber()
	issue.Message = hide.text(issue.Message)
	issue.Data = map[string]any{"uri": hide.text(uri)}
	return issue
}

// resourceArgs are what night_look would be asked for an address.
func resourceArgs(uri string) (lookArgs, bool) {
	path, ours := strings.CutPrefix(uri, resourceRoot)
	parts := strings.Split(path, "/")
	for i, part := range parts {
		text, err := url.PathUnescape(part)
		if err != nil || text == "" {
			return lookArgs{}, false
		}
		parts[i] = text
	}
	args := lookArgs{MaxChars: lookMaxChars}
	switch {
	case !ours:
		return args, false
	case len(parts) == 1 && parts[0] == "status":
		args.What = "status"
	case len(parts) == 2 && parts[0] == "runs":
		args.What, args.Run = "run", parts[1]
	case len(parts) == 5 && parts[0] == "runs" && parts[2] == "steps" && (parts[4] == "answer" || parts[4] == "report"):
		args.What, args.Run, args.Step = parts[4], parts[1], parts[3]
	default:
		return args, false
	}
	return args, true
}
