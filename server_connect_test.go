package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
)

// connectEngine is a service with a settings file, as the page changes it.
func connectEngine(t *testing.T, extra func(config)) *engine {
	t.Helper()
	return idleEngine(t, quietSettings(t, func(c config) {
		c["mcp"]["enabled"] = true
		if extra != nil {
			extra(c)
		}
	}))
}

func connectCall(t *testing.T, e *engine, method, path string, body any) (int, map[string]any) {
	t.Helper()
	text := ""
	if body != nil {
		text = string(encodeJSON(body, false))
	}
	response := send(e, method, path, text, nil)
	var answer map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
		t.Fatalf("%s %s: %d %s", method, path, response.Code, response.Body)
	}
	return response.Code, answer
}

func tokenWorks(e *engine, token string) bool {
	return send(e, "POST", "/mcp", modernBody("tools/list", nil), func(r *http.Request) { modernHeaders(r, token, "tools/list", nil) }).Code == http.StatusOK
}

func TestConnectMakesAndEndsTokens(t *testing.T) {
	e := connectEngine(t, nil)
	got := captureEvents(t)
	status, answer := connectCall(t, e, "POST", "/api/connect/token", map[string]any{"scope": "write"})
	token, _ := answer["token"].(string)
	if status != http.StatusOK || !strings.HasPrefix(token, "nightagent_") || fmt.Sprint(answer["tokens"]) != "map[read:false write:true]" {
		t.Fatalf("token: %d %v", status, answer)
	}
	if !tokenWorks(e, token) {
		t.Error("the new token does not work")
	}
	raw, err := os.ReadFile(e.s.file)
	must(t, err)
	if strings.Contains(string(raw), token) || !strings.Contains(string(raw), digestOf(token)) {
		t.Error("the file must hold the digest and not the token")
	}
	for _, path := range []string{"/api/connect", "/api/settings"} {
		if _, view := connectCall(t, e, "GET", path, nil); strings.Contains(fmt.Sprint(view), token) || strings.Contains(fmt.Sprint(view), digestOf(token)) {
			t.Errorf("%s shows the token", path)
		}
	}
	if records := fmt.Sprint(got.named("settings.changed")); !strings.Contains(records, "write_token_sha256") || strings.Contains(records, digestOf(token)) || strings.Contains(records, token) {
		t.Errorf("records: %s", records)
	}
	// Another one ends the first.
	_, answer = connectCall(t, e, "POST", "/api/connect/token", map[string]any{"scope": "write"})
	second, _ := answer["token"].(string)
	if tokenWorks(e, token) || !tokenWorks(e, second) {
		t.Error("the second token did not take the place of the first")
	}
	if _, answer = connectCall(t, e, "POST", "/api/connect/revoke", map[string]any{"scope": "write"}); answer["token"] != nil || fmt.Sprint(answer["tokens"]) != "map[read:false write:false]" {
		t.Errorf("revoke: %v", answer)
	}
	if tokenWorks(e, second) {
		t.Error("the ended token still works")
	}
}

func TestConnectView(t *testing.T) {
	e := connectEngine(t, nil)
	_, view := connectCall(t, e, "GET", "/api/connect", nil)
	if view["path"] != "/mcp" || view["login"] != false || view["enabled"] != true || len(view["tools"].([]any)) != len(mcpTools()) || !strings.Contains(fmt.Sprint(view["instructions"]), "night_plan") || view["hook_commands"] != false {
		t.Errorf("view: %v", view)
	}
	for _, test := range []struct {
		method, path string
		body         any
		status       int
	}{
		{"POST", "/api/connect/token", map[string]any{"scope": "admin"}, 400},
		{"POST", "/api/connect/token", map[string]any{"name": "x"}, 400},
		{"POST", "/api/connect/other", map[string]any{}, 404},
		{"GET", "/api/connect/token", nil, 404},
		{"POST", "/api/connect/hook", map[string]any{"id": "none"}, 404},
	} {
		if status, answer := connectCall(t, e, test.method, test.path, test.body); status != test.status {
			t.Errorf("%s %s %v: %d %v", test.method, test.path, test.body, status, answer)
		}
	}
}

func TestConnectTokenOfTheEnvironment(t *testing.T) {
	_, digest, err := newMCPToken("read")
	must(t, err)
	t.Setenv("NIGHTAGENT_MCP_READ_TOKEN_SHA256", digest)
	e := connectEngine(t, nil)
	if status, answer := connectCall(t, e, "POST", "/api/connect/token", map[string]any{"scope": "read"}); status != http.StatusConflict || !strings.Contains(fmt.Sprint(answer), "NIGHTAGENT_MCP_READ_TOKEN_SHA256") {
		t.Errorf("token: %d %v", status, answer)
	}
}

// The settings API saves switches and webhooks, but no token and no command.
func TestSettingsGuardMCP(t *testing.T) {
	e := connectEngine(t, func(c config) {
		c["mcp"]["hooks"] = []hookConfig{{ID: "old", Events: []string{"run_finished"}, Command: []string{"/usr/bin/tell"}}}
	})
	got := captureEvents(t)
	save := func(mcp map[string]any) (int, string) {
		status, answer := connectCall(t, e, "PUT", "/api/settings", map[string]any{"mcp": mcp})
		return status, fmt.Sprint(answer)
	}
	hook := func(more map[string]any) map[string]any {
		base := map[string]any{"id": "new", "events": []string{"step_done"}}
		for name, value := range more {
			base[name] = value
		}
		return base
	}
	for want, mcp := range map[string]map[string]any{
		"mcp.hook_commands can only":     {"hook_commands": true},
		"write_token_sha256 cannot":      {"write_token_sha256": strings.Repeat("a", 64)},
		"read_token_sha256 cannot":       {"read_token_sha256": strings.Repeat("a", 64)},
		"only when mcp.hook_commands is": {"hooks": []any{hook(map[string]any{"command": []string{"/bin/sh"}})}},
		"mcp.hooks: new needs either":    {"hooks": []any{hook(nil)}},
	} {
		if status, answer := save(mcp); status != http.StatusBadRequest || !strings.Contains(answer, want) {
			t.Errorf("%v: %d %s, want %q", mcp, status, answer, want)
		}
	}
	old := map[string]any{"id": "old", "events": []string{"step_failed"}, "command": []string{"/usr/bin/tell"}}
	status, answer := save(map[string]any{"assistant": false, "write_token_sha256": maskedSecret, "hook_commands": false, "hooks": []any{old, hook(map[string]any{"url": "https://example.com/secret-path"})}})
	if status != http.StatusOK || len(e.s.hooks()) != 2 || e.s.flag("mcp", "assistant") {
		t.Fatalf("save: %d %s", status, answer)
	}
	if records := fmt.Sprint(got.named("settings.changed")); !strings.Contains(records, "new (webhook)") || strings.Contains(records, "secret-path") || strings.Contains(records, "/usr/bin/tell") {
		t.Errorf("records: %s", records)
	}
	again, err := loadSettings(e.s.file)
	must(t, err)
	if hooks := again.hooks(); len(hooks) != 2 || hooks[1].URL != "https://example.com/secret-path" {
		t.Errorf("saved: %+v", hooks)
	}
}

func TestConnectTestsAHook(t *testing.T) {
	script, out := hookScript(t, "echo heard\n")
	e := connectEngine(t, func(c config) {
		c["mcp"]["hook_commands"] = true
		c["mcp"]["hooks"] = []hookConfig{{ID: "tell", Off: true, Events: []string{"step_failed"}, Command: []string{script, "{message}"}}}
	})
	status, answer := connectCall(t, e, "POST", "/api/connect/hook", map[string]any{"id": "tell"})
	if outcome, _ := answer["outcome"].(map[string]any); status != http.StatusOK || outcome["ok"] != true || outcome["test"] != true || answer["output"] != "heard" {
		t.Fatalf("test: %d %v", status, answer)
	}
	raw, err := os.ReadFile(out)
	if must(t, err); !strings.Contains(string(raw), "arg This is a test. Step example.md of run example-run ended: failed.") {
		t.Errorf("the command got %s", raw)
	}
	if _, view := connectCall(t, e, "GET", "/api/connect", nil); !strings.Contains(fmt.Sprint(view["hooks"]), "ok:true") {
		t.Errorf("hooks: %v", view["hooks"])
	}
}
