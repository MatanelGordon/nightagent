package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// Every record of a step names the source its prompt came from, and a step of
// the share's own inbox has the records it always had.
func TestStepLogSource(t *testing.T) {
	for _, d := range eventList {
		if !strings.HasPrefix(d.Name, "step.") || d.Retired {
			continue
		}
		found := false
		for _, f := range d.Fields {
			found = found || f.Name == "source" && f.Optional
		}
		if !found {
			t.Errorf("%s has no optional field source", d.Name)
		}
	}

	got := captureEvents(t)
	previous := stepLogOutput
	t.Cleanup(func() { stepLogOutput = previous })
	stepLogOutput = func(f *os.File) io.Writer { return &failingWriter{w: f, after: 1} }
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = true })
	files := map[string]string{
		"1a-wait.md": "[BUDGET:1]", "1b-fail.md": "[FAIL]", "2b-next.md": "---\nrequires_success: true\n---\nFollow", "1c-lost.md": "Work",
	}
	team := namedMemorySource("team", 5*time.Second)
	for name, text := range files {
		team.prompts[name] = []byte(text)
	}
	prompts(t, s, files)
	e := withSources(t, s, team)
	e.mu.Lock()
	r, err := e.trigger("manual", time.Now())
	if err == nil {
		for _, name := range []string{"1c-lost.md", "team.1c-lost.md"} {
			r.getStep(name).Session, r.getStep(name).Harness = "gone", "fake-claude"
		}
	}
	e.mu.Unlock()
	must(t, err)
	e.startLoop()
	finish(t, e, r.ID, ended)
	e.close()

	seen := map[bool]map[string]bool{true: {}, false: {}}
	for _, record := range got.all() {
		if !strings.HasPrefix(record.Event, "step.") {
			continue
		}
		source, present := record.Data["source"]
		fromTeam := strings.HasPrefix(record.Step, "team.")
		if present != fromTeam || fromTeam && source != "team" {
			t.Errorf("%s of %s has the source %v", record.Event, record.Step, source)
		}
		seen[fromTeam][record.Event] = true
	}
	for _, event := range []string{"step.started", "step.waiting", "step.retrying", "step.failed", "step.skipped", "step.session_lost", "step.log_failed", "step.done"} {
		if !seen[true][event] || !seen[false][event] {
			t.Errorf("%s: seen for the source %t, for the share %t", event, seen[true][event], seen[false][event])
		}
	}

	stepLogOutput = previous
	l, err := openStepLog(t.TempDir()+"/full.log", 10, where{Run: "r", Step: "team.1a-full.md"})
	must(t, err)
	l.source = "team"
	l.write("more than ten bytes")
	must(t, l.close())
	if full := got.named("step.log_full"); len(full) != 1 || !is(full[0], "source", "team") {
		t.Errorf("full = %+v", full)
	}
}
