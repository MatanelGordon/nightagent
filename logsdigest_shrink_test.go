package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Hiding makes a text shorter: each secret becomes the 8 characters of
// [hidden]. A row hides a window of its text and then cuts it, so a window
// full of copies of a long secret must not leave so little that the cut
// reaches the secret that the window split (A7, "also when it lies across a
// cut"). The tests put copies of a long token at every distance from the
// window's edge.

// logDigestTestToken is a token of n characters in which no part of 10
// characters repeats, so that any piece of it that a row shows is found.
// Tokens of two lengths share no such part either.
func logDigestTestToken(n int) string {
	var b strings.Builder
	b.WriteString("eyJ")
	for i := 0; b.Len() < n; i++ {
		sum := sha256.Sum256([]byte(fmt.Sprint(n, i)))
		b.WriteString(hex.EncodeToString(sum[:]))
	}
	return b.String()[:n]
}

// logDigestTestPiece is a piece of 10 characters of the token that text
// shows, or "".
func logDigestTestPiece(token, text string) string {
	for i := 0; i+10 <= len(token); i++ {
		if strings.Contains(text, token[i:i+10]) {
			return token[i : i+10]
		}
	}
	return ""
}

// logDigestTestCopies are the lines of each path that makes a row, whose text
// is pad, then copies of token with sep between them, more than fill both
// windows of the digest.
func logDigestTestCopies(t *testing.T, token string, pad int, sep string) map[string][]string {
	t.Helper()
	copies := 2*(logDigestMessage+logDigestSlack)/len(token) + 3
	text := strings.Repeat("x", pad) + strings.TrimSuffix(strings.Repeat(token+sep, copies), sep)
	value := logDigestTestJSON(t, text)
	lines := map[string][]string{
		"said":        {`{"type":"assistant","message":{"content":[{"type":"text","text":` + value + `}]}}`},
		"thought":     {`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":` + value + `}]}}`},
		"tool input":  {`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":` + value + `}}]}}`},
		"tool result": {`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t9","content":` + value + `,"is_error":true}]}}`},
		"ok result":   {`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t8","content":` + value + `,"is_error":false}]}}`},
		"failed turn": {`{"type":"result","subtype":"error_during_execution","is_error":true,"result":` + value + `}`},
		"failed call": {
			`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Bash","input":{"command":` + value + `}}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t2","content":"exit 1","is_error":true}]}}`,
		},
		"codex problem": {`{"type":"error","message":` + value + `}`},
		"pi reply":      {`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":` + value + `}]}}`},
	}
	if !strings.Contains(sep, "\n") {
		lines["stderr"] = []string{"[stderr] " + text}
		lines["output line"] = []string{text}
		lines["NightAgent"] = []string{"[NightAgent] " + text}
	}
	return lines
}

func testLogDigestSecretsRepeated(t *testing.T, size, step int, sep string) {
	token := logDigestTestToken(size)
	for pad := 0; pad <= size; pad += step * logDigestTestSlower { // every distance, or a tenth of them under the race detector
		for name, lines := range logDigestTestCopies(t, token, pad, sep) {
			d := logDigestOpen(0, newScrubber([]string{token}))
			for _, line := range lines {
				for _, part := range d.line([]byte(line), nil) {
					shown, err := json.Marshal(map[string]any{"message": part.message, "data": part.data})
					must(t, err)
					if piece := logDigestTestPiece(token, string(shown)); piece != "" {
						t.Fatalf("a token of %d characters, %d before it, %q between copies, %s: the row %s shows %q: %s", size, pad, sep, name, part.event.Name, piece, shown)
					}
				}
			}
		}
	}
}

func TestLogDigestSecretsRepeatedShortJoined(t *testing.T) {
	testLogDigestSecretsRepeated(t, 153, 1, "")
}
func TestLogDigestSecretsRepeatedShortSpaced(t *testing.T) {
	testLogDigestSecretsRepeated(t, 153, 1, " ")
}
func TestLogDigestSecretsRepeatedShortLines(t *testing.T) {
	testLogDigestSecretsRepeated(t, 153, 1, "\n")
}
func TestLogDigestSecretsRepeatedLongJoined(t *testing.T) {
	testLogDigestSecretsRepeated(t, 800, 7, "")
}
func TestLogDigestSecretsRepeatedLongSpaced(t *testing.T) {
	testLogDigestSecretsRepeated(t, 800, 7, " ")
}
func TestLogDigestSecretsRepeatedLongLines(t *testing.T) {
	testLogDigestSecretsRepeated(t, 800, 7, "\n")
}

// TestLogRangeSecretsRepeated: the cases of the reviewers through a range,
// with the token in the environment: one line of standard error with 29
// copies of a token of 153 characters, and an answer with 6 lines of a token
// of 800.
func TestLogRangeSecretsRepeated(t *testing.T) {
	short, long := logDigestTestToken(153), logDigestTestToken(800)
	t.Setenv("NIGHTAGENT_TEST_GATEWAY_TOKEN", short)
	t.Setenv("NIGHTAGENT_TEST_JWT_TOKEN", long)
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	answer := logDigestTestJSON(t, strings.TrimSpace(strings.Repeat(long+"\n", 6)))
	logReadTestSession(t, s, place, []string{
		"[stderr] " + strings.Repeat(short, 29),
		`{"type":"assistant","message":{"content":[{"type":"text","text":` + answer + `}]}}`,
	}, []int64{logReadTestDay.UnixMilli(), logReadTestDay.Add(time.Second).UnixMilli()}, time.Time{})
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{place}})
	encoded, err := json.Marshal(rows)
	must(t, err)
	if len(rows) != 2 {
		t.Fatalf("%d rows: %s", len(rows), encoded)
	}
	for _, token := range []string{short, long} {
		if piece := logDigestTestPiece(token, string(encoded)); piece != "" {
			t.Errorf("the range shows %q of a token of %d characters: %.400s", piece, len(token), encoded)
		}
	}
}

// TestLogDigestSecretsLong: a known secret longer than the window of a row,
// even than twice the window, at the start of a text or across the window's
// edge, is hidden whole.
func testLogDigestSecretsLong(t *testing.T, size int) {
	pads := []int{0, 100, 299, 4395, 4396, 4397, 8792}
	if logDigestTestSlower > 1 {
		pads = []int{0, 4396} // the race detector is slow
	}
	token := logDigestTestToken(size)
	for _, sep := range []string{"", " ", "\n"} {
		for _, pad := range pads {
			for name, lines := range logDigestTestCopies(t, token, pad, sep) {
				d := logDigestOpen(0, newScrubber([]string{token}))
				for _, line := range lines {
					for _, part := range d.line([]byte(line), nil) {
						shown, err := json.Marshal(map[string]any{"message": part.message, "data": part.data})
						must(t, err)
						if piece := logDigestTestPiece(token, string(shown)); piece != "" {
							t.Fatalf("a token of %d characters, %d before it, %q between copies, %s: the row %s shows %q: %.200s", size, pad, sep, name, part.event.Name, piece, shown)
						}
					}
				}
			}
		}
	}
}

func TestLogDigestSecretsLong9K(t *testing.T)   { testLogDigestSecretsLong(t, 9<<10) }
func TestLogDigestSecretsLong20K(t *testing.T)  { testLogDigestSecretsLong(t, 20<<10) }
func TestLogDigestSecretsLong100K(t *testing.T) { testLogDigestSecretsLong(t, 100<<10) }

// TestLogRangeSecretsLong: the same through a range, with tokens of the
// environment of 9, 20 and 100 KB, on standard error and in an answer.
func TestLogRangeSecretsLong(t *testing.T) {
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	var tokens, lines []string
	var ms []int64
	for i, size := range []int{9 << 10, 20 << 10, 100 << 10} {
		token := logDigestTestToken(size)
		tokens = append(tokens, token)
		t.Setenv(fmt.Sprintf("NIGHTAGENT_TEST_LONG%d_TOKEN", i), token)
		said := logDigestTestJSON(t, token+"\nThat was the token; the build went on and passed all tests.")
		lines = append(lines, `{"type":"assistant","message":{"content":[{"type":"text","text":`+said+`}]}}`, "[stderr] export TOKEN="+token+" && make test")
		ms = append(ms, logReadTestDay.Add(time.Duration(2*i)*time.Second).UnixMilli(), logReadTestDay.Add(time.Duration(2*i+1)*time.Second).UnixMilli())
	}
	logReadTestSession(t, s, place, lines, ms, time.Time{})
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{place}})
	encoded, err := json.Marshal(rows)
	must(t, err)
	if len(rows) != len(lines) {
		t.Fatalf("%d rows for %d lines", len(rows), len(lines))
	}
	for _, token := range tokens {
		if piece := logDigestTestPiece(token, string(encoded)); piece != "" {
			t.Errorf("the range shows %q of a token of %d characters: %q", piece, len(token), logReadTestMessages(rows))
		}
	}
}

// TestLogDigestFormsLong: the form of a key whose value is longer than the
// window, at the end of a command's output, is hidden too. The window at the
// end began inside the value, behind "Bearer", so the form was not seen.
func TestLogDigestFormsLong(t *testing.T) {
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	for _, size := range []int{9000, 20000, 100000} {
		for _, after := range []string{"\n< HTTP/1.1 401 Unauthorized", ""} {
			token := logDigestTestToken(size)
			e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
			output := logDigestTestJSON(t, "* Connected to api.example.com\n> GET /v1/items HTTP/1.1\n> Authorization: Bearer "+token+after)
			lines := []string{
				`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"curl -v https://api.example.com/v1/items"}}]}}`,
				`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":` + output + `,"is_error":true}]}}`,
			}
			logReadTestSession(t, s, place, lines, []int64{logReadTestDay.UnixMilli(), logReadTestDay.Add(time.Second).UnixMilli()}, time.Time{})
			_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{place}})
			for _, row := range rows {
				b, _ := json.Marshal(row.Data)
				if piece := logDigestTestPiece(token, row.Message+string(b)); piece != "" {
					t.Errorf("%d characters, %q after: row %s shows %q", size, after, row.Event, piece)
				}
			}
		}
	}
}
