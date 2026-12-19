package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Lines with their secrets hidden for the full text of a row and the ZIP: a
// line of JSON keeps its keys and their order, and each of its texts is hidden
// after it was decoded.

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
// object hidden by names, when names is given.
func logRawHideNames(line []byte, s, names *scrubber) (string, bool) {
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
			switch {
			case key && outer:
				field = v
			case !key && outer && names != nil && (field == "run" || field == "step" || field == "schedule"):
				v = names.fresh().text(v)
			case !key:
				v = s.fresh().text(v)
			}
			b.WriteString(recordJSON(v))
		case nil:
			b.WriteString("null")
		default:
			b.WriteString(recordJSON(v))
		}
	}
	return b.String(), len(stack) == 0 && b.Len() > 0
}
