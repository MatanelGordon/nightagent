package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// The session of each row (decision D13): a resumed attempt keeps its session,
// a fresh one gets a new one, lines before the harness says its id belong to it,
// and a record of NightAgent has none.

func logIDsTestInit(id string) string {
	return fmt.Sprintf(`{"type":"system","subtype":"init","session_id":%q,"model":"m"}`, id)
}

const (
	logIDsTestFresh  = "[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)"
	logIDsTestResume = "[NightAgent] attempt at 2026-12-18T17:10:00+02:00 (resuming: true)"
	logIDsTestSaid   = `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`
)

// logIDsTestNight writes a night: 01a resumes once and keeps its session
// although its second attempt says nothing; 02a loses its saved session and
// starts fresh; 03a prints plain text; and one record of NightAgent.
func logIDsTestNight(t *testing.T) (*engine, []string) {
	t.Helper()
	night := logReadTestRun("2026-12-18_1700", "01a-resume.md", "02a-lost.md", "03a-plain.md")
	e, s := logReadTestEngine(t, night)
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	logReadTestFile(t, s, logReadTestDay, logReadTestRecord(logReadTestDay.Add(time.Second), "run.started", where{}, "the night began", nil))
	logReadTestSession(t, s, where{Run: night.ID, Step: "01a-resume.md"}, []string{
		logIDsTestFresh, stderrMark + "warming up", logIDsTestInit("sess-A"), logIDsTestSaid,
		logIDsTestResume, logIDsTestSaid,
	}, []int64{ms(10), ms(11), ms(12), ms(13), ms(20), ms(21)}, time.Time{})
	logReadTestSession(t, s, where{Run: night.ID, Step: "02a-lost.md"}, []string{
		"[NightAgent] attempt at 2026-12-18T17:00:30+02:00 (resuming: true)", logIDsTestSaid,
		"[NightAgent] " + logDigestLost, logIDsTestInit("sess-B"), logIDsTestSaid,
	}, []int64{ms(30), ms(31), ms(32), ms(33), ms(34)}, time.Time{})
	logReadTestSession(t, s, where{Run: night.ID, Step: "03a-plain.md"}, []string{logIDsTestFresh, "plain words"}, []int64{ms(40), ms(41)}, time.Time{})
	return e, nil
}

func logIDsTestSessions(rows []logRow) []string {
	var got []string
	for _, row := range rows {
		got = append(got, fmt.Sprintf("%s/%s/%s", row.Step, strings.TrimPrefix(row.Message, "Attempt "), row.Session))
	}
	return got
}

func TestLogRowSessions(t *testing.T) {
	e, _ := logIDsTestNight(t)
	q := logQuery{From: logReadTestDay, To: logReadTestDay.Add(time.Minute), App: true, AllSteps: true}
	check := func(t *testing.T, rows []logRow) {
		t.Helper()
		bySession := map[string][]string{}
		for _, row := range rows {
			bySession[row.Step] = append(bySession[row.Step], row.Session)
		}
		want := map[string][]string{
			"":              {""},                                                         // the record
			"01a-resume.md": {"sess-A", "sess-A", "sess-A", "sess-A", "sess-A", "sess-A"}, // the lines before the id too, and the resumed attempt
			"02a-lost.md":   {"", "", "sess-B", "sess-B", "sess-B"},                       // resumed, but its session was never said, then fresh
			"03a-plain.md":  {"", ""},
		}
		if !reflect.DeepEqual(bySession, want) {
			t.Fatalf("sessions by step\n got %v\nwant %v\n%v", bySession, want, logIDsTestSessions(rows))
		}
	}
	t.Run("a whole range", func(t *testing.T) {
		_, rows, _ := logReadTestRange(t, e, q)
		check(t, rows)
	})
	t.Run("a range inside the logs, after a restart", func(t *testing.T) {
		logReadTestForget()
		inside := q
		inside.From = logReadTestDay.Add(21 * time.Second)
		_, rows, _ := logReadTestRange(t, e, inside)
		got := map[string][]string{}
		for _, row := range rows {
			if row.Step != "" {
				got[row.Step] = append(got[row.Step], row.Session)
			}
		}
		want := map[string][]string{"01a-resume.md": {"sess-A"}, "02a-lost.md": {"", "", "sess-B", "sess-B", "sess-B"}, "03a-plain.md": {"", ""}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v", got)
		}
	})
}

func TestLogRowSessionJSON(t *testing.T) {
	b, err := logRow{Ref: "s:r/a:1:0", TS: 5, Level: "info", Event: "session.said", Run: "r", Step: "a", Session: "sess-A", Message: "hi"}.MarshalJSON()
	must(t, err)
	if want := `{"ref":"s:r/a:1:0","ts":5,"level":"info","event":"session.said","run":"r","step":"a","session":"sess-A","message":"hi"}`; string(b) != want {
		t.Fatalf("got %s", b)
	}
	b, _ = logRow{Ref: "a:1:2", TS: 5, Event: "run.started"}.MarshalJSON()
	if strings.Contains(string(b), "session") {
		t.Fatalf("a record has a session: %s", b)
	}
}

// A session that arrives later in a step log that is still written gives the
// lines of the same attempt that id on the next request.
func TestLogIDsGrowingLog(t *testing.T) {
	night := logReadTestRun("2026-12-18_1700", "01a-grow.md")
	e, s := logReadTestEngine(t, night)
	at := where{Run: night.ID, Step: "01a-grow.md"}
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	q := logQuery{From: logReadTestDay, Steps: []where{at}}
	logReadTestSession(t, s, at, []string{logIDsTestFresh, "waiting"}, []int64{ms(1), ms(2)}, time.Time{})
	_, rows, _ := logReadTestRange(t, e, q)
	if len(rows) != 2 || rows[0].Session != "" {
		t.Fatalf("before the id: %v", logIDsTestSessions(rows))
	}
	logReadTestSession(t, s, at, []string{logIDsTestFresh, "waiting", logIDsTestInit("sess-G")}, []int64{ms(1), ms(2), ms(3)}, time.Time{})
	_, rows, _ = logReadTestRange(t, e, q)
	if len(rows) != 3 || rows[0].Session != "sess-G" || rows[2].Session != "sess-G" {
		t.Fatalf("with the id: %v", logIDsTestSessions(rows))
	}
}

// TestLogIDsObserveMatchesScan checks that a range's ID observations build the
// same pieces as the independent scan used after a restart.
func TestLogIDsObserveMatchesScan(t *testing.T) {
	night := logReadTestRun("2026-12-18_1700", "01a-ids.md")
	e, s := logReadTestEngine(t, night)
	at := where{Run: night.ID, Step: "01a-ids.md"}
	lines := []string{
		logIDsTestFresh,
		"before the first id",
		logIDsTestInit("sess-A"),
		logIDsTestSaid,
		logIDsTestResume,
		logIDsTestSaid,
		strings.Repeat("x", logIDsLine+1),
		"[NightAgent] " + logDigestLost,
		logIDsTestInit("sess-B"),
		logIDsTestSaid,
	}
	for i := 0; i < 2000; i++ {
		lines = append(lines, logIDsTestSaid)
	}
	lines = append(lines, logIDsTestFresh, "an attempt without an id")
	times := make([]int64, len(lines))
	for i := range times {
		times[i] = logReadTestDay.Add(time.Duration(i) * time.Millisecond).UnixMilli()
	}
	path := logReadTestSession(t, s, at, lines, times, time.Time{})
	logInfo, err := os.Stat(path)
	must(t, err)
	timesInfo, err := os.Stat(timesPath(path))
	must(t, err)
	before := logReadBytes.Load()
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{at}})
	read := logReadBytes.Load() - before
	if limit := logInfo.Size() + timesInfo.Size() + 2*logReadChunk + logReadHead; read > limit {
		t.Fatalf("the ID scan read a session of %d bytes again: read %d bytes (limit %d)", logInfo.Size(), read, limit)
	}

	f, err := logReadOpen(path)
	must(t, err)
	t.Cleanup(func() { f.Close() })
	scanned := &logIDs{file: f.info}
	for _, row := range rows {
		ref, err := parseLogRef(row.Ref)
		must(t, err)
		want, err := scanned.session(f, ref.Offset, "")
		must(t, err)
		if row.Session != want {
			t.Fatalf("%s: observed session %q, scanned session %q", row.Ref, row.Session, want)
		}
	}
}

func TestLogDownloadSessions(t *testing.T) {
	e, _ := logIDsTestNight(t)
	q := logQuery{From: logReadTestDay.Add(-time.Hour), To: logReadTestDay.Add(time.Hour), App: true, AllSteps: true}
	q.Format = "jsonl"
	body := logDownloadTestGet(t, e, q).Body.String()
	if strings.Count(body, `"session":"sess-A"`) != 6 || strings.Count(body, `"session":"sess-B"`) != 3 || strings.Count(body, `"session"`) != 9 {
		t.Errorf("JSON lines: %s", body)
	}
	q.Format = "text"
	if text := logDownloadTestGet(t, e, q).Body.String(); strings.Count(text, " session=sess-B") != 3 || strings.Contains(text, "run.started run=2026-12-18_1700 session") {
		t.Errorf("text: %s", text)
	}
	zipped := logDownloadTestGet(t, e, logQuery{Run: "2026-12-18_1700"})
	files := logDownloadTestUnzip(t, zipped.Body.Bytes())
	want := `{"step":"01a-resume.md","attempt":1,"resuming":false,"session":"sess-A"}
{"step":"01a-resume.md","attempt":2,"resuming":true,"session":"sess-A"}
{"step":"02a-lost.md","attempt":1,"resuming":true}
{"step":"02a-lost.md","attempt":1,"resuming":false,"session":"sess-B"}
{"step":"03a-plain.md","attempt":1,"resuming":false}
`
	if got := files["2026-12-18_1700/sessions.jsonl"]; got != want {
		t.Errorf("sessions.jsonl\n%s\nwant\n%s", got, want)
	}
	if !strings.Contains(files["2026-12-18_1700/README.txt"], "sessions.jsonl  the harness session of each attempt of each step, two for an attempt that lost its saved session") {
		t.Errorf("README.txt: %s", files["2026-12-18_1700/README.txt"])
	}
}

// TestLogRowSessionSecret: the harness names its session itself, so a session
// id that holds a secret is hidden as the line it came from is: in the rows of
// a range, in both downloads and in sessions.jsonl of the ZIP.
func TestLogRowSessionSecret(t *testing.T) {
	const secret = "sess-secret-12345678"
	t.Setenv("NIGHTAGENT_TEST_SESSION_TOKEN", secret)
	night := logReadTestRun("2026-12-18_1700", "01a-secret.md")
	e, s := logReadTestEngine(t, night)
	at := where{Run: night.ID, Step: "01a-secret.md"}
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	logReadTestFile(t, s, logReadTestDay, logReadTestRecord(logReadTestDay.Add(time.Second), "run.started", where{Run: night.ID}, "the night began", nil))
	logReadTestSession(t, s, at, []string{logIDsTestFresh, logIDsTestInit("th-" + secret), logIDsTestSaid}, []int64{ms(2), ms(3), ms(4)}, time.Time{})
	q := logQuery{From: logReadTestDay, To: logReadTestDay.Add(time.Minute), Steps: []where{at}}
	_, rows, _ := logReadTestRange(t, e, q)
	encoded, err := json.Marshal(rows)
	must(t, err)
	if got := strings.Join(logIDsTestSessions(rows), " "); len(rows) != 3 || strings.Count(got, "/th-[hidden]") != 3 || strings.Contains(string(encoded), secret) {
		t.Errorf("the range: %s\n%s", got, encoded)
	}
	for _, format := range []string{"jsonl", "text"} {
		q.Format = format
		if body := logDownloadTestGet(t, e, q).Body.String(); strings.Contains(body, secret) || strings.Count(body, "th-[hidden]") != 3 {
			t.Errorf("format=%s: %s", format, body)
		}
	}
	files := logDownloadTestUnzip(t, logDownloadTestGet(t, e, logQuery{Run: night.ID}).Body.Bytes())
	for name, text := range files {
		if strings.Contains(text, secret) {
			t.Errorf("the ZIP shows the secret in %s: %s", name, text)
		}
	}
	if got, want := files[night.ID+"/sessions.jsonl"], `{"step":"01a-secret.md","attempt":1,"resuming":false,"session":"th-[hidden]"}`+"\n"; got != want {
		t.Errorf("sessions.jsonl\n%s\nwant\n%s", got, want)
	}
}

func logDownloadTestUnzip(t *testing.T, b []byte) map[string]string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	must(t, err)
	files := map[string]string{}
	for _, file := range archive.File {
		f, err := file.Open()
		must(t, err)
		content, err := io.ReadAll(f)
		must(t, err)
		files[file.Name] = string(content)
	}
	return files
}

// A harness that says nothing for logIDsReach bytes is taken to have no id,
// so that the lines of a log that never names one are not all read for it.
func TestLogIDsReach(t *testing.T) {
	night := logReadTestRun("2026-12-18_1700", "01a-late.md")
	e, s := logReadTestEngine(t, night)
	at := where{Run: night.ID, Step: "01a-late.md"}
	filler := strings.Repeat("x", 200<<10)
	lines := []string{logIDsTestFresh, filler, filler, filler, logIDsTestInit("sess-L")}
	ms := []int64{1, 2, 3, 4, 5}
	for i := range ms {
		ms[i] = logReadTestDay.Add(time.Duration(i+1) * time.Second).UnixMilli()
	}
	logReadTestSession(t, s, at, lines, ms, time.Time{})
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{at}})
	for _, row := range rows {
		if row.Session != "" {
			t.Fatalf("a late id was taken: %v", logIDsTestSessions(rows))
		}
	}
}

// Requests at the same time share what was scanned of a step log, such as two
// ranges, or a range and the ZIP of its run: one scans while another looks the
// log up, without a data race (make test-race).
func TestLogIDsConcurrent(t *testing.T) {
	night := logReadTestRun("2026-12-18_1700", "01a-busy.md")
	_, s := logReadTestEngine(t, night)
	lines := []string{logIDsTestFresh, logIDsTestInit("sess-C")}
	for len(lines) < 400 {
		lines = append(lines, logIDsTestSaid)
	}
	path := logReadTestSession(t, s, where{Run: night.ID, Step: "01a-busy.md"}, lines, nil, time.Time{})
	f, err := logReadOpen(path)
	must(t, err)
	defer f.Close()
	var offsets []int64
	for at, i := int64(0), 0; i < len(lines); i++ {
		offsets = append(offsets, at)
		at += int64(len(lines[i]) + 1)
	}
	var wg sync.WaitGroup
	failed := make(chan string, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, off := range offsets {
				if id, err := logIDsOf(path, f).session(f, off, ""); err != nil || id != "sess-C" {
					failed <- fmt.Sprintf("at %d: %q %v", off, id, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(failed)
	for problem := range failed {
		t.Error(problem)
	}
}

// Ask is told about the column: the table line, what it holds, and a lookup
// that follows one session.
func TestLogChatPromptNamesSession(t *testing.T) {
	e, _ := chatTestEngine(t, "http://127.0.0.1:9", nil)
	prompt, err := logChatPrompt(e.s, logChatAsk{Kind: "action", Question: "What did session sess-a do?", LookupsLeft: 3})
	must(t, err)
	for _, want := range []string{"run, step, session, schedule, message", "session is the agent session that wrote the row", "NULL on NightAgent's own records", "where session = '",
		"one attempt can have two sessions"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "every row of one attempt has the same one") {
		t.Error("the prompt says that an attempt has one session") // an attempt that lost its saved session has two
	}
}
