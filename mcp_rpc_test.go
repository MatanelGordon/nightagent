package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// mcpBody is a request as a client of 2026-07-28 sends it.
func mcpBody(method, params string) string {
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`
	if params != "" {
		params += ","
	}
	return `{"jsonrpc":"2.0","id":7,"method":"` + method + `","params":{` + params + meta + `}}`
}

func mcpHeaders(pairs ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(pairs); i += 2 {
		h.Set(pairs[i], pairs[i+1])
	}
	return h
}

func TestMCPRequestParsing(t *testing.T) {
	modern := func(method string, more ...string) http.Header {
		return mcpHeaders(append([]string{"MCP-Protocol-Version", "2026-07-28", "Mcp-Method", method}, more...)...)
	}
	tests := []struct {
		name    string
		body    string
		headers http.Header
		status  int // 0 when the request is good
		code    int
		says    string
		legacy  bool
	}{
		{name: "modern call", body: mcpBody("tools/call", `"name":"night_look"`), headers: modern("tools/call", "Mcp-Name", "night_look")},
		{name: "encoded name", body: mcpBody("resources/read", `"uri":"nightagent://v1/é"`), headers: modern("resources/read", "Mcp-Name", "=?base64?bmlnaHRhZ2VudDovL3YxL8Op?=")},
		{name: "legacy initialize", body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`, headers: mcpHeaders(), legacy: true},
		{name: "legacy call", body: `{"jsonrpc":"2.0","id":"a","method":"tools/list"}`, headers: mcpHeaders("MCP-Protocol-Version", "2025-06-18"), legacy: true},
		{name: "not JSON", body: `{`, headers: mcpHeaders(), status: 400, code: -32700},
		{name: "batch", body: `[{"jsonrpc":"2.0","id":1,"method":"ping"}]`, headers: mcpHeaders(), status: 400, code: -32600, says: "one JSON-RPC message"},
		{name: "two values", body: `{"jsonrpc":"2.0","id":1,"method":"ping"}{}`, headers: mcpHeaders(), status: 400, code: -32700},
		{name: "wrong version of JSON-RPC", body: `{"jsonrpc":"1.0","id":1,"method":"ping"}`, headers: mcpHeaders(), status: 400, code: -32600},
		{name: "null id", body: `{"jsonrpc":"2.0","id":null,"method":"ping"}`, headers: mcpHeaders(), status: 400, code: -32600},
		{name: "object id", body: `{"jsonrpc":"2.0","id":{},"method":"ping"}`, headers: mcpHeaders(), status: 400, code: -32600},
		{name: "a response", body: `{"jsonrpc":"2.0","id":1,"result":{}}`, headers: mcpHeaders(), status: 400, code: -32600},
		{name: "method header missing", body: mcpBody("tools/list", ""), headers: mcpHeaders("MCP-Protocol-Version", "2026-07-28"), status: 400, code: -32020, says: "Mcp-Method"},
		{name: "method header differs", body: mcpBody("tools/list", ""), headers: modern("tools/call"), status: 400, code: -32020, says: "Mcp-Method"},
		{name: "name header missing", body: mcpBody("tools/call", `"name":"night_look"`), headers: modern("tools/call"), status: 400, code: -32020, says: "Mcp-Name"},
		{name: "name header differs", body: mcpBody("tools/call", `"name":"night_look"`), headers: modern("tools/call", "Mcp-Name", "night_plan"), status: 400, code: -32020, says: "Mcp-Name"},
		{name: "version header differs", body: mcpBody("tools/list", ""), headers: mcpHeaders("MCP-Protocol-Version", "2025-11-25", "Mcp-Method", "tools/list"), status: 400, code: -32020, says: "MCP-Protocol-Version"},
		{name: "version header alone", body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, headers: modern("tools/list"), status: 400, code: -32602, says: "protocolVersion"},
		{name: "capabilities missing", body: `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`, headers: modern("tools/list"), status: 400, code: -32602, says: "clientCapabilities"},
		{name: "unknown version", body: strings.ReplaceAll(mcpBody("tools/list", ""), "2026-07-28", "2031-01-01"), headers: mcpHeaders("MCP-Protocol-Version", "2031-01-01", "Mcp-Method", "tools/list"), status: 400, code: -32022},
		{name: "unknown legacy version", body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, headers: mcpHeaders("MCP-Protocol-Version", "2019-01-01"), status: 400, code: -32022},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req, err := parseMCP([]byte(test.body), test.headers)
			if test.status == 0 {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if req.legacy != test.legacy {
					t.Fatalf("legacy is %v", req.legacy)
				}
				return
			}
			var issue *mcpError
			if !errors.As(err, &issue) {
				t.Fatalf("error is %v, want an mcpError", err)
			}
			if issue.Status != test.status || issue.Code != test.code || !strings.Contains(issue.Message, test.says) {
				t.Fatalf("answered %d %d %q, want %d %d with %q", issue.Status, issue.Code, issue.Message, test.status, test.code, test.says)
			}
		})
	}
}

// A client that is told its version is unknown can choose one of the list.
func TestMCPUnknownVersionNamesTheKnownOnes(t *testing.T) {
	_, err := parseMCP([]byte(strings.ReplaceAll(mcpBody("tools/list", ""), "2026-07-28", "2031-01-01")), mcpHeaders("MCP-Protocol-Version", "2031-01-01", "Mcp-Method", "tools/list"))
	var issue *mcpError
	if !errors.As(err, &issue) {
		t.Fatalf("error: %v", err)
	}
	encoded, marshalErr := json.Marshal(issue.Data)
	must(t, marshalErr)
	if want := `{"requested":"2031-01-01","supported":["2026-07-28","2025-11-25","2025-06-18"]}`; string(encoded) != want {
		t.Fatalf("data is %s, want %s", encoded, want)
	}
}

// A notification has no id and gets no answer, in either era.
func TestMCPNotificationHasNoID(t *testing.T) {
	req, err := parseMCP([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), mcpHeaders())
	must(t, err)
	if !req.notification() {
		t.Fatal("a message without id is not a notification")
	}
}

func TestMCPAnswerEnvelope(t *testing.T) {
	modern := &mcpRequest{ID: json.RawMessage(`"a"`)}
	var got struct {
		JSONRPC string         `json:"jsonrpc"`
		ID      string         `json:"id"`
		Result  map[string]any `json:"result"`
	}
	must(t, json.Unmarshal(modern.answer(map[string]any{"tools": []any{}}), &got))
	if got.JSONRPC != "2.0" || got.ID != "a" || got.Result["resultType"] != "complete" {
		t.Fatalf("envelope: %+v", got)
	}
	meta, _ := got.Result["_meta"].(map[string]any)
	server, _ := meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
	if server["name"] != "nightagent" || server["version"] != version {
		t.Fatalf("server info: %v", got.Result["_meta"])
	}

	legacy := &mcpRequest{ID: json.RawMessage(`3`), legacy: true}
	if text := string(legacy.answer(map[string]any{"tools": []any{}, "ttlMs": 5, "cacheScope": "private"})); text != `{"jsonrpc":"2.0","id":3,"result":{"tools":[]}}` {
		t.Fatalf("a client of an earlier version got %s", text)
	}
}
