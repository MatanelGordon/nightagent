package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// mcpTestEngine is an idle engine with the endpoint on and both tokens made.
func mcpTestEngine(t *testing.T, extra func(config)) (e *engine, read, write string) {
	t.Helper()
	forgetEnds()
	read, readDigest, err := newMCPToken("read")
	must(t, err)
	write, writeDigest, err := newMCPToken("write")
	must(t, err)
	e = idleEngine(t, quietSettings(t, func(c config) {
		c["mcp"]["enabled"] = true
		c["mcp"]["read_token_sha256"] = readDigest
		c["mcp"]["write_token_sha256"] = writeDigest
		if extra != nil {
			extra(c)
		}
	}))
	return e, read, write
}

func bearer(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

// modernBody is a request of 2026-07-28 and modernHeaders are what goes with it.
func modernBody(method string, params map[string]any) string {
	all := map[string]any{"_meta": map[string]any{mcpMetaVersion: mcpModernVersion, mcpMetaCapabilities: map[string]any{}}}
	for key, value := range params {
		if meta, ok := value.(map[string]any); ok && key == "_meta" {
			for name, v := range meta {
				all["_meta"].(map[string]any)[name] = v
			}
			continue
		}
		all[key] = value
	}
	return string(encodeJSON(map[string]any{"jsonrpc": "2.0", "id": 7, "method": method, "params": all}, false))
}

func modernHeaders(r *http.Request, token, method string, params map[string]any) {
	bearer(token)(r)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("MCP-Protocol-Version", mcpModernVersion)
	r.Header.Set("Mcp-Method", method)
	if field := mcpNamed[method]; field != "" {
		r.Header.Set("Mcp-Name", mcpHeaderValue(fmt.Sprint(params[field])))
	}
}

// oldBody is a request of the versions before 2026-07-28, without their headers.
func oldBody(method, params string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"` + method + `","params":{` + params + `}}`
}

type mcpAnswer struct {
	ID     json.RawMessage `json:"id"`
	Result map[string]any  `json:"result"`
	Error  *mcpErrorBody   `json:"error"`
}

// askMCP sends one request of 2026-07-28 and reads its answer, also when it
// comes at the end of an event stream.
func askMCP(t *testing.T, e *engine, token, method string, params map[string]any) (int, mcpAnswer) {
	t.Helper()
	response := send(e, "POST", "/mcp", modernBody(method, params), func(r *http.Request) { modernHeaders(r, token, method, params) })
	return response.Code, lastMCPAnswer(t, response.Body.String())
}

func lastMCPAnswer(t *testing.T, body string) mcpAnswer {
	t.Helper()
	text := body
	for line := range strings.Lines(body) {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			text = data
		}
	}
	var answer mcpAnswer
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		t.Fatalf("%v in %s", err, body)
	}
	return answer
}

// callTool calls a tool and returns the text of its result.
func callTool(t *testing.T, e *engine, token, tool string, args map[string]any) (text string, failed bool) {
	t.Helper()
	status, answer := askMCP(t, e, token, "tools/call", map[string]any{"name": tool, "arguments": args})
	if status != 200 || answer.Error != nil {
		t.Fatalf("%s %v answered %d %+v", tool, args, status, answer.Error)
	}
	return toolText(t, answer)
}

func toolText(t *testing.T, answer mcpAnswer) (text string, failed bool) {
	t.Helper()
	content, _ := answer.Result["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("content: %+v", answer.Result)
	}
	text, _ = content[0].(map[string]any)["text"].(string)
	failed, _ = answer.Result["isError"].(bool)
	return text, failed
}

func TestMCPTokens(t *testing.T) {
	seen := map[string]bool{}
	for _, scope := range []string{"read", "write"} {
		token, digest, err := newMCPToken(scope)
		must(t, err)
		if len(token) < 50 || !strings.HasPrefix(token, map[string]string{"read": "nightagent_ro_", "write": "nightagent_rw_"}[scope]) || len(digest) != 64 || seen[token] {
			t.Errorf("%s token of %d characters, digest %s", scope, len(token), digest)
		}
		seen[token] = true
		if hiddenText := hideForms("a line with " + token + " in it"); strings.Contains(hiddenText, token[20:]) {
			t.Errorf("the scrubber keeps a %s token", scope)
		}
	}
	if _, _, err := newMCPToken("admin"); err == nil {
		t.Error("a token of an unknown scope was made")
	}
}

func TestMCPEndpointRefuses(t *testing.T) {
	e, read, write := mcpTestEngine(t, nil)
	body := oldBody("ping", "")
	tests := []struct {
		name   string
		method string
		body   string
		change func(*http.Request)
		status int
	}{
		{"no token", "POST", body, nil, 401},
		{"wrong token", "POST", body, bearer("nightagent_ro_" + strings.Repeat("x", 43)), 401},
		{"digest as token", "POST", body, bearer(e.s.str("mcp", "read_token_sha256")), 401},
		{"empty token", "POST", body, bearer(""), 401},
		{"another scheme", "POST", body, func(r *http.Request) { r.SetBasicAuth("nightagent", read) }, 401},
		{"get", "GET", "", bearer(read), 405},
		{"delete", "DELETE", "", bearer(read), 405},
		{"another origin", "POST", body, func(r *http.Request) { bearer(read)(r); r.Header.Set("Origin", "https://evil.example") }, 403},
		{"no origin of its own", "POST", body, func(r *http.Request) { bearer(read)(r); r.Header.Set("Origin", "null") }, 403},
		{"cross-site", "POST", body, func(r *http.Request) { bearer(read)(r); r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"another type", "POST", body, func(r *http.Request) { bearer(read)(r); r.Header.Set("Content-Type", "text/plain") }, 415},
		{"too large", "POST", `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("x", maxMCPBytes) + `"}}`, bearer(read), 413},
		{"no JSON", "POST", "hello", bearer(read), 400},
		{"own origin", "POST", body, func(r *http.Request) { bearer(read)(r); r.Header.Set("Origin", "http://"+r.Host) }, 200},
		{"read", "POST", body, bearer(read), 200},
		{"write", "POST", body, bearer(write), 200},
	}
	for _, test := range tests {
		response := send(e, test.method, "/mcp", test.body, test.change)
		if response.Code != test.status {
			t.Errorf("%s: %d %s, want %d", test.name, response.Code, response.Body, test.status)
		}
		if response.Code == 401 && !strings.HasPrefix(response.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: no Bearer challenge", test.name)
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: the answer may be stored", test.name)
		}
	}
}

// The endpoint is not there until it is switched on, and the UI password does
// not open it, nor does a token open the UI.
func TestMCPIsApartFromThePage(t *testing.T) {
	off := idleEngine(t, quietSettings(t, nil))
	if got := send(off, "POST", "/mcp", oldBody("ping", ""), nil).Code; got != 404 {
		t.Errorf("switched off it answers %d", got)
	}
	e, read, _ := mcpTestEngine(t, func(c config) {
		c["server"]["username"], c["server"]["password"], c["server"]["base_path"] = "night", "a long password", "/night"
	})
	tests := []struct {
		name, method, path string
		change             func(*http.Request)
		status             int
	}{
		{"password at the endpoint", "POST", "/night/mcp", func(r *http.Request) { r.SetBasicAuth("night", "a long password") }, 401},
		{"token at the endpoint", "POST", "/night/mcp", bearer(read), 200},
		{"token without the base path", "POST", "/mcp", bearer(read), 401},
		{"token at the page's API", "GET", "/night/api/settings", bearer(read), 401},
		{"token as the password", "GET", "/night/api/settings", func(r *http.Request) { r.SetBasicAuth("night", read) }, 401},
	}
	for _, test := range tests {
		if got := send(e, test.method, test.path, oldBody("ping", ""), test.change).Code; got != test.status {
			t.Errorf("%s: %d, want %d", test.name, got, test.status)
		}
	}
}

func TestMCPWrongTokenIsLogged(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	got := captureEvents(t)
	send(e, "POST", "/mcp", oldBody("ping", ""), nil)
	if refused := got.named("login.refused"); len(refused) != 0 {
		t.Errorf("a request without a token was logged: %+v", refused)
	}
	wrong := "nightagent_rw_" + strings.Repeat("w", 43)
	send(e, "POST", "/mcp", oldBody("ping", ""), bearer(wrong))
	refused := got.named("login.refused")
	if len(refused) != 1 || strings.Contains(fmt.Sprint(refused), wrong) || strings.Contains(fmt.Sprint(refused), read) {
		t.Fatalf("records: %+v", refused)
	}
}

func TestMCPLegacyHandshake(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	for asked, want := range map[string]string{"2025-06-18": "2025-06-18", "2025-11-25": "2025-11-25", "2024-11-05": "2025-11-25", mcpModernVersion: "2025-11-25"} {
		response := send(e, "POST", "/mcp", oldBody("initialize", `"protocolVersion":"`+asked+`","capabilities":{},"clientInfo":{"name":"x","version":"1"}`), bearer(read))
		answer := lastMCPAnswer(t, response.Body.String())
		if response.Code != 200 || answer.Result["protocolVersion"] != want {
			t.Errorf("initialize with %s: %d %+v", asked, response.Code, answer)
		}
		if text, _ := answer.Result["instructions"].(string); !strings.Contains(text, "night_wait") || strings.Count(text, "\n") != 3 {
			t.Errorf("instructions: %q", text)
		}
		if _, has := answer.Result["capabilities"].(map[string]any)["tools"]; !has {
			t.Errorf("capabilities: %+v", answer.Result["capabilities"])
		}
	}
	if response := send(e, "POST", "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, bearer(read)); response.Code != 202 || response.Body.Len() != 0 {
		t.Errorf("a notification: %d %s", response.Code, response.Body)
	}
	// An unknown method is an answer, not a 404, which older clients take for a lost session.
	response := send(e, "POST", "/mcp", oldBody("prompts/list", ""), bearer(read))
	if answer := lastMCPAnswer(t, response.Body.String()); response.Code != 200 || answer.Error == nil || answer.Error.Code != mcpNoMethod {
		t.Errorf("unknown method: %d %+v", response.Code, answer)
	}
}

func TestMCPDiscover(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	status, answer := askMCP(t, e, read, "server/discover", nil)
	if status != 200 || answer.Error != nil {
		t.Fatalf("%d %+v", status, answer.Error)
	}
	text := string(encodeJSON(answer.Result, false))
	for _, part := range []string{`"supportedVersions":["2026-07-28"`, `"tools":{}`, `"io.modelcontextprotocol/events":{}`, `"ttlMs":`, `"cacheScope":"private"`, `"instructions":"`, `"resultType":"complete"`, `"name":"nightagent"`} {
		if !strings.Contains(text, part) {
			t.Errorf("the answer lacks %s: %s", part, text)
		}
	}
	if status, answer = askMCP(t, e, read, "initialize", nil); status != 404 || answer.Error.Code != mcpNoMethod {
		t.Errorf("initialize of 2026-07-28: %d %+v", status, answer.Error)
	}
}

func TestMCPToolList(t *testing.T) {
	e, read, write := mcpTestEngine(t, nil)
	names := func(token string) (names []string, words int) {
		_, answer := askMCP(t, e, token, "tools/list", nil)
		for _, tool := range answer.Result["tools"].([]any) {
			tool := tool.(map[string]any)
			names = append(names, tool["name"].(string))
			schema := tool["inputSchema"].(map[string]any)
			if schema["type"] != "object" || schema["additionalProperties"] != false {
				t.Errorf("schema of %s: %v", tool["name"], schema)
			}
			words += len(encodeJSON(tool, false))
			if len(tool["description"].(string)) > 1000 {
				t.Errorf("the description of %s is long", tool["name"])
			}
		}
		return names, words
	}
	if got, _ := names(read); strings.Contains(strings.Join(got, " "), "night_plan") || strings.Contains(strings.Join(got, " "), "night_confirm") {
		t.Errorf("a read token sees %v", got)
	}
	got, size := names(write)
	if len(got) > 6 {
		t.Errorf("%d tools: %v", len(got), got)
	}
	if size > 6500 { // about 1,600 tokens, with the schemas
		t.Errorf("the tools take %d characters", size)
	}
	for _, name := range got {
		if !strings.HasPrefix(name, "night_") {
			t.Errorf("name %s", name)
		}
	}
}

func TestMCPGate(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC)
	gate := newMCPGate()
	gate.now = func() time.Time { return now }
	var leaves []func()
	for i := range mcpOpenRequests {
		leave, _, err := gate.enter("a")
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		leaves = append(leaves, leave)
	}
	if _, _, err := gate.enter("a"); err == nil {
		t.Fatal("one more open request was let in")
	}
	if _, _, err := gate.enter("b"); err != nil {
		t.Fatalf("another token: %v", err)
	}
	for _, leave := range leaves {
		leave()
		leave() // twice counts once
	}
	count := 0
	for ; count < 1000; count++ {
		leave, _, err := gate.enter("a")
		if err != nil {
			break
		}
		leave()
	}
	if count == 0 || count > mcpRequestsPerMinute {
		t.Fatalf("%d more requests in the same minute", count)
	}
	_, wait, err := gate.enter("a")
	if err == nil || wait <= 0 {
		t.Fatalf("wait %v, %v", wait, err)
	}
	now = now.Add(wait)
	if leave, _, err := gate.enter("a"); err != nil {
		t.Fatalf("after the wait: %v", err)
	} else {
		leave()
	}
}

func TestMCPRateLimitAnswer(t *testing.T) {
	e, read, write := mcpTestEngine(t, nil)
	status := 200
	var response *httptest.ResponseRecorder
	for i := 0; status == 200 && i < 1000; i++ {
		response = send(e, "POST", "/mcp", oldBody("ping", ""), bearer(read))
		status = response.Code
	}
	if status != 429 || response.Header().Get("Retry-After") == "" || !strings.Contains(response.Body.String(), "requests") {
		t.Fatalf("%d %v %s", status, response.Header(), response.Body)
	}
	if got := send(e, "POST", "/mcp", oldBody("ping", ""), bearer(write)).Code; got != 200 {
		t.Errorf("the other token: %d", got)
	}
}

// openMCP starts a request on a real connection and returns its messages.
func openMCP(t *testing.T, server *httptest.Server, token, method string, params map[string]any) (messages <-chan map[string]any, stop func()) {
	t.Helper()
	req, err := http.NewRequest("POST", server.URL+"/mcp", strings.NewReader(modernBody(method, params)))
	must(t, err)
	modernHeaders(req, token, method, params)
	response, err := server.Client().Do(req)
	must(t, err)
	if kind := response.Header.Get("Content-Type"); response.StatusCode != 200 || !strings.HasPrefix(kind, "text/event-stream") {
		t.Fatalf("%s answered %d %s", method, response.StatusCode, kind)
	}
	got := make(chan map[string]any, 64)
	go func() {
		defer close(got)
		lines := bufio.NewScanner(response.Body)
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				var message map[string]any
				if json.Unmarshal([]byte(data), &message) == nil {
					got <- message
				}
			}
		}
	}()
	return got, func() { _ = response.Body.Close() }
}

// nextMCP waits for the next message of a stream.
func nextMCP(t *testing.T, messages <-chan map[string]any) map[string]any {
	t.Helper()
	select {
	case message, open := <-messages:
		if !open {
			t.Fatal("the stream ended")
		}
		return message
	case <-time.After(10 * time.Second):
		t.Fatal("no message")
	}
	return nil
}
