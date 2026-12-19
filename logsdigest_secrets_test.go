package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The digest hides a secret before it cuts or folds a text, in every path that
// makes a row: blanks and control characters before a secret must not pull the
// part that a cut left over into the 300 characters that a row shows.

// logDigestTestSecret is a secret of the settings in the tests below.
const logDigestTestSecret = `s3cr3t"T0KEN-abcdefghijklmnop`

// logDigestTestBehind is a text whose first logDigestMessage+logDigestSlack
// characters end one character before the end of the secret, with blanks or
// control characters in between that a row folds into one space.
func logDigestTestBehind(gap string) string {
	pad := logDigestMessage + logDigestSlack - 1 - (len(logDigestTestSecret) - 1)
	return "x" + strings.Repeat(gap, pad) + logDigestTestSecret
}

// logDigestTestJSON is a text as a value of JSON.
func logDigestTestJSON(t *testing.T, text string) string {
	t.Helper()
	b, err := json.Marshal(text)
	must(t, err)
	return string(b)
}

func TestLogDigestSecrets(t *testing.T) {
	const prefix = "s3cr3t" // the start of the secret, which no row may show
	for _, gap := range []string{" ", "\t", "\x01", "\r", " \n"} {
		text := logDigestTestBehind(gap)
		value := logDigestTestJSON(t, text)
		lines := map[string]string{
			"stderr":        "[stderr] " + text,
			"output line":   text,
			"NightAgent":    "[NightAgent] " + text,
			"said":          `{"type":"assistant","message":{"content":[{"type":"text","text":` + value + `}]}}`,
			"thought":       `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":` + value + `}]}}`,
			"tool input":    `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":` + value + `}}]}}`,
			"tool result":   `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t9","content":` + value + `,"is_error":false}]}}`,
			"codex problem": `{"type":"error","message":` + value + `}`,
			"pi reply":      `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":` + value + `}]}}`,
		}
		for name, line := range lines {
			if strings.Contains(gap, "\n") && !strings.HasPrefix(line, "{") {
				continue // a plain line has no newline
			}
			d := logDigestOpen(0, newScrubber([]string{logDigestTestSecret}))
			for _, part := range d.line([]byte(line), nil) {
				shown, err := json.Marshal(map[string]any{"message": part.message, "data": part.data})
				must(t, err)
				if strings.Contains(string(shown), prefix) {
					t.Errorf("%s behind %q: the row shows the secret: %s", name, gap, shown)
				}
			}
		}
	}
}

// TestLogDigestSecretsElsewhere hides what a row takes from a line without a
// text of its own: the type of a line the digest does not know, and the model
// that a session.finished repeats.
func TestLogDigestSecretsElsewhere(t *testing.T) {
	d := logDigestOpen(0, newScrubber([]string{logDigestTestSecret}))
	value := logDigestTestJSON(t, logDigestTestSecret)
	lines := []string{
		`{"type":"weird ` + value[1:len(value)-1] + `"}`,
		`{"type":"assistant","message":{"model":` + value + `,"content":[{"type":"image ` + value[1:len(value)-1] + `"}]}}`,
		`{"type":"message_end","message":{"role":` + value + `}}`,
		`{"type":"result","subtype":"success","num_turns":1,"duration_ms":5}`,
	}
	for _, line := range lines {
		for _, part := range d.line([]byte(line), nil) {
			shown, err := json.Marshal(map[string]any{"message": part.message, "data": part.data})
			must(t, err)
			if strings.Contains(string(shown), "T0KEN") {
				t.Errorf("%s: the row shows the secret: %s", part.event.Name, shown)
			}
		}
	}
}
