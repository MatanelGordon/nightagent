package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// The extra body in the settings file: a text, or a plain YAML mapping that is
// turned into the text it says. That happens on the nodes of the file, because a
// decoded value has lost the digits of long numbers.

// plainNumber is a number that JSON writes in the same way.
var plainNumber = regexp.MustCompile(`^-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?$`)

// decodeSettings is yaml.Unmarshal of a settings file, with every extra_body as
// text. A file without one takes the plain way.
func decodeSettings(content []byte) (map[string]any, error) {
	var document map[string]any
	if !bytes.Contains(content, []byte("extra_body")) {
		return document, yaml.Unmarshal(content, &document)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(content, &root); err != nil {
		return nil, err
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return document, yaml.Unmarshal(content, &document)
	}
	if err := modelBodiesAsText(root.Content[0]); err != nil {
		return nil, err
	}
	return document, root.Decode(&document)
}

func modelBodiesAsText(document *yaml.Node) error {
	if err := bodyAsText(nodeValue(document, "report")); err != nil {
		return fmt.Errorf("report.extra_body: %w", err)
	}
	models := behindAlias(nodeValue(document, "models"))
	if models == nil || models.Kind != yaml.SequenceNode {
		return nil
	}
	for i, item := range models.Content {
		if err := bodyAsText(item); err != nil {
			raw := map[string]any{}
			if id := behindAlias(nodeValue(item, "id")); id != nil && id.Kind == yaml.ScalarNode {
				raw["id"] = id.Value
			}
			return fmt.Errorf("%s: %w", modelSettingName(i, raw, "extra_body"), err)
		}
	}
	return nil
}

// bodyAsText replaces the mapping extra_body of a section or a model by its text.
func bodyAsText(section *yaml.Node) error {
	value := nodeValue(section, "extra_body")
	body := behindAlias(value)
	if body == nil || body.Kind != yaml.MappingNode {
		return nil
	}
	text, err := extraBodyFromNode(body)
	if err != nil {
		return err
	}
	*value = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: text, Anchor: value.Anchor, Line: value.Line, Column: value.Column}
	return nil
}

func behindAlias(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

// nodeValue is the value of a key of a mapping, or nil.
func nodeValue(mapping *yaml.Node, key string) *yaml.Node {
	mapping = behindAlias(mapping)
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if name := mapping.Content[i]; name.Kind == yaml.ScalarNode && name.Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// extraBodyFromNode is the JSON text of a YAML mapping, checked as any other.
func extraBodyFromNode(node *yaml.Node) (string, error) {
	var b bytes.Buffer
	if err := writeBodyNode(&b, node, 0); err != nil {
		return "", err
	}
	return parseExtraBody(b.String())
}

// writeBodyNode writes a node as JSON. Each step writes something, so the limit
// also ends a file whose aliases multiply, and the depth one that holds itself.
func writeBodyNode(b *bytes.Buffer, node *yaml.Node, depth int) error {
	node = behindAlias(node)
	if b.Len() > extraBodyBytes {
		return errBodySize
	}
	if node.Kind == yaml.ScalarNode {
		text, err := bodyScalar(node)
		b.WriteString(text)
		return err
	}
	if depth++; depth > extraBodyDepth {
		return errBodyDepth
	}
	if node.Kind == yaml.SequenceNode && node.ShortTag() == "!!seq" {
		b.WriteByte('[')
		for i, item := range node.Content {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := writeBodyNode(b, item, depth); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	}
	if node.Kind != yaml.MappingNode || node.ShortTag() != "!!map" {
		return fmt.Errorf("has a value that JSON does not know, in line %d", node.Line)
	}
	b.WriteByte('{')
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := behindAlias(node.Content[i])
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || isPlainNumber(key) {
			return fmt.Errorf("has a key that is not text, in line %d: put it in quotes", key.Line)
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(encodeJSON(key.Value, false))
		b.WriteByte(':')
		if err := writeBodyNode(b, node.Content[i+1], depth); err != nil {
			return err
		}
	}
	b.WriteByte('}')
	return nil
}

// isPlainNumber finds a number without quotes, also one that is too large for
// YAML, which takes it for text.
func isPlainNumber(node *yaml.Node) bool {
	return node.Style == 0 && plainNumber.MatchString(node.Value)
}

func bodyScalar(node *yaml.Node) (string, error) {
	if isPlainNumber(node) {
		return node.Value, nil
	}
	switch node.ShortTag() {
	case "!!str":
		return string(encodeJSON(node.Value, false)), nil
	case "!!null":
		return "null", nil
	case "!!bool":
		return strings.ToLower(node.Value), nil
	}
	return "", fmt.Errorf("has a value that JSON cannot write, in line %d: put it in quotes, or write a number as 31 or 1.5", node.Line)
}

// extraBodyFromEnvironment reads a variable: JSON, or a YAML mapping as in the file.
func extraBodyFromEnvironment(raw string) (string, error) {
	text, problem := parseExtraBody(raw)
	if problem == nil || json.Valid([]byte(raw)) || errors.Is(problem, errBodySize) {
		return text, problem
	}
	var root yaml.Node
	if yaml.Unmarshal([]byte(raw), &root) != nil || len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return "", problem
	}
	return extraBodyFromNode(root.Content[0])
}

// modelExtrasForFile leaves out the extras that are not set: the release before
// refuses a file that has them.
func modelExtrasForFile(values map[string]any) map[string]any {
	written := maps.Clone(values)
	if headers, err := readExtraHeaders(values["extra_headers"]); err == nil && len(headers) == 0 {
		delete(written, "extra_headers")
	}
	if text, err := readExtraBody(values["extra_body"]); err == nil {
		delete(written, "extra_body")
		if text != "" {
			written["extra_body"] = text
		}
	}
	return written
}
