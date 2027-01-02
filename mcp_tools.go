package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// The tools of the MCP endpoint: their list, the check of their arguments, and
// the form of their results. A tool's schema is also what its arguments are
// checked against, so a client reads exactly what is asked of it.

const mcpResultChars = 48_000 // about 12,000 tokens; the tools page long before

type mcpTool struct {
	name, title, about string
	args               map[string]any // the properties of its schema
	needs              []string       // the arguments that must be there
	hints              map[string]any // annotations
	writes             bool           // only with a read-write token
	hidden             func(*settings) bool
	run                func(*mcpCall, json.RawMessage) (any, error)
}

func (t *mcpTool) schema() map[string]any {
	schema := map[string]any{"type": "object", "properties": t.args, "additionalProperties": false}
	if len(t.needs) > 0 {
		schema["required"] = t.needs
	}
	return schema
}

// mcpTools are in the order that clients show them.
func mcpTools() []*mcpTool { return []*mcpTool{lookTool, waitTool, askTool, planTool, confirmTool} }

func (c *mcpCall) toolList() []map[string]any {
	list := []map[string]any{}
	for _, tool := range mcpTools() {
		if c.offers(tool) {
			list = append(list, map[string]any{"name": tool.name, "title": tool.title, "description": tool.about, "inputSchema": tool.schema(), "annotations": tool.hints})
		}
	}
	return list
}

func (c *mcpCall) offers(tool *mcpTool) bool {
	return (!tool.writes || c.caller.writes()) && (tool.hidden == nil || !tool.hidden(c.settings()))
}

// toolError is a failure that the calling model can do something about.
type toolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Next    string `json:"next,omitempty"`
}

func (e *toolError) Error() string { return e.Message }

func toolFail(code, next, format string, args ...any) *toolError {
	return &toolError{Code: code, Message: fmt.Sprintf(format, args...), Next: next}
}

// toolNext is what to do about the errors of the parts that the tools stand on.
var toolNext = map[string]string{
	"queue_changed":     "Call night_plan again.",
	"not_found":         "Call night_look to see what there is.",
	"list_changed":      "Ask again without cursor.",
	"run_active":        "Wait for the active run with night_wait, or see it with night_look what=run run=latest.",
	"nothing_scheduled": "Add a prompt first, with night_plan action=add.",
	"start_busy":        "Try again in a few seconds.",
	"name_taken":        "Choose another name.",
}

// callTool runs a tool. What the tool refuses is a result with isError, so that
// the calling model reads it; what the protocol refuses is an error.
func (c *mcpCall) callTool() (map[string]any, error) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(c.req.Params, &params); err != nil {
		return nil, mcpFail(http.StatusBadRequest, mcpInvalidParams, "tools/call needs name and arguments.")
	}
	at := slices.IndexFunc(mcpTools(), func(t *mcpTool) bool { return t.name == params.Name })
	if at < 0 {
		status := http.StatusBadRequest
		if c.req.legacy {
			status = http.StatusOK
		}
		return nil, mcpFail(status, mcpInvalidParams, "There is no tool %q.", params.Name)
	}
	tool := mcpTools()[at]
	if tool.writes && !c.caller.writes() {
		return toolRefusal(toolFail("read_only", "Ask the user for a read-write token, from Settings, Connect an AI.", "This access token may only read, so %s is not allowed.", tool.name)), nil
	}
	args, err := checkedArgs(tool, params.Arguments)
	var value any
	if err == nil {
		value, err = tool.run(c, args)
	}
	if err != nil {
		if c.ctx.Err() != nil {
			return nil, nil
		}
		return c.toolFailure(tool, err)
	}
	if value == nil {
		return nil, nil
	}
	return toolResult(toolValue(value), false), nil
}

// toolFailure turns an error into a result. One that nobody foresaw goes to the
// log, and the client is only told so.
func (c *mcpCall) toolFailure(tool *mcpTool, err error) (map[string]any, error) {
	var known *toolError
	var issue *scheduleError
	switch {
	case errors.As(err, &known):
		return toolRefusal(known), nil
	case errors.Is(err, errMCPRevoked):
		return toolRefusal(toolFail("revoked", "Ask the user for the new token.", "This access token was taken back.")), nil
	case errors.As(err, &issue):
		return toolRefusal(toolFail(issue.Code, toolNext[issue.Code], "%s", issue.Message)), nil
	}
	return nil, fmt.Errorf("%s: %w", tool.name, err)
}

func toolRefusal(issue *toolError) map[string]any {
	return toolResult(toolValue(map[string]any{"error": issue}), true)
}

func toolResult(text string, failed bool) map[string]any {
	result := map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}
	if failed {
		result["isError"] = true
	}
	return result
}

// toolValue is a result as text with its secrets hidden: a text as it is,
// anything else as JSON without spaces.
func toolValue(value any) string {
	text, plain := value.(string)
	if plain {
		text = events.scrubber().text(text)
	} else {
		decoded, err := decodedJSON(encodeJSON(value, false))
		if err != nil {
			return `{"error":{"code":"internal_error","message":"The result could not be written."}}`
		}
		if text = hiddenJSON(decoded, events.scrubber()); len(text) > mcpResultChars { // Half of a JSON text is none.
			return `{"error":{"code":"too_large","message":"The result is too large to show at once.","next":"Look at one step with night_look what=step, or use a smaller limit."}}`
		}
	}
	return cutText(text, mcpResultChars)
}

func decodedJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	return value, nil
}

// checkedArgs checks the arguments of a call against the schema of the tool. An
// argument that is null counts as left out, because some clients send every
// argument that they know of.
func checkedArgs(tool *mcpTool, raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	value, err := decodedJSON(raw)
	args, isObject := value.(map[string]any)
	if err != nil || !isObject {
		return nil, badArgument("The arguments must be a JSON object.")
	}
	for name, arg := range args {
		if arg == nil {
			delete(args, name)
		}
	}
	if err = checkValue("", tool.schema(), args); err != nil {
		return nil, err
	}
	return encodeJSON(args, false), nil
}

func badArgument(format string, args ...any) *toolError {
	return toolFail("bad_argument", "Correct the arguments and call again.", format, args...)
}

// checkValue checks a value against the part of JSON Schema that the tools use.
func checkValue(at string, schema map[string]any, value any) error {
	switch schema["type"] {
	case "object":
		return checkObject(at, schema, value)
	case "array":
		list, ok := value.([]any)
		if !ok {
			return badArgument("%s must be a list.", at)
		}
		if most, limited := schema["maxItems"].(int); limited && len(list) > most {
			return badArgument("%s may have at most %d items.", at, most)
		}
		for i, item := range list {
			if err := checkValue(fmt.Sprintf("%s[%d]", at, i), schema["items"].(map[string]any), item); err != nil {
				return err
			}
		}
	case "integer":
		number, ok := value.(json.Number)
		n, err := number.Int64()
		if !ok || err != nil {
			return badArgument("%s must be a whole number.", at)
		}
		least, most := int64(schema["minimum"].(int)), int64(schema["maximum"].(int))
		if n < least || n > most {
			return badArgument("%s must be from %d to %d.", at, least, most)
		}
	case "string":
		text, ok := value.(string)
		if !ok {
			return badArgument("%s must be text.", at)
		}
		if choices, limited := schema["enum"].([]string); limited && !slices.Contains(choices, text) {
			return badArgument("%s must be one of %s, not %q.", at, strings.Join(choices, ", "), cutText(text, 40))
		}
		if most, limited := schema["maxLength"].(int); limited && utf8.RuneCountInString(text) > most {
			return badArgument("%s may have at most %d characters.", at, most)
		}
	}
	return nil
}

func checkObject(at string, schema map[string]any, value any) error {
	object, ok := value.(map[string]any)
	if !ok {
		return badArgument("%s must be an object.", at)
	}
	known := schema["properties"].(map[string]any)
	if at != "" {
		at += "."
	}
	names := make([]string, 0, len(object))
	for name := range object {
		names = append(names, name)
	}
	sort.Strings(names) // so that the same call has the same error
	for _, name := range names {
		property, exists := known[name].(map[string]any)
		if !exists {
			return badArgument("There is no argument %s%s. The arguments are %s.", at, cutText(name, 40), strings.Join(keysOf(known), ", "))
		}
		if err := checkValue(at+name, property, object[name]); err != nil {
			return err
		}
	}
	needs, _ := schema["required"].([]string)
	for _, name := range needs {
		if _, given := object[name]; !given {
			return badArgument("%s%s is missing.", at, name)
		}
	}
	return nil
}

func keysOf(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// The kinds of arguments.

func textArg(about string) map[string]any {
	return map[string]any{"type": "string", "description": about, "maxLength": 400}
}

func longTextArg(about string, most int) map[string]any {
	return map[string]any{"type": "string", "description": about, "maxLength": most}
}

func choiceArg(about string, choices ...string) map[string]any {
	arg := map[string]any{"type": "string", "enum": choices}
	if about != "" {
		arg["description"] = about
	}
	return arg
}

func numberArg(about string, least, most int) map[string]any {
	return map[string]any{"type": "integer", "description": about, "minimum": least, "maximum": most}
}

func listArg(about string, most int, item map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": about, "maxItems": most, "items": item}
}
