package main

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Follow, damaged lines and hidden secrets of a range.

// logReadTestAfter are the refs of an end line, to go on behind them.
func logReadTestAfter(t *testing.T, end logEnd) []logRef {
	t.Helper()
	var refs []logRef
	for _, text := range end.Last {
		ref, err := parseLogRef(text)
		must(t, err)
		refs = append(refs, ref)
	}
	return refs
}

// logReadTestAppend adds lines to a step log and their times.
func logReadTestAppend(t *testing.T, path string, ms int64, lines ...string) {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	offset := info.Size()
	log, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	times, err := os.OpenFile(timesPath(path), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	must(t, err)
	for _, line := range lines {
		fmt.Fprintf(times, "%d %d\n", offset, ms)
		_, err = log.WriteString(line + "\n")
		must(t, err)
		offset += int64(len(line)) + 1
	}
	must(t, log.Close())
	must(t, times.Close())
}

func testLogRangeFollow(t *testing.T, part string) {
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	night := logReadTestRun("2026-12-18_1700", "01a-tests.md", "02a-docs.md")
	first, second := where{Run: night.ID, Step: "01a-tests.md"}, where{Run: night.ID, Step: "02a-docs.md"}
	if part == "new" {
		t.Run("new records, a new step and a session that goes on", func(t *testing.T) {
			e, s := logReadTestEngine(t, night)
			file := logReadTestFile(t, s, logReadTestDay, logReadTestRecord(time.UnixMilli(ms(0)), "run.started", where{}, "started", nil))
			path := logReadTestSession(t, s, first, []string{"one"}, []int64{ms(1)}, time.Time{})
			q := logQuery{From: logReadTestDay, App: true, AllSteps: true}
			_, rows, end := logReadTestRange(t, e, q)
			if logReadTestMessages(rows) != "started one" {
				t.Fatalf("the load %q", logReadTestMessages(rows))
			}
			q.After = logReadTestAfter(t, end)
			if _, rows, end = logReadTestRange(t, e, q); len(rows) != 0 || len(end.Last) != 2 {
				t.Fatalf("nothing new gave %q, %+v", logReadTestMessages(rows), end)
			}
			f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
			must(t, err)
			_, err = f.WriteString(logReadTestRecord(time.UnixMilli(ms(5)), "step.done", first, "done", nil))
			must(t, err)
			must(t, f.Close())
			logReadTestAppend(t, path, ms(4), "two")
			logReadTestSession(t, s, second, []string{"other step"}, []int64{ms(3)}, time.Time{})
			_, rows, end = logReadTestRange(t, e, q)
			if logReadTestMessages(rows) != "other step two done" || len(end.Last) != 3 || end.Note != "" {
				t.Fatalf("one round of Follow %q, %+v", logReadTestMessages(rows), end)
			}
		})
	}
	if part == "gone" {
		t.Run("files that are gone", func(t *testing.T) {
			e, s := logReadTestEngine(t, night)
			file := logReadTestFile(t, s, logReadTestDay, logReadTestRecord(time.UnixMilli(ms(0)), "run.started", where{}, "started", nil))
			path := logReadTestSession(t, s, first, []string{"one"}, []int64{ms(1)}, time.Time{})
			q := logQuery{From: logReadTestDay, App: true, Steps: []where{first}}
			_, _, end := logReadTestRange(t, e, q)
			q.After = logReadTestAfter(t, end)
			must(t, os.Remove(path))
			_, rows, end := logReadTestRange(t, e, q)
			if len(rows) != 0 || end.Note != logReadNoteRemoved {
				t.Fatalf("a removed step log gave %v, %+v", rows, end)
			}
			must(t, os.Remove(file))
			logReadTestFile(t, s, logReadTestDay.Add(time.Hour), logReadTestRecord(time.UnixMilli(ms(3600)), "run.finished", where{}, "finished", nil))
			_, rows, end = logReadTestRange(t, e, q)
			if logReadTestMessages(rows) != "finished" || end.Note != logReadNoteRemoved {
				t.Fatalf("a removed log file gave %q, %+v", logReadTestMessages(rows), end)
			}
		})
	}
	if part == "large" {
		t.Run("ten sessions beyond the read window, one grows", func(t *testing.T) {
			var steps []string
			for i := 0; i < 10; i++ {
				steps = append(steps, fmt.Sprintf("%02da-big.md", i))
			}
			big := logReadTestRun(night.ID, steps...)
			e, s := logReadTestEngine(t, big)
			line := strings.Repeat("output of a long build ", 1<<20/23)
			var paths []string
			for i, name := range steps {
				lines := []string{"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)"}
				times := []int64{ms(0)}
				for len(lines) <= 5 {
					lines = append(lines, fmt.Sprintf("%02d %s", i, line))
					times = append(times, ms(len(lines)))
				}
				paths = append(paths, logReadTestSession(t, s, where{Run: big.ID, Step: name}, lines, times, time.Time{}))
			}
			q := logQuery{From: logReadTestDay, AllSteps: true}
			_, rows, end := logReadTestRange(t, e, q)
			if len(rows) != 10*6 || len(end.Last) != 10 {
				t.Fatalf("the load has %d rows, %d sources", len(rows), len(end.Last))
			}
			q.After = logReadTestAfter(t, end)
			logReadTestAppend(t, paths[3], ms(100), "a new line")
			before := logReadBytes.Load()
			_, rows, end = logReadTestRange(t, e, q)
			read := logReadBytes.Load() - before
			if logReadTestMessages(rows) != "a new line" || rows[0].Data["attempt"] != 1 || len(end.Last) != 10 {
				t.Fatalf("one round of Follow %q %v", logReadTestMessages(rows), rows)
			}
			if read >= 10<<20 {
				t.Fatalf("one round of Follow read %d bytes", read)
			}
			t.Logf("one round of Follow over 10 sessions larger than %d MB read %.1f MB", logReadWindow>>20, float64(read)/(1<<20))
		})
	}
}

func TestLogRangeFollowNewRecords(t *testing.T) { testLogRangeFollow(t, "new") }
func TestLogRangeFollowFilesGone(t *testing.T)  { testLogRangeFollow(t, "gone") }
func TestLogRangeFollowLarge(t *testing.T)      { testLogRangeFollow(t, "large") }

func TestLogRangeDamaged(t *testing.T) {
	at := func(seconds int) time.Time { return logReadTestDay.Add(time.Duration(seconds) * time.Second) }
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	later := strings.Replace(logReadTestRecord(at(5), "run.started", where{}, "from a later release", fields{"new_field": "x"}), "run.started", "run.teleported", 1)
	logReadTestFile(t, s, at(0),
		logReadTestRecord(at(0), "run.started", where{}, "first", nil),
		`{"time":"2026-12-18T15:00:01.000Z","level":"info","event":"run.st`+"\n",
		"\x00\x01\xff\xfe binary\n",
		strings.Repeat("x", 40<<20)+"\n",
		"{}\n",
		`{"time":"2026-12-18T15:00:04.000Z","event":"step.done","message":"without level, run or fields"}`+"\n",
		later,
		`{"time":"2026-12-18T15:00:06.000Z","level":"info","event":"run.started","message":"half a line`)
	logReadTestFile(t, s, at(10), logReadTestRecord(at(10), "run.finished", where{}, "last", nil))
	logReadTestSession(t, s, place, []string{
		`{"type":"assistant","message":{"content":[{"type":"text","text":"ha`,
		"\xff\xfe binary bytes",
		strings.Repeat("y", logReadMaxLine+1),
		"after",
	}, []int64{at(1).UnixMilli(), at(2).UnixMilli(), at(3).UnixMilli(), at(4).UnixMilli()}, time.Time{})
	_, rows, end := logReadTestRange(t, e, logQuery{From: at(0), App: true, Steps: []where{place}})
	var got []string
	for _, row := range rows {
		got = append(got, row.Event+" "+row.Message)
	}
	want := []string{
		"run.started first",
		`session.output {"type":"assistant","message":{"content":[{"type":"text","text":"ha`,
		"session.output �� binary bytes",
		"step.done without level, run or fields",
		"session.output after",
		"run.teleported from a later release",
		"run.finished last",
	}
	if !reflect.DeepEqual(got, want) || end.Damaged != 6 {
		t.Fatalf("rows\n%s\ndamaged %d", strings.Join(got, "\n"), end.Damaged)
	}
	if rows[3].Level != "info" || rows[5].Data["new_field"] != "x" {
		t.Errorf("rows %+v %+v", rows[3], rows[5])
	}
	if _, err := json.Marshal(rows); err != nil {
		t.Errorf("the rows cannot be sent: %v", err)
	}
}

// TestLogRangeSecrets hides what the settings, the environment and the form of
// a key call secret, also in a private key over several lines of a session
// whose range begins inside it, in a secret that blanks pull into the text of
// a row, and in the state line.
func TestLogRangeSecrets(t *testing.T) {
	const token = `tok"en-12345678`
	t.Setenv("NIGHTAGENT_TEST_API_TOKEN", token)
	at := func(seconds int) time.Time { return logReadTestDay.Add(time.Duration(seconds) * time.Second) }
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	night := logReadTestRun(place.Run, place.Step)
	night.Origin = &origin{ScheduleID: "nightly-" + token}
	night.Steps[0].Status, night.Steps[0].Branch, night.Steps[0].Report = "failed", "nightagent/"+token, "report "+token
	night.Steps[0].Events = []event{{At: at(6), Status: "failed", Note: "the harness reported: fatal: unable to access 'https://x:" + token + "@github.com/a/b' with ghp_abcdefghijklmnopqrstuvwxyz0123"}}
	e, s := logReadTestEngine(t, night)
	logReadTestFile(t, s, at(0), logReadTestRecord(at(0), "step.failed", place, `the harness said tok"en-12345678`, fields{"err": `tok"en-12345678 and sk-ant-api03-abcdefghijklmnopqrstuvwxyz`, "last_lines": []string{"Bearer abcdefghijklmnop"}}))
	behind := "[stderr] x" + strings.Repeat(" ", logDigestMessage+logDigestSlack-1-(len(token)-1)) + token
	logReadTestSession(t, s, place, []string{
		"[stderr] -----BEGIN RSA PRIVATE KEY-----",
		"[stderr] MIIEpAIBAAKCAQEA1234567890abcdefghijklmnopqrstuvwxyzABCDEF",
		"[stderr] bm90IGEgcmVhbCBrZXkgYnV0IGl0IGxvb2tzIGxpa2Ugb25l",
		"[stderr] -----END RSA PRIVATE KEY----- and on",
		"plain after the key",
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x","content":"cat .env\nTOKEN=tok\"en-12345678\n-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQ\n-----END OPENSSH PRIVATE KEY-----","is_error":true}]}}`,
		behind,
	}, []int64{at(1).UnixMilli(), at(2).UnixMilli(), at(3).UnixMilli(), at(4).UnixMilli(), at(5).UnixMilli(), at(6).UnixMilli(), at(7).UnixMilli()}, time.Time{})
	for _, from := range []time.Time{at(0), at(2), at(3)} {
		state, rows, _ := logReadTestRange(t, e, logQuery{From: from, App: true, Steps: []where{place}})
		encoded, err := json.Marshal(append([]logRow{{State: state}}, rows...))
		must(t, err)
		text := string(encoded)
		for _, secret := range []string{"12345678", "en-1234567", "MIIEpA", "bm90IGEg", "b3BlbnNz", "abcdefghijklmnop", "sk-ant-api03", "ghp_"} {
			if strings.Contains(text, secret) {
				t.Errorf("from %s the range shows %s: %s", from.Format(time.TimeOnly), secret, text)
			}
		}
		if !strings.Contains(text, "[hidden] and on") || !strings.Contains(text, "plain after the key") {
			t.Errorf("from %s too much is hidden: %s", from.Format(time.TimeOnly), text)
		}
	}
}

// TestLogRangeFollowRestart goes on behind a row after a restart, when the
// reader knows nothing of the step log yet: it reads the logReadWindow before
// that row and what is new, not the 40 MB before them (specification 7.2,
// A21), and the attempt still counts the attempts before the part it reads,
// as run.json says, also one that began in what is new.
func TestLogRangeFollowRestart(t *testing.T) {
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	night := logReadTestRun(place.Run, place.Step)
	night.Steps[0].Attempts = 2
	e, s := logReadTestEngine(t, night)
	lines := []string{"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)"}
	times := []int64{ms(0)}
	for len(lines) <= 40 {
		lines = append(lines, strings.Repeat("z", 1<<20))
		times = append(times, ms(1))
	}
	lines = append(lines, "[NightAgent] attempt at 2026-12-18T17:00:05+02:00 (resuming: true)", "last")
	times = append(times, ms(5), ms(6))
	path := logReadTestSession(t, s, place, lines, times, time.Time{})
	q := logQuery{From: logReadTestDay, Steps: []where{place}}
	_, first, end := logReadTestRange(t, e, q)
	rounds := []struct {
		attempts int
		lines    []string
		want     string
	}{
		{2, []string{"new"}, "new"},
		{3, []string{"[NightAgent] attempt at 2026-12-18T17:00:08+02:00 (resuming: true)", "newer"}, "Attempt 3 began, continuing the session newer"},
	}
	all := first
	for i, round := range rounds {
		q.After = logReadTestAfter(t, end)
		logReadTestForget()
		e.mu.Lock()
		night.Steps[0].Attempts = round.attempts
		e.mu.Unlock()
		logReadTestAppend(t, path, ms(7+i), round.lines...)
		before := logReadBytes.Load()
		var rows []logRow
		_, rows, end = logReadTestRange(t, e, q)
		read := logReadBytes.Load() - before
		all = append(all, rows...)
		if logReadTestMessages(rows) != round.want || rows[len(rows)-1].Data["attempt"] != round.attempts || read > 2*logReadWindow+2<<20 {
			t.Fatalf("round %d after a restart: %q %v, read %.1f MB", i+1, logReadTestMessages(rows), rows, float64(read)/(1<<20))
		}
	}
	_, whole, _ := logReadTestRange(t, e, logQuery{From: q.From, Steps: q.Steps})
	logReadTestSame(t, "Follow after restarts", all, whole)
	// An after behind the end of the log is of another step log: it ends with the note.
	q.After = []logRef{{Run: place.Run, Step: place.Step, Offset: 1 << 30}}
	if _, rows, end := logReadTestRange(t, e, q); len(rows) != 0 || end.Note != logReadNoteRemoved {
		t.Fatalf("behind the end %v %+v", rows, end)
	}
	// The reader remembers a bounded number of step logs.
	info, err := os.Stat(path)
	must(t, err)
	for i := 0; i <= logReadMarksMost; i++ {
		logReadMarks{}.keep(fmt.Sprintf("%s-%d", path, i), info)
	}
	if len(logReadMarked.logs) > logReadMarksMost {
		t.Fatalf("%d step logs are remembered", len(logReadMarked.logs))
	}
	if logReadGone("gone").Error() != "gone" {
		t.Fatal("the text of a 404")
	}
}
