package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Pure helpers for comparing Claude settings trees as encoding/json decodes
// them: objects are map[string]any and arrays are []any.

var secretKey = regexp.MustCompile(`(?i)token|secret|passw|credential|key|auth|cookie`)

const secretPrefix = "<<nightagent-secret-"

func secretPlaceholder(n int) string { return fmt.Sprintf("%s%d>>", secretPrefix, n) }

// gap is a value that one settings tree holds and another does not. conflict
// means the other tree holds a different value in that place.
type gap struct {
	path     string
	conflict bool
}

type skipNote struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type mergeProposal struct {
	Settings json.RawMessage `json:"settings"`
	Skipped  []skipNote      `json:"skipped"`
}

var fencedJSON = regexp.MustCompile("(?s)```(?:json)?[ \t]*\n(.*?)\n[ \t]*```")

// encodeJSON writes v without HTML escaping, so placeholders stay readable.
func encodeJSON(v any, indent bool) []byte {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if indent {
		encoder.SetIndent("", "  ")
	}
	if err := encoder.Encode(v); err != nil {
		return []byte(fmt.Sprint(v))
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func elementPath(path string, item any) string {
	return path + "[" + string(encodeJSON(item, false)) + "]"
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// leaves lists every leaf path of v, for values that are missing as a whole.
func leaves(v any, path string) []gap {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			return []gap{{path: path}}
		}
		var result []gap
		for _, key := range sortedKeys(x) {
			result = append(result, leaves(x[key], joinPath(path, key))...)
		}
		return result
	case []any:
		if len(x) == 0 {
			return []gap{{path: path}}
		}
		result := make([]gap, 0, len(x))
		for _, item := range x {
			result = append(result, gap{path: elementPath(path, item)})
		}
		return result
	default:
		return []gap{{path: path}}
	}
}

// gaps lists the values in want that have does not hold. Objects must hold
// every wanted key; arrays must hold every wanted element (an element may
// gain extra fields); other values must be equal.
func gaps(want, have any, path string) []gap {
	switch w := want.(type) {
	case map[string]any:
		h, ok := have.(map[string]any)
		if !ok {
			return []gap{{path: path, conflict: have != nil}}
		}
		var result []gap
		for _, key := range sortedKeys(w) {
			value, present := h[key]
			if !present {
				result = append(result, leaves(w[key], joinPath(path, key))...)
				continue
			}
			result = append(result, gaps(w[key], value, joinPath(path, key))...)
		}
		return result
	case []any:
		h, ok := have.([]any)
		if !ok {
			return []gap{{path: path, conflict: have != nil}}
		}
		var result []gap
		for _, item := range w {
			if !holdsElement(h, item) {
				result = append(result, gap{path: elementPath(path, item)})
			}
		}
		return result
	default:
		if reflect.DeepEqual(want, have) {
			return nil
		}
		return []gap{{path: path, conflict: have != nil}}
	}
}

func holdsElement(list []any, item any) bool {
	return slices.ContainsFunc(list, func(candidate any) bool { return len(gaps(item, candidate, "")) == 0 })
}

func pathsOf(list []gap) string {
	paths := make([]string, len(list))
	for i, g := range list {
		paths[i] = g.path
	}
	return strings.Join(paths, ", ")
}

func coveredBySkip(path string, skipped []skipNote) bool {
	return slices.ContainsFunc(skipped, func(note skipNote) bool {
		p := strings.TrimSpace(note.Path)
		return p != "" && (path == p || strings.HasPrefix(path, p+".") || strings.HasPrefix(path, p+"["))
	})
}

// redact returns a copy of v with secret-looking string values replaced by
// numbered placeholders (in sorted path order) and the values to restore.
func redact(v any) (any, map[string]string) {
	secrets := map[string]string{}
	var walk func(v any, key string) any
	walk = func(v any, key string) any {
		switch x := v.(type) {
		case map[string]any:
			copied := make(map[string]any, len(x))
			for _, k := range sortedKeys(x) {
				copied[k] = walk(x[k], k)
			}
			return copied
		case []any:
			copied := make([]any, len(x))
			for i, item := range x {
				copied[i] = walk(item, key)
			}
			return copied
		case string:
			if key == "" || !secretKey.MatchString(key) {
				return x
			}
			placeholder := secretPlaceholder(len(secrets) + 1)
			secrets[placeholder] = x
			return placeholder
		default:
			return x
		}
	}
	return walk(v, ""), secrets
}

// restoreSecrets returns a copy of v with each placeholder put back to its
// secret. It works on decoded values, so JSON escapes in Claude's answer
// cannot hide a placeholder.
func restoreSecrets(v any, secrets map[string]string) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		copied := make(map[string]any, len(x))
		for key, item := range x {
			restored, err := restoreSecrets(item, secrets)
			if err != nil {
				return nil, err
			}
			copied[key] = restored
		}
		return copied, nil
	case []any:
		copied := make([]any, len(x))
		for i, item := range x {
			restored, err := restoreSecrets(item, secrets)
			if err != nil {
				return nil, err
			}
			copied[i] = restored
		}
		return copied, nil
	case string:
		if secret, ok := secrets[x]; ok {
			return secret, nil
		}
		if strings.Contains(x, secretPrefix) {
			return nil, errors.New("Claude's proposal holds a hidden-secret placeholder in the wrong place")
		}
		return x, nil
	default:
		return x, nil
	}
}

// parseProposal finds the merge JSON in Claude's answer: a fenced json block
// first, then the outermost braces.
func parseProposal(answer string) (mergeProposal, error) {
	var candidates []string
	if match := fencedJSON.FindStringSubmatch(answer); match != nil {
		candidates = append(candidates, match[1])
	}
	if start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}"); start >= 0 && end > start {
		candidates = append(candidates, answer[start:end+1])
	}
	for _, candidate := range candidates {
		var proposal mergeProposal
		if json.Unmarshal([]byte(candidate), &proposal) == nil && len(proposal.Settings) > 0 {
			return proposal, nil
		}
	}
	return mergeProposal{}, errors.New("Claude's answer did not contain the merge JSON")
}

// checkMerge accepts a merge only when every current value survived and every
// wanted value is present, kept as the user's conflicting choice, or skipped
// by Claude with a reason.
func checkMerge(current, wanted map[string]any, merged any, skipped []skipNote) error {
	if lost := gaps(current, merged, ""); len(lost) > 0 {
		return fmt.Errorf("Claude's merge would remove or change your settings at %s", pathsOf(lost))
	}
	conflicts := map[string]bool{}
	for _, g := range gaps(wanted, current, "") {
		conflicts[g.path] = g.conflict
	}
	var unmet []gap
	for _, g := range gaps(wanted, merged, "") {
		if !conflicts[g.path] && !coveredBySkip(g.path, skipped) {
			unmet = append(unmet, g)
		}
	}
	if len(unmet) > 0 {
		return fmt.Errorf("Claude's merge left out %s without giving a reason", pathsOf(unmet))
	}
	return nil
}
