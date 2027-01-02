package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// The extra headers and the extra body of a model: what a gateway or a model
// server wants besides the token and the usual fields. The values of the
// headers are secrets, and no error of this file holds one.

const (
	extraHeadersMost      = 32
	extraHeaderNameChars  = 100
	extraHeaderValueBytes = 8192
	extraHeadersBytes     = 16384
	extraBodyBytes        = 16384   // without the spaces between its parts
	extraBodyTextBytes    = 1 << 20 // with them
	extraBodyDepth        = 32
)

var (
	headerToken = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
	// The HTTP connection depends on these, or the reader of the answer does.
	refusedHeaders = []string{"host", "content-length", "content-type", "content-encoding", "transfer-encoding", "connection", "keep-alive", "accept-encoding", "upgrade", "http2-settings", "te", "trailer", "expect"}
	// NightAgent reads the answer by these, and the model has its own field.
	refusedBodyKeys = []string{"model", "messages", "stream", "stream_options", "response_format", "n"}
	// NightAgent sends these, and the extra body may change them or leave them out.
	ownBodyKeys = []string{"temperature", "max_tokens", "reasoning", "reasoning_effort"}
	// secretHeader is the name of a header whose short values are hidden in the log too.
	secretHeader = regexp.MustCompile(`(?i)token|secret|pass|credential|key|auth|cookie|session|signature`)

	errHeadersShape = errors.New("must be a mapping of header names to texts")
	errBodyText     = errors.New("must be text that holds a JSON object")
	errBodySize     = fmt.Errorf("must have at most %d bytes", extraBodyBytes)
	errBodyDepth    = fmt.Errorf("must have at most %d levels", extraBodyDepth)
)

func isModelExtra(section, key string) bool {
	return section == "report" && (key == "extra_headers" || key == "extra_body")
}

// readModelExtra reads the value of one of the two settings as the file has it.
func readModelExtra(key string, value any) (any, error) {
	if key == "extra_headers" {
		return readExtraHeaders(value)
	}
	return readExtraBody(value)
}

// modelExtraFromEnvironment reads a variable: JSON, or YAML as in the file. The
// errors of YAML quote what they read, so they are not passed on.
func modelExtraFromEnvironment(key, raw string) (any, error) {
	if key == "extra_body" {
		return extraBodyFromEnvironment(raw)
	}
	if strings.TrimSpace(raw) == "" {
		return map[string]string{}, nil
	}
	if json.Valid([]byte(raw)) {
		headers, err := headersFromJSON([]byte(raw))
		if err != nil {
			return nil, err
		}
		return headers, checkExtraHeaders(headers)
	}
	var value any
	if yaml.Unmarshal([]byte(raw), &value) != nil {
		return nil, errHeadersShape
	}
	return readExtraHeaders(value)
}

// readExtraHeaders reads the headers of a file. It always gives a new map.
func readExtraHeaders(value any) (map[string]string, error) {
	headers := map[string]string{}
	switch v := value.(type) {
	case nil:
	case map[string]string:
		maps.Copy(headers, v)
	case map[string]any:
		for _, name := range sortedKeys(v) {
			text, ok := v[name].(string)
			if !ok {
				return nil, headerNotText(name)
			}
			headers[name] = text
		}
	default:
		return nil, errHeadersShape
	}
	return headers, checkExtraHeaders(headers)
}

func headerNotText(name string) error {
	return fmt.Errorf("%s must be text: put it in quotes", shownHeader(name))
}

// shownHeader is a name as an error shows it: one that is no header name in
// quotes, so that a line break in it stays in its line.
func shownHeader(name string) string {
	if headerToken.MatchString(name) {
		return cutText(name, extraHeaderNameChars)
	}
	return cutText(fmt.Sprintf("%q", name), extraHeaderNameChars)
}

// headersFromJSON reads the headers of a request. A plain decode would drop a
// name that is there twice.
func headersFromJSON(raw []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil, errHeadersShape
	}
	headers := map[string]string{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, errHeadersShape
		}
		name, _ := token.(string)
		if _, found := headerNamed(headers, name); found {
			return nil, headerTwice(name)
		}
		var value any
		if err = dec.Decode(&value); err != nil {
			return nil, errHeadersShape
		}
		text, ok := value.(string)
		if !ok {
			return nil, headerNotText(name)
		}
		headers[name] = text
	}
	return headers, nil
}

func headerTwice(name string) error {
	return fmt.Errorf("%s is there twice; upper and lower case make no difference", shownHeader(name))
}

// headerNamed finds a header without regard to case.
func headerNamed(headers map[string]string, name string) (string, bool) {
	for known, value := range headers {
		if strings.EqualFold(known, name) {
			return value, true
		}
	}
	return "", false
}

// restoreExtraHeaders reads the headers of a request and puts the saved value
// back for each mask. A mask never gets the value of another name.
func restoreExtraHeaders(raw []byte, saved map[string]string) (map[string]string, error) {
	headers, err := headersFromJSON(raw)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if headers[name] != maskedSecret {
			continue
		}
		value, found := headerNamed(saved, name)
		if !found {
			return nil, fmt.Errorf("enter the value of %s", shownHeader(name))
		}
		headers[name] = value
	}
	return headers, checkExtraHeaders(headers)
}

// retainsExtraHeaders says whether a request keeps a saved value. sent is false
// when it does not name the headers at all.
func retainsExtraHeaders(raw []byte, sent bool) bool {
	if !sent {
		return true
	}
	headers, err := headersFromJSON(raw)
	return err == nil && slices.Contains(slices.Collect(maps.Values(headers)), maskedSecret)
}

func checkExtraHeaders(headers map[string]string) error {
	if len(headers) > extraHeadersMost {
		return fmt.Errorf("must have at most %d headers", extraHeadersMost)
	}
	size := 0
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		if problem := extraHeaderProblem(name, headers[name]); problem != "" {
			return errors.New(problem)
		}
		lower := strings.ToLower(name)
		if seen[lower] {
			return headerTwice(name)
		}
		seen[lower] = true
		size += len(name) + len(headers[name])
	}
	if size > extraHeadersBytes {
		return fmt.Errorf("must have at most %d bytes together", extraHeadersBytes)
	}
	return nil
}

func extraHeaderProblem(name, value string) string {
	shown := shownHeader(name)
	lower := strings.ToLower(name)
	switch {
	case len(name) > extraHeaderNameChars || !headerToken.MatchString(name):
		return fmt.Sprintf("%s is no header name: use 1 to %d letters, digits and hyphens", shown, extraHeaderNameChars)
	case slices.Contains(refusedHeaders, lower) || strings.HasPrefix(lower, "proxy-"):
		return shown + " cannot be set, because the HTTP connection depends on it"
	case value == "":
		return shown + " needs a value"
	case len(value) > extraHeaderValueBytes:
		return fmt.Sprintf("the value of %s must have at most %d characters", shown, extraHeaderValueBytes)
	case strings.ContainsFunc(value, func(r rune) bool { return r != '\t' && (r < ' ' || r > '~') }):
		return "the value of " + shown + " may have only printable ASCII characters"
	case strings.Trim(value, " \t") != value:
		return "the value of " + shown + " must not begin or end with a space"
	}
	return ""
}

// applyExtraHeaders sets the headers of a request. Authorization takes the
// place of the one made from the token.
func applyExtraHeaders(header http.Header, extra map[string]string) {
	for name, value := range extra {
		header.Set(name, value)
	}
}

func publicExtraHeaders(headers map[string]string) map[string]string {
	public := make(map[string]string, len(headers))
	for name := range headers {
		public[name] = maskedSecret
	}
	return public
}

// extraHeaderSecrets are the values to hide. The log takes a value of 4 to 7
// characters only from a header whose name looks secret: a tenant "prod" would
// vanish from every line. An error of the model itself hides them all.
func extraHeaderSecrets(headers map[string]string, all bool) []string {
	var secrets []string
	for name, value := range headers {
		secret := secretHeader.MatchString(name)
		parts := []string{value}
		if _, credential, found := strings.Cut(value, " "); found && secret {
			parts = append(parts, strings.TrimSpace(credential)) // Bearer …, without its scheme
		}
		for _, part := range parts {
			if len(part) >= minEnvironmentSecret || len(part) >= minSettingSecret && (all || secret) {
				secrets = append(secrets, part)
			}
		}
	}
	return secrets
}

// extraHeadersMayMove refuses to send saved header values to another address,
// as connectionCredentialsAllowed does for the token.
func extraHeadersMayMove(oldURL, newURL string, had, has, retained bool, variable, urlVariable string) error {
	switch {
	case oldURL == newURL:
		return nil
	case variable != "" && has && urlVariable == "":
		return credentialsRequired(fmt.Sprintf("The extra headers in %s go only to a URL from the environment. Set %s too.", variable, strings.TrimSuffix(variable, "_EXTRA_HEADERS")+"_URL"))
	case retained && had:
		return credentialsRequired("Enter the values of the extra headers again before changing where they are sent.")
	}
	return nil
}

// readExtraBody reads the body of a file or a request, which is text there. A
// mapping of a file is text by now (modelBodiesAsText).
func readExtraBody(value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "", nil
	case string:
		return parseExtraBody(v)
	}
	return "", errBodyText
}

// parseExtraBody checks the text of a JSON object and gives it with an indent
// of two spaces. The order of its keys and the digits of its numbers stay.
func parseExtraBody(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	if len(text) > extraBodyTextBytes {
		return "", errBodySize
	}
	if !utf8.ValidString(text) {
		return "", errors.New("must be UTF-8 text")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(text)); err != nil {
		return "", fmt.Errorf("must be one JSON object: %w", err)
	}
	switch {
	case text[0] != '{':
		return "", errors.New("must be one JSON object")
	case compact.Len() > extraBodyBytes:
		return "", errBodySize
	case compact.String() == "{}":
		return "", nil
	}
	dec := json.NewDecoder(bytes.NewReader(compact.Bytes()))
	dec.UseNumber()
	if err := checkExtraBody(dec, 0); err != nil {
		return "", err
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, compact.Bytes(), "", "  "); err != nil {
		return "", err
	}
	return indented.String(), nil
}

// checkExtraBody walks one value of a JSON text whose syntax is right.
func checkExtraBody(dec *json.Decoder, depth int) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	open, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if depth++; depth > extraBodyDepth {
		return errBodyDepth
	}
	seen := map[string]bool{}
	for dec.More() {
		if open == '{' {
			if token, err = dec.Token(); err != nil {
				return err
			}
			key, _ := token.(string)
			if seen[key] {
				return fmt.Errorf("has the key %q twice", key)
			}
			seen[key] = true
			if depth == 1 && slices.ContainsFunc(refusedBodyKeys, func(refused string) bool { return strings.EqualFold(refused, key) }) {
				return fmt.Errorf("cannot have %s, which NightAgent needs for itself", key)
			}
		}
		if err = checkExtraBody(dec, depth); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

// withExtraBody merges the extra body into the JSON of a chat request. The extra
// body wins, objects are merged key by key, and null for a field that NightAgent
// sends leaves it out.
func withExtraBody(own []byte, extra string) ([]byte, error) {
	if extra == "" {
		return own, nil
	}
	body, err := decodeBody(own)
	if err != nil {
		return nil, err
	}
	added, err := decodeBody([]byte(extra))
	if err != nil {
		return nil, err
	}
	merged, err := mergeBodies(body, added)
	if err != nil {
		return nil, err
	}
	for _, key := range ownBodyKeys {
		if value, sent := added[key]; sent && string(value) == "null" {
			delete(merged, key)
		}
	}
	return json.Marshal(merged)
}

// decodeBody leaves the values as they are written: a server can read the order of
// the keys in a response schema, and a number keeps its digits.
func decodeBody(raw []byte) (map[string]json.RawMessage, error) {
	var body map[string]json.RawMessage
	return body, json.Unmarshal(raw, &body)
}

func mergeBodies(own, extra map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	merged := maps.Clone(own)
	for key, value := range extra {
		if before := merged[key]; isJSONObject(before) && isJSONObject(value) {
			inner, err := decodeBody(before)
			if err != nil {
				return nil, err
			}
			added, err := decodeBody(value)
			if err != nil {
				return nil, err
			}
			if inner, err = mergeBodies(inner, added); err != nil {
				return nil, err
			}
			if value, err = json.Marshal(inner); err != nil {
				return nil, err
			}
		}
		merged[key] = value
	}
	return merged, nil
}

func isJSONObject(raw json.RawMessage) bool { return len(raw) > 0 && raw[0] == '{' }

// extraBodyKeys are the keys at the top of a body, for records that must not
// have its values.
func extraBodyKeys(text string) []string {
	body, err := decodeBody([]byte(text))
	if err != nil {
		return []string{}
	}
	return slices.Sorted(maps.Keys(body))
}

// extraBodyNames is the setting in the log: its keys, or the value as it is
// when there is none.
func extraBodyNames(value any) any {
	if text, ok := value.(string); ok && text != "" {
		return extraBodyKeys(text)
	}
	return value
}
