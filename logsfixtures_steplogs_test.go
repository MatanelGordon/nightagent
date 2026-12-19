package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// nightHarnesses tell a harness by the first line of an attempt that names it.
var nightHarnesses = map[string]string{"system": "claude", "assistant": "claude", "thread.started": "codex", "turn.started": "codex", "session.start": "copilot", "session.resume": "copilot", "session": "pi", "agent_start": "pi"}

// checkNightStep holds a step log to its .times, its run.json and its records.
func checkNightStep(t *testing.T, records []nightRecord, r nightRun, p *step) {
	where := r.ID + "/" + p.Name
	var started, requeued int
	last := ""
	for _, record := range records {
		if record.Run != r.ID || record.Step != p.Name {
			continue
		}
		switch record.Event {
		case "step.requeued":
			requeued, started = requeued+1, 0
		case "step.started":
			started++
			if record.Data["harness"] != p.Harness && started == p.Attempts {
				t.Errorf("%s: the last step.started names %v, run.json %s", where, record.Data["harness"], p.Harness)
			}
		case "step.done", "step.failed", "step.skipped", "step.not_started", "step.canceled":
			last = strings.TrimPrefix(record.Event, "step.")
		}
	}
	if started != p.Attempts || last != p.Status {
		t.Errorf("%s: %d step.started and last %q, run.json %d attempts and %s", where, started, last, p.Attempts, p.Status)
	}
	path := filepath.Join(r.folder, p.Name+".log")
	content, err := os.ReadFile(path)
	if p.Attempts == 0 {
		if err == nil {
			t.Errorf("%s has a step log without an attempt", where)
		}
		return
	}
	if err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	times, err := os.ReadFile(timesPath(path))
	if err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	lines := strings.SplitAfter(strings.TrimSuffix(string(content), "\n"), "\n")
	stamps := strings.Split(strings.TrimSuffix(string(times), "\n"), "\n")
	if len(lines) != len(stamps) || !strings.HasSuffix(string(content), "\n") {
		t.Fatalf("%s: %d lines and %d times", where, len(lines), len(stamps))
	}
	offset, previous := 0, int64(0)
	from, to := p.Started.Add(-time.Second).UnixMilli(), p.Finished.Add(5*time.Second).UnixMilli()
	var attempts [][]string
	for i, line := range lines {
		var at, ms int64
		if _, err := fmt.Sscanf(stamps[i], "%d %d", &at, &ms); err != nil || at != int64(offset) || ms < previous || ms < from || ms > to {
			t.Errorf("%s line %d: time %q, offset %d, between %d and %d", where, i+1, stamps[i], offset, from, to)
		}
		offset, previous = offset+len(line), ms
		line = strings.TrimSuffix(line, "\n")
		switch {
		case strings.HasPrefix(line, "[NightAgent] attempt at "):
			attempts = append(attempts, nil)
		case len(attempts) == 0:
			t.Fatalf("%s: line %d comes before the first attempt", where, i+1)
		case strings.HasPrefix(line, "[NightAgent] "), strings.HasPrefix(line, "[stderr] "):
		case !json.Valid([]byte(line)):
			t.Errorf("%s line %d is neither JSON nor a line of NightAgent", where, i+1)
		default:
			attempts[len(attempts)-1] = append(attempts[len(attempts)-1], line)
		}
	}
	if len(attempts) != p.Attempts {
		t.Errorf("%s: %d attempts in the log, %d in run.json", where, len(attempts), p.Attempts)
	}
	cut := strings.Contains(string(content), "[NightAgent] This attempt reached the limit of")
	if cut != (p.Output != nil && p.Output.State == "cut") {
		t.Errorf("%s: cut in the log %t, output %+v", where, cut, p.Output)
	}
	harness := ""
	output := harnessOutput{}
	for _, line := range attempts[len(attempts)-1] {
		var kind struct{ Type string }
		json.Unmarshal([]byte(line), &kind)
		if harness == "" {
			harness = nightHarnesses[kind.Type]
		}
		output.add(line)
	}
	if harness != p.Harness {
		t.Errorf("%s: the last attempt is %q, run.json says %q", where, harness, p.Harness)
	}
	if _, err := output.finish(); p.Status == "done" && !cut && (err != nil || output.session != p.Session) {
		t.Errorf("%s: done, but the last attempt gives %v and session %q, not %q", where, err, output.session, p.Session)
	}
}
