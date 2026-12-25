package main

import (
	"net"
	"net/http"
	"slices"
	"strings"
)

// The API of Settings › Connect an AI: what a session would see, making and
// taking back the access tokens, and a test of a hook. The switches and the
// hooks themselves are saved with the other settings.

func (e *engine) connectAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) == 0 && r.Method == http.MethodGet {
		respond(w, e.connectView())
		return
	}
	if len(parts) != 1 || r.Method != http.MethodPost {
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "Use GET api/connect, or POST api/connect/token, revoke or hook."))
		return
	}
	var answer any
	var err error
	switch parts[0] {
	case "token", "revoke":
		var input struct {
			Scope   string `json:"scope"`
			Replace bool   `json:"replace"`
		}
		if err = readScheduleBody(w, r, &input); err == nil {
			answer, err = e.changeMCPToken(r, input.Scope, parts[0] == "token", input.Replace)
		}
	case "hook":
		var input struct {
			ID string `json:"id"`
		}
		if err = readScheduleBody(w, r, &input); err == nil {
			answer, err = e.testHook(r, input.ID)
		}
	default:
		err = newScheduleError(http.StatusNotFound, "not_found", "There is no such call.")
	}
	if err != nil {
		respondError(w, r, err)
		return
	}
	respond(w, answer)
}

type connectTool struct {
	Name   string `json:"name"`
	Title  string `json:"title"`
	About  string `json:"about"`
	Writes bool   `json:"writes"`
	Hidden bool   `json:"hidden"`
}

type connectHook struct {
	ID   string       `json:"id"`
	Last *hookOutcome `json:"last"`
}

// connectView is what the page shows besides the settings themselves.
func (e *engine) connectView() map[string]any {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	tools := []connectTool{}
	for _, tool := range mcpTools() {
		tools = append(tools, connectTool{Name: tool.name, Title: tool.title, About: tool.about, Writes: tool.writes, Hidden: tool.hidden != nil && tool.hidden(s)})
	}
	hooks := []connectHook{}
	for _, hook := range s.hooks() {
		hooks = append(hooks, connectHook{ID: hook.ID, Last: e.hooks.lastOf(hook.ID)})
	}
	tokens, locked := map[string]bool{}, map[string]string{}
	for _, scope := range []string{"read", "write"} {
		tokens[scope] = s.str("mcp", mcpTokenSetting(scope)) != ""
		if name := s.env["mcp."+mcpTokenSetting(scope)]; name != "" {
			locked[scope] = name
		}
	}
	view := map[string]any{
		"enabled": s.flag("mcp", "enabled"), "path": s.str("server", "base_path") + "/mcp", "login": s.str("server", "username") != "",
		"tokens": tokens, "environment": locked, "instructions": mcpInstructions, "tools": tools,
		"events": feedNames, "hooks": hooks, "hook_commands": s.flag("mcp", "hook_commands"),
	}
	if issue := askProblem(s); issue != nil {
		view["assistant_problem"] = issue.Message
	} else {
		model, _ := s.modelFor(askUse)
		view["assistant_model"] = model.Model
	}
	return view
}

// changeMCPToken makes a new token of a scope, or only ends the old one. The
// token itself is in this answer and nowhere else; the settings keep its digest.
// A token in use is replaced only when replace says so: another tab may have
// made it a moment ago.
func (e *engine) changeMCPToken(r *http.Request, scope string, fresh, replace bool) (any, error) {
	if !slices.Contains([]string{"read", "write"}, scope) {
		return nil, newScheduleError(http.StatusBadRequest, "bad_request", "scope must be read or write.")
	}
	token, digest, err := "", "", error(nil)
	if fresh {
		if token, digest, err = newMCPToken(scope); err != nil {
			return nil, err
		}
	}
	key := mcpTokenSetting(scope)
	e.mu.Lock()
	defer e.mu.Unlock()
	if name := e.s.env["mcp."+key]; name != "" {
		return nil, newScheduleError(http.StatusConflict, "environment", "The environment variable "+name+" holds this token, so it cannot be changed here.")
	}
	if fresh && e.s.str("server", "username") == "" && !ownAddress(r.Host) {
		return nil, newScheduleError(http.StatusConflict, "login_needed", "Without a login, a token can be made only when the page is opened by an IP address or a name without a dot. Another web page could pose as this one otherwise. Set a user name and password under Settings, Server first.")
	}
	if fresh && !replace && e.pending.str("mcp", key) != "" {
		return nil, newScheduleError(http.StatusConflict, "exists", "There is a token of this kind already. Making a new one ends it.")
	}
	if _, err = e.applySettings(config{"mcp": {key: digest}}); err != nil {
		return nil, err
	}
	answer := map[string]any{"scope": scope, "tokens": map[string]bool{"read": e.s.str("mcp", mcpTokenSetting("read")) != "", "write": e.s.str("mcp", mcpTokenSetting("write")) != ""}}
	if fresh {
		answer["token"] = token
	}
	return answer, nil
}

// ownAddress says whether a Host cannot be the domain of a stranger that was
// pointed at this computer (DNS rebinding): an IP address, or a name that no
// public domain can have.
func ownAddress(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.Trim(host, "[]")
	return net.ParseIP(host) != nil || host != "" && !strings.Contains(host, ".")
}

// testHook tells a saved hook of a made-up event.
func (e *engine) testHook(r *http.Request, id string) (any, error) {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	hooks := s.hooks()
	at := slices.IndexFunc(hooks, func(hook hookConfig) bool { return hook.ID == id })
	if at < 0 {
		return nil, newScheduleError(http.StatusNotFound, "not_found", "There is no saved hook "+id+". Save it first.")
	}
	outcome := e.hooks.deliver(r.Context(), s, hooks[at], hookSample(hooks[at]), true)
	return map[string]any{"outcome": outcome, "output": outcome.output}, nil
}
