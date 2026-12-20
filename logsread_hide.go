package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Lines with their secrets hidden for the full text of a row and the ZIP: a
// line of JSON keeps its shape and the order of its keys, and each of its
// texts, keys too, is hidden after it was decoded.

// logRawHideLine is a line with its secrets hidden. A line of JSON keeps its
// keys and their order, and every text in it is hidden after it was read, so
// that a secret with a quote or a backslash is found too.
func logRawHideLine(line []byte, s *scrubber) string {
	if hidden, ok := logRawHideJSON(line, s); ok {
		return hidden
	}
	return s.line(string(line))
}

// logRawHideRecord is a line of NightAgent's own log with its secrets hidden:
// its run, step and schedule as the log hides names (logReadNames).
func logRawHideRecord(line []byte, s, names *scrubber) string {
	if hidden, ok := logRawHideNames(line, s, names); ok {
		return hidden
	}
	return s.line(string(line))
}

// logRawHideJSON writes a value of JSON again with each text hidden.
func logRawHideJSON(line []byte, s *scrubber) (string, bool) {
	return logRawHideNames(line, s, nil)
}

// logRawHideNames is logRawHideJSON, with the run, step and schedule of an
// object hidden by names, when names is given. Keys are hidden as texts are,
// but the outer keys of a record, which NightAgent writes.
func logRawHideNames(line []byte, s, names *scrubber) (string, bool) {
	return logRawWalk(line, func(text string, key, outer bool, field string) string {
		switch {
		case key && outer && names != nil:
			return text // a key of a record, which NightAgent writes
		case key:
			return s.fresh().text(text)
		case outer && names != nil && (field == "run" || field == "step" || field == "schedule"):
			return names.fresh().text(text)
		default:
			return s.fresh().text(text)
		}
	})
}

// logRawHideKeyed is a line of JSON of a step log with its secrets hidden, its
// texts in their order through the scrubber of the file (logRawKeyText).
func logRawHideKeyed(line []byte, s *scrubber) string {
	hidden, ok := logRawWalk(line, func(text string, key, outer bool, field string) string {
		if key {
			return s.fresh().text(text)
		}
		return logRawKeyText(s, text)
	})
	if !ok {
		return s.line(string(line))
	}
	return hidden
}

// logRawKeyText hides a text of a line of JSON with the scrubber of its file,
// which carries a private key from one text to the next, as a harness may
// stream the lines of a key in several lines of JSON. Inside a key, a text of
// key lines is hidden, and one beside them, such as the name of the event,
// leaves the key open; the key ends with its END line, or with a plain line
// of the file that is no key line.
func logRawKeyText(s *scrubber, text string) string {
	switch {
	case !s.inKey && !strings.Contains(text, "PRIVATE KEY"):
		return s.fresh().text(text)
	case !s.inKey, keyEnd.MatchString(text):
		return s.text(text) // a key that begins here stays open for the texts after it
	case logRawKeyLines(text):
		return hidden
	default:
		return s.fresh().text(text)
	}
}

// logRawKeyLines says whether each line of a text belongs to a private key.
func logRawKeyLines(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if !isKeyBody(line) {
			return false
		}
	}
	return true
}

// logRawWalk writes a value of JSON again with each of its texts as hide gives
// it: key says that the text is a key of an object, outer that it is in the
// outer object, whose last key is field.
func logRawWalk(line []byte, hide func(text string, key, outer bool, field string) string) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	var b strings.Builder
	type level struct {
		object bool
		count  int
	}
	var stack []level
	field := "" // the last key of the object itself
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", false
		}
		key := false
		if n := len(stack); n > 0 {
			top := &stack[n-1]
			_, closing := token.(json.Delim)
			closing = closing && (token == json.Delim('}') || token == json.Delim(']'))
			if !closing {
				key = top.object && top.count%2 == 0
				switch {
				case key && top.count > 0, !top.object && top.count > 0:
					b.WriteByte(',')
				case top.object && !key:
					b.WriteByte(':')
				}
				top.count++
			}
		}
		switch v := token.(type) {
		case json.Delim:
			b.WriteString(v.String())
			if v == '{' || v == '[' {
				stack = append(stack, level{object: v == '{'})
			} else {
				stack = stack[:len(stack)-1]
			}
		case string:
			outer := len(stack) == 1
			if key && outer {
				field = v
			}
			b.WriteString(recordJSON(hide(v, key, outer, field)))
		case nil:
			b.WriteString("null")
		default:
			b.WriteString(recordJSON(v))
		}
	}
	return b.String(), len(stack) == 0 && b.Len() > 0
}
