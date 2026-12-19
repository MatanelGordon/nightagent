package main

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// nightRow is the line of the range for a record, in the order of section 11.
func nightRow(r nightRecord) string {
	var b strings.Builder
	b.WriteString(`{"ref":` + recordJSON(fmt.Sprintf("a:%s:%d", r.file, r.offset)) + `,"ts":` + strconv.FormatInt(r.Time.UnixMilli(), 10))
	b.WriteString(`,"level":` + recordJSON(r.Level) + `,"event":` + recordJSON(r.Event))
	for _, part := range [][2]string{{"run", r.Run}, {"step", r.Step}, {"schedule", r.Schedule}} {
		if part[1] != "" {
			b.WriteString(`,"` + part[0] + `":` + recordJSON(part[1]))
		}
	}
	b.WriteString(`,"message":` + recordJSON(r.Message) + `,"src":` + recordJSON(r.Src))
	if len(r.data) > 0 {
		b.WriteString(`,"data":` + string(r.data))
	}
	if r.Repeats > 0 {
		b.WriteString(`,"repeats":` + strconv.Itoa(r.Repeats))
	}
	b.WriteString(`,"bytes":` + strconv.Itoa(len(r.line)) + "}")
	return b.String()
}

// nightState is the first line of the range: runs and steps as they are now.
type nightState struct {
	State struct {
		Runs []struct {
			Run, Schedule              string
			Started, Finished          int64
			Paused                     bool
			Steps, Done, Failed, Other int
		} `json:"runs"`
		Steps []struct {
			Run, Step, Chain, Status, Harness, Branch, Report, Note, Session string
			Attempts, Waits                                                  int
			Started, Finished                                                int64
		} `json:"steps"`
	} `json:"state"`
}

func checkNightRange(t *testing.T, records []nightRecord, runs []nightRun) {
	content, err := os.ReadFile("testdata/logs/range.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
	// The range holds every session of the night too (page-reader writes it with
	// TestLogRangeFixture -update); the records are the rows whose ref begins with a:.
	lines := []string{all[0]}
	for _, line := range all[1 : len(all)-1] {
		if strings.HasPrefix(line, `{"ref":"a:`) {
			lines = append(lines, line)
		}
	}
	lines = append(lines, all[len(all)-1])
	if len(lines) != len(records)+2 {
		t.Fatalf("%d lines for %d records", len(lines), len(records))
	}
	var state nightState
	decoder := json.NewDecoder(strings.NewReader(lines[0]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		t.Fatalf("state line: %v", err)
	}
	if len(state.State.Runs) != len(runs) {
		t.Errorf("%d runs in the state, %d on the share", len(state.State.Runs), len(runs))
	}
	steps := 0
	for i, r := range runs {
		got := state.State.Runs[i]
		done, failed := 0, 0
		for _, p := range r.Steps {
			done += map[bool]int{true: 1}[p.Status == "done"]
			failed += map[bool]int{true: 1}[p.Status == "failed"]
		}
		schedule := ""
		if r.Origin != nil {
			schedule = r.Origin.ScheduleID
		}
		if got.Run != r.ID || got.Schedule != schedule || got.Started != r.Started.UnixMilli() || got.Finished != r.Finished.UnixMilli() || got.Steps != len(r.Steps) || got.Done != done || got.Failed != failed || got.Other != len(r.Steps)-done-failed {
			t.Errorf("state of %s: %+v", r.ID, got)
		}
		for _, p := range r.Steps {
			got := state.State.Steps[steps]
			steps++
			if got.Run != r.ID || got.Step != p.Name || got.Status != p.Status || got.Attempts != p.Attempts || got.Harness != p.Harness || got.Started != max(p.Started.UnixMilli(), 0) || got.Session == "" {
				t.Errorf("state of %s/%s: %+v", r.ID, p.Name, got)
			}
		}
	}
	for i, r := range records {
		if want := nightRow(r); lines[i+1] != want {
			t.Errorf("row %d is\n%s\nnot\n%s", i+1, lines[i+1], want)
		}
	}
	last := records[len(records)-1]
	if want := fmt.Sprintf(`{"end":true,"rows":%d,"damaged":0,"last":["a:%s:%d",`, len(all)-2, last.file, last.offset); !strings.HasPrefix(lines[len(lines)-1], want) {
		t.Errorf("end line %s, want %s", lines[len(lines)-1], want)
	}
}

// checkNightOverview compares overview.txt with the rows of the range.
func checkNightOverview(t *testing.T, records []nightRecord, runs []nightRun) {
	content, err := os.ReadFile("testdata/logs/overview.txt")
	if err != nil {
		t.Fatal(err)
	}
	levels, events := map[string]int{}, map[string]int{}
	for _, r := range records {
		levels[r.Level]++
		events[r.Event]++
	}
	var failed, runLines []string
	for _, line := range strings.Split(strings.TrimSuffix(string(content), "\n"), "\n") {
		head, rest, _ := strings.Cut(line, " ")
		switch head {
		case "LEVELS", "EVENTS":
			want := levels
			if head == "EVENTS" {
				want = events
			}
			got := map[string]int{}
			for _, item := range strings.Split(rest, ", ") {
				name, n, _ := strings.Cut(item, " ")
				got[name], _ = strconv.Atoi(n)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %v, the range has %v", head, got, want)
			}
		case "RUNS":
			runLines = append(runLines, rest)
		case "FAILED":
			failed = append(failed, rest)
			var id int
			var name string
			fmt.Sscanf(rest, "[#%d] %s", &id, &name)
			if id < 1 || id > len(records) || records[id-1].Event != "step.failed" || records[id-1].Step != name {
				t.Errorf("FAILED %s does not name its row", rest)
			}
		}
	}
	if len(runLines) != len(runs) || len(failed) != len(nightNamed(records, "step.failed")) {
		t.Errorf("%d RUNS lines for %d runs, %d FAILED lines", len(runLines), len(runs), len(failed))
	}
}
