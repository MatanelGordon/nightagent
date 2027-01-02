package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

// The JSON-RPC layer of the MCP endpoint: one message in, one answer out. Two
// generations of the protocol share the endpoint. 2026-07-28 keeps no state
// between requests: each one names its version in params._meta and repeats its
// method and name in headers. Earlier versions begin with initialize.

const (
	mcpModernVersion = "2026-07-28"

	mcpMetaVersion      = "io.modelcontextprotocol/protocolVersion"
	mcpMetaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	mcpMetaServer       = "io.modelcontextprotocol/serverInfo"
	mcpMetaSubscription = "io.modelcontextprotocol/subscriptionId"

	mcpParseError     = -32700
	mcpInvalidRequest = -32600
	mcpNoMethod       = -32601
	mcpInvalidParams  = -32602
	mcpInternal       = -32603
	mcpHeaderMismatch = -32020
	mcpBadVersion     = -32022
	mcpNotFound       = -32023
	mcpForbidden      = -32024
	mcpExhausted      = -32025
	mcpUnsupported    = -32026
)

// mcpVersions are the versions this server speaks, newest first. The first is
// the only one without initialize.
var mcpVersions = []string{mcpModernVersion, "2025-11-25", "2025-06-18"}

// mcpNamed are the methods that repeat a field of their params in Mcp-Name.
var mcpNamed = map[string]string{
	"tools/call": "name", "prompts/get": "name", "resources/read": "uri",
	"events/poll": "name", "events/stream": "name", "events/subscribe": "name", "events/unsubscribe": "name",
}

// mcpError is a refusal of the protocol, not of a tool. Status is its HTTP status.
type mcpError struct {
	Status  int
	Code    int
	Message string
	Data    any
}

func (e *mcpError) Error() string { return e.Message }

func mcpFail(status, code int, format string, args ...any) *mcpError {
	return &mcpError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// mcpRequest is one message of a client.
type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`

	legacy   bool            // it speaks a version from before 2026-07-28
	progress json.RawMessage // the progress token, when the client wants progress
}

func (r *mcpRequest) notification() bool { return len(r.ID) == 0 }

// mcpParams are the params every method may have.
type mcpParams struct {
	Name string                     `json:"name"`
	URI  string                     `json:"uri"`
	Meta map[string]json.RawMessage `json:"_meta"`
}

// parseMCP reads one message and checks what the protocol asks of its headers.
// The request is returned with the error too, so that the answer can carry its id.
func parseMCP(body []byte, h http.Header) (*mcpRequest, error) {
	if trimmed := bytes.TrimLeft(body, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
		return nil, mcpFail(http.StatusBadRequest, mcpInvalidRequest, "Send one JSON-RPC message per request, not a list.")
	}
	req := &mcpRequest{}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(req); err != nil || dec.Decode(new(any)) != io.EOF || !utf8.Valid(body) {
		return nil, mcpFail(http.StatusBadRequest, mcpParseError, "The request is not one JSON value.")
	}
	if req.JSONRPC != "2.0" || req.Method == "" || !validMCPID(req.ID) {
		return nil, mcpFail(http.StatusBadRequest, mcpInvalidRequest, `Send a JSON-RPC 2.0 request with "method" and a text or number as "id".`)
	}
	var params mcpParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return req, mcpFail(http.StatusBadRequest, mcpInvalidParams, "params must be an object.")
		}
	}
	if token := params.Meta["progressToken"]; validMCPID(token) {
		req.progress = token
	}
	return req, req.checkVersion(params, h)
}

// validMCPID says whether an id is absent, a text or a number. null is neither.
func validMCPID(id json.RawMessage) bool {
	if len(id) == 0 {
		return true
	}
	return id[0] == '"' || id[0] == '-' || id[0] >= '0' && id[0] <= '9'
}

// checkVersion decides which generation of the protocol a request speaks, and
// refuses headers that do not say the same as the body.
func (r *mcpRequest) checkVersion(params mcpParams, h http.Header) error {
	header := strings.TrimSpace(h.Get("MCP-Protocol-Version"))
	raw, named := params.Meta[mcpMetaVersion]
	if !named && header != mcpModernVersion {
		r.legacy = true
		if header != "" && !slices.Contains(mcpVersions, header) {
			return unknownMCPVersion(header)
		}
		return nil
	}
	if r.notification() { // It gets no answer, so there is nothing to negotiate.
		return nil
	}
	var asked string
	if !named || json.Unmarshal(raw, &asked) != nil || asked == "" {
		return mcpFail(http.StatusBadRequest, mcpInvalidParams, "params._meta needs %s.", mcpMetaVersion)
	}
	if header != asked {
		return mcpFail(http.StatusBadRequest, mcpHeaderMismatch, "The header MCP-Protocol-Version is %q, but the request says %q.", header, asked)
	}
	if asked != mcpModernVersion {
		return unknownMCPVersion(asked)
	}
	if capabilities := bytes.TrimSpace(params.Meta[mcpMetaCapabilities]); len(capabilities) == 0 || capabilities[0] != '{' {
		return mcpFail(http.StatusBadRequest, mcpInvalidParams, "params._meta needs %s.", mcpMetaCapabilities)
	}
	if got := mcpHeaderText(h.Get("Mcp-Method")); got != r.Method {
		return mcpFail(http.StatusBadRequest, mcpHeaderMismatch, "The header Mcp-Method is %q, but the request says %q.", got, r.Method)
	}
	field, has := mcpNamed[r.Method]
	if !has {
		return nil
	}
	want := params.Name
	if field == "uri" {
		want = params.URI
	}
	if got := mcpHeaderText(h.Get("Mcp-Name")); got != want || got == "" {
		return mcpFail(http.StatusBadRequest, mcpHeaderMismatch, "The header Mcp-Name is %q, but params.%s is %q.", got, field, want)
	}
	return nil
}

func unknownMCPVersion(asked string) *mcpError {
	issue := mcpFail(http.StatusBadRequest, mcpBadVersion, "NightAgent does not speak MCP version %q.", asked)
	issue.Data = map[string]any{"supported": mcpVersions, "requested": asked}
	return issue
}

// mcpHeaderText is the value of a header, which a client wraps as
// =?base64?…?= when it has other characters than plain ASCII.
func mcpHeaderText(value string) string {
	value = strings.TrimSpace(value)
	inner, wrapped := strings.CutPrefix(value, "=?base64?")
	if !wrapped {
		return value
	}
	inner, wrapped = strings.CutSuffix(inner, "?=")
	if !wrapped {
		return value
	}
	decoded, err := base64.StdEncoding.DecodeString(inner)
	if err != nil {
		return value
	}
	return string(decoded)
}

// mcpHeaderValue is the reverse of mcpHeaderText, for the bridge.
func mcpHeaderValue(text string) string {
	plain := text == strings.TrimSpace(text) && !strings.HasPrefix(text, "=?base64?")
	for _, r := range text {
		plain = plain && r >= ' ' && r < 0x7f
	}
	if plain {
		return text
	}
	return "=?base64?" + base64.StdEncoding.EncodeToString([]byte(text)) + "?="
}

type mcpMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  any             `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpErrorBody   `json:"error,omitempty"`
}

type mcpErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// answer is a result in its envelope. What only 2026-07-28 knows is left out
// for the clients of earlier versions.
func (r *mcpRequest) answer(result map[string]any) []byte {
	body := make(map[string]any, len(result)+2)
	for key, value := range result {
		if r.legacy && (key == "ttlMs" || key == "cacheScope" || key == "resultType") {
			continue
		}
		body[key] = value
	}
	if !r.legacy {
		body["resultType"] = "complete"
		meta := map[string]any{mcpMetaServer: mcpServerInfo()}
		if given, ok := body["_meta"].(map[string]any); ok {
			for key, value := range given {
				meta[key] = value
			}
		}
		body["_meta"] = meta
	}
	return encodeJSON(mcpMessage{JSONRPC: "2.0", ID: r.ID, Result: body}, false)
}

func mcpServerInfo() map[string]any {
	return map[string]any{"name": "nightagent", "title": "NightAgent", "version": version}
}

// refusal is an error in its envelope. A request that could not be read has no id.
func (r *mcpRequest) refusal(issue *mcpError) []byte {
	id := json.RawMessage("null")
	if r != nil && len(r.ID) > 0 {
		id = r.ID
	}
	return encodeJSON(mcpMessage{JSONRPC: "2.0", ID: id, Error: &mcpErrorBody{Code: issue.Code, Message: issue.Message, Data: issue.Data}}, false)
}

// mcpNote is a notification of the server.
func mcpNote(method string, params any) []byte {
	return encodeJSON(mcpMessage{JSONRPC: "2.0", Method: method, Params: params}, false)
}
