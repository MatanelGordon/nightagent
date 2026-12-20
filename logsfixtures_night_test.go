package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The night of testdata/logs: a copy of a share after one night, the answer
// of GET api/logs/range for it (range.jsonl) and the overview of section 9.5
// of the specification (overview.txt). testdata/logs/make-night.py writes the
// night and the overview; range.jsonl comes from the reader itself
// (go test -run TestLogRangeFixture -update). These tests read only the files.

const (
	nightFolder = "testdata/logs/night"
	nightZone   = "Asia/Jerusalem"
)

// nightRecord is one record of the night with the place of its line.
type nightRecord struct {
	record
	file   string // the time part of the file name, as a ref names it
	offset int
	line   string // without the newline
	data   json.RawMessage
}

// nightKeys are the keys a record may have, section 6.1 of the specification.
var nightKeys = map[string]bool{"time": true, "level": true, "event": true, "run": true, "step": true, "schedule": true, "message": true, "src": true, "data": true, "repeats": true, "since": true, "until": true}

var nightSource = regexp.MustCompile(`^[a-z_]+\.go:\d+$`)

// readNightRecords reads every log file of the night in the order of their names.
func readNightRecords(t *testing.T) []nightRecord {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(nightFolder, "logs", "*"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no log files in %s: %v", nightFolder, err)
	}
	sort.Strings(names)
	var records []nightRecord
	for _, name := range names {
		m := logName.FindStringSubmatch(filepath.Base(name))
		if m == nil {
			t.Fatalf("%s is not the name of a log file", name)
		}
		part := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(name), "nightagent-"), ".jsonl")
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if len(content) == 0 || content[len(content)-1] != '\n' {
			t.Fatalf("%s does not end with a whole line", name)
		}
		offset := 0
		for _, line := range strings.SplitAfter(string(content[:len(content)-1]), "\n") {
			line = strings.TrimSuffix(line, "\n")
			records = append(records, parseNightRecord(t, part, offset, line))
			offset += len(line) + 1
		}
	}
	return records
}

// parseNightRecord reads one line and fails unless the log would write it
// byte for byte the same.
func parseNightRecord(t *testing.T, part string, offset int, line string) nightRecord {
	t.Helper()
	where := fmt.Sprintf("%s:%d", part, offset)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &keys); err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	for key := range keys {
		if !nightKeys[key] {
			t.Errorf("%s: unknown key %s", where, key)
		}
	}
	var raw struct {
		Time, Level, Event, Run, Step, Schedule, Message, Src, Since, Until string
		Repeats                                                             int
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	r := nightRecord{file: part, offset: offset, line: line, data: keys["data"]}
	r.record = record{Level: raw.Level, Event: raw.Event, Run: raw.Run, Step: raw.Step, Schedule: raw.Schedule, Message: raw.Message, Src: raw.Src, Repeats: raw.Repeats, def: eventNamed(raw.Event)}
	var err error
	if r.Time, err = time.Parse(recordTimeLayout, raw.Time); err != nil {
		t.Fatalf("%s: time %q: %v", where, raw.Time, err)
	}
	if r.def == nil {
		t.Fatalf("%s: %s is not in the registry", where, raw.Event)
	}
	if len(r.data) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(r.data))
		decoder.UseNumber()
		if err := decoder.Decode(&r.Data); err != nil {
			t.Fatalf("%s: data: %v", where, err)
		}
	}
	if raw.Repeats > 0 {
		r.Since, _ = time.Parse(recordTimeLayout, raw.Since)
		r.Until, _ = time.Parse(recordTimeLayout, raw.Until)
	}
	if again := string(encodeRecord(r.record, r.Data)); again != line+"\n" {
		t.Errorf("%s: the log would write\n%s\nnot\n%s", where, strings.TrimSuffix(again, "\n"), line)
	}
	return r
}

// number is a field of a record as an integer, or -1.
func (r nightRecord) number(name string) int {
	n, err := strconv.Atoi(fieldText(r.Data[name]))
	if err != nil {
		return -1
	}
	return n
}

// local is the time of a record as the page shows it.
func (r nightRecord) local(t *testing.T) string {
	zone, err := time.LoadLocation(nightZone)
	if err != nil {
		t.Fatal(err)
	}
	return r.Time.In(zone).Format("2006-01-02 15:04:05")
}

// nightRun is a run.json of the night with its folder.
type nightRun struct {
	run
	folder string
}

func readNightRuns(t *testing.T) []nightRun {
	t.Helper()
	folders, err := filepath.Glob(filepath.Join(nightFolder, "results", "*", ".state", "run.json"))
	if err != nil || len(folders) == 0 {
		t.Fatalf("no run.json in %s: %v", nightFolder, err)
	}
	var runs []nightRun
	for _, path := range folders {
		var r nightRun
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(bytes.NewReader(content))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&r.run); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		r.folder = filepath.Dir(path)
		if want := filepath.Base(filepath.Dir(r.folder)); r.ID != want {
			t.Fatalf("%s has the ID %s", path, r.ID)
		}
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Started.Before(runs[j].Started) })
	return runs
}

func TestFixtureNight(t *testing.T) {
	records := readNightRecords(t)
	runs := readNightRuns(t)
	t.Run("records", func(t *testing.T) { checkNightRecords(t, records, runs) })
	t.Run("events", func(t *testing.T) { checkNightEvents(t, records) })
	t.Run("steplogs", func(t *testing.T) {
		for _, r := range runs {
			for _, p := range r.Steps {
				checkNightStep(t, records, r, p)
			}
		}
	})
	t.Run("facts", func(t *testing.T) { checkNightFacts(t, records, runs) })
	t.Run("range", func(t *testing.T) { checkNightRange(t, records, runs) })
	t.Run("overview", func(t *testing.T) { checkNightOverview(t, records, runs) })
}

// nightFile reads a file of the night as text.
func nightFile(t *testing.T, parts ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(append([]string{nightFolder}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func nightNamed(records []nightRecord, event string) []nightRecord {
	var found []nightRecord
	for _, r := range records {
		if r.Event == event {
			found = append(found, r)
		}
	}
	return found
}
