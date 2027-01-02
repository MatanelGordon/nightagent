package main

import (
	"bytes"
	"encoding/json"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOutputReportLine(t *testing.T) {
	const id = "k7m2x4q5w3hn6tbd"
	own := func(base string, files *outputFiles) step {
		return step{Status: "done", Attempts: 1, OutputID: id, OutputDir: base + "/" + id, Told: &toldOutput{Dir: base + "/" + id}, OutputFiles: files}
	}
	shared := func(dir, machine string) step {
		return step{Status: "done", Attempts: 1, OutputDir: dir, Told: &toldOutput{Dir: dir, Machine: machine}}
	}
	with := func(p step, change func(*step)) step { change(&p); return p }
	const cleaned = ". The system may clean this folder."
	for name, test := range map[string]struct {
		p    step
		want string
	}{
		"files":                     {own("/srv/new", &outputFiles{Count: 3}), "New files: 3 in /srv/new/" + id},
		"files under /tmp":          {own("/tmp", &outputFiles{Count: 3}), "New files: 3 in /tmp/" + id + cleaned},
		"a thousand or more":        {own("/srv/new", &outputFiles{Count: 1000, More: true}), "New files: 1,000 or more in /srv/new/" + id},
		"a thousand":                {own("/srv/new", &outputFiles{Count: 1000}), "New files: 1,000 in /srv/new/" + id},
		"cut by the time":           {own("/srv/new", &outputFiles{Count: 412, More: true}), "New files: 412 or more in /srv/new/" + id},
		"no files":                  {own("/srv/new", &outputFiles{}), ""},
		"none that could be seen":   {own("/srv/new", &outputFiles{More: true}), "New files, if any, are in /srv/new/" + id},
		"not counted":               {own("/srv/new", nil), "New files, if any, are in /srv/new/" + id},
		"not counted, under /tmp":   {own("/tmp", nil), "New files, if any, are in /tmp/" + id + cleaned},
		"a shared folder":           {shared("/srv/reports/disk", ""), "New files, if any, are in /srv/reports/disk"},
		"/tmp itself":               {shared("/tmp", ""), "New files, if any, are in /tmp" + cleaned},
		"/private/tmp":              {shared("/private/tmp/x", ""), "New files, if any, are in /private/tmp/x" + cleaned},
		"not /tmpfoo":               {shared("/tmpfoo", ""), "New files, if any, are in /tmpfoo"},
		"another machine":           {shared("/srv/reports/disk", "night@build-host"), "New files, if any, are in /srv/reports/disk on night@build-host"},
		"another machine, /tmp":     {shared("/tmp/x", "the other machine"), "New files, if any, are in /tmp/x on the other machine" + cleaned},
		"own, on another machine":   {with(own("/srv/new", nil), func(p *step) { p.Told.Machine = "night@build-host" }), "New files, if any, are in /srv/new/" + id + " on night@build-host"},
		"from an earlier release":   {step{Status: "done", Attempts: 1, OutputDir: "/srv/old"}, "New files, if any, are in /srv/old"},
		"failed":                    {with(own("/srv/new", &outputFiles{Count: 1}), func(p *step) { p.Status = "failed" }), "New files: 1 in /srv/new/" + id},
		"canceled":                  {with(shared("/srv/x", ""), func(p *step) { p.Status = "canceled" }), "New files, if any, are in /srv/x"},
		"at work":                   {with(own("/srv/new", &outputFiles{Count: 3}), func(p *step) { p.Status = "running" }), ""},
		"waits for a usage limit":   {with(own("/srv/new", &outputFiles{Count: 3}), func(p *step) { p.Status = "waiting_for_budget" }), ""},
		"did not run":               {step{Status: "skipped", OutputDir: "/srv/x"}, ""},
		"no folder":                 {step{Status: "done", Attempts: 1, Told: &toldOutput{}}, ""},
		"an ID that was changed":    {with(own("/srv/new", &outputFiles{Count: 3}), func(p *step) { p.OutputID = "../x" }), ""},
		"a folder that was changed": {with(own("/srv/new", &outputFiles{Count: 3}), func(p *step) { p.OutputDir = "/etc" }), "New files: 3 in /srv/new/" + id},
	} {
		if got := test.p.outputLine(); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

// makesFiles lets the harness leave that many files in its folder.
func makesFiles(t *testing.T, count string) {
	t.Helper()
	t.Setenv("ON_HARNESS", `mkdir -p "$NIGHTAGENT_OUTPUT_DIR/deep"; i=0; while [ $i -lt `+count+` ]; do : > "$NIGHTAGENT_OUTPUT_DIR/deep/$i"; i=$((i+1)); done`)
}

// shownLines are the lines of the step in the three answers that have runs.
func shownLines(t *testing.T, e *engine, j job) map[string]any {
	t.Helper()
	look := func(path string) map[string]any {
		return queueWant(t, queueCall(t, e, http.MethodGet, path, ""), http.StatusOK, "")
	}
	lineOf := func(runs ...any) any {
		for _, view := range runs {
			r := view.(map[string]any)
			for _, item := range r["steps"].([]any) {
				if p := item.(map[string]any); r["id"] == j.run && p["name"] == j.step {
					return p["output_line"]
				}
			}
		}
		t.Fatalf("no step %v in %v", j, runs)
		return nil
	}
	return map[string]any{
		"GET /api/runs/{id}": lineOf(look("/api/runs/" + j.run)),
		"GET /api/runs":      lineOf(look("/api/runs")["items"].([]any)...),
		"GET /api/status":    lineOf(look("/api/status")["runs"].([]any)...),
	}
}

// One sentence, the same in the API and in the report, and not in run.json.
func TestOutputReportShown(t *testing.T) {
	s := tellingSettings(t, "harness", func(c config) { c["report"]["url"] = "http://fake.internal" })
	makesFiles(t, "3")
	e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
	j := job{id, "1a-work.md"}
	finish(t, e, id, func(r *run) bool { return r.getStep(j.step).Report == "ready" })
	o := &ownStep{s: s, e: e, j: j}
	p := o.saved(t)
	want := "New files: 3 in " + p.OutputDir
	if strings.HasPrefix(p.OutputDir, "/tmp/") {
		want += ". The system may clean this folder."
	}
	if p.outputLine() != want {
		t.Fatalf("the line is %q, want %q", p.outputLine(), want)
	}
	for route, line := range shownLines(t, e, j) {
		if line != want {
			t.Errorf("%s: %v, want %q", route, line, want)
		}
	}
	page, err := os.ReadFile(filepath.Join(s.folder("responses"), id, outputName(j.step, ".html")))
	must(t, err)
	if got := strings.Count(html.UnescapeString(string(page)), want); got != 1 {
		t.Errorf("the report has the line %d times", got)
	}
	if state := savedStep(t, s, j); strings.Contains(state, "output_line") || !strings.Contains(state, `"output_files": {`) {
		t.Errorf("run.json: %s", state)
	}
}

func TestOutputReportCounted(t *testing.T) {
	t.Run("every end of an attempt", func(t *testing.T) {
		for name, body := range map[string]string{"done": "Work", "waiting_for_budget": "[BUDGET:1] Work", "retrying": "[FAIL] Work"} {
			o := ownStepOf(t, body, nil)
			makesFiles(t, "2")
			if p := o.attempt(t); p.Status != name || p.OutputFiles == nil || *p.OutputFiles != (outputFiles{Count: 2}) {
				t.Errorf("the step is %s, want %s, with %+v", p.Status, name, p.OutputFiles)
			}
		}
	})
	t.Run("nothing was made", func(t *testing.T) {
		p := ownStepOf(t, "Work", nil).attempt(t)
		if p.OutputFiles == nil || *p.OutputFiles != (outputFiles{}) || p.outputLine() != "" {
			t.Errorf("counted %+v, the line %q", p.OutputFiles, p.outputLine())
		}
	})
	t.Run("a new session after a shared one that was lost", func(t *testing.T) {
		o := ownStepOf(t, "[FAIL] Work", func(c config) { c["harness"]["output_per_step"] = false })
		o.attempt(t)
		o.set(t, "output_per_step", true)
		loseSession(t, o)
		makesFiles(t, "1")
		if p := o.attempt(t); p.OutputID == "" || p.OutputFiles == nil || p.OutputFiles.Count != 1 {
			t.Errorf("the ID %q with %+v", p.OutputID, p.OutputFiles)
		}
	})
	t.Run("the limit", func(t *testing.T) {
		before := outputCountLimit
		outputCountLimit = 4
		t.Cleanup(func() { outputCountLimit = before })
		o := ownStepOf(t, "Work", nil)
		makesFiles(t, "5")
		if p := o.attempt(t); !strings.HasPrefix(p.outputLine(), "New files: 4 or more in "+o.base) {
			t.Errorf("the line %q", p.outputLine())
		}
	})
	t.Run("a shared folder", func(t *testing.T) {
		o := ownStepOf(t, "Work", func(c config) { c["harness"]["output_per_step"] = false })
		makesFiles(t, "2")
		if p := o.attempt(t); p.OutputFiles != nil || !strings.HasPrefix(p.outputLine(), "New files, if any, are in "+o.base) {
			t.Errorf("counted %+v, the line %q", p.OutputFiles, p.outputLine())
		}
	})
	for target, machine := range map[string]string{"night@build-host": "night@build-host", "": "the other machine"} {
		t.Run("on "+machine, func(t *testing.T) {
			t.Setenv("NIGHTAGENT_SSH_TARGET", target)
			o := ownStepIn(t, tellingSettings(t, "nightagent-ssh", nil), "Work")
			makesFiles(t, "2") // a folder with the same path here says nothing of the one there
			p := o.attempt(t)
			if p.OutputFiles != nil || p.Told == nil || p.Told.Machine != machine || !strings.HasPrefix(p.outputLine(), "New files, if any, are in "+p.OutputDir+" on "+machine) {
				t.Errorf("counted %+v, told %+v, the line %q", p.OutputFiles, p.Told, p.outputLine())
			}
		})
	}
}

func TestOutputReportCanceled(t *testing.T) {
	t.Run("at work", func(t *testing.T) {
		s := tellingSettings(t, "harness", nil)
		makesFiles(t, "2")
		e, id := startNight(t, s, map[string]string{"1a-work.md": "[HANG]"})
		o := &ownStep{s: s, e: e, j: job{id, "1a-work.md"}, base: outputDir(s)}
		eventually(t, "the files are there", func() bool {
			p := o.saved(t)
			_, err := os.Stat(filepath.Join(p.OutputDir, "deep", "1"))
			return p.OutputDir != "" && err == nil
		})
		cancelStep(t, e, id, o.j.step)
		freeWorkers(t, e)
		if p := o.saved(t); p.Status != "canceled" || !strings.HasPrefix(p.outputLine(), "New files: 2 in "+p.OutputDir) {
			t.Errorf("the step is %s with the line %q", p.Status, p.outputLine())
		}
	})
	t.Run("while it waited for a usage limit", func(t *testing.T) {
		o := ownStepOf(t, "[BUDGET:9] Work", nil)
		makesFiles(t, "2")
		o.attempt(t)
		o.control(t, "cancel")
		if p := o.saved(t); p.Status != "canceled" || !strings.HasPrefix(p.outputLine(), "New files: 2 in "+p.OutputDir) {
			t.Errorf("the step is %s with the line %q", p.Status, p.outputLine())
		}
	})
	t.Run("before it ran", func(t *testing.T) {
		o := ownStepOf(t, "Work", nil)
		o.control(t, "cancel")
		if p := o.saved(t); p.Status != "canceled" || p.outputLine() != "" {
			t.Errorf("the step is %s with the line %q", p.Status, p.outputLine())
		}
		for route, line := range shownLines(t, o.e, o.j) {
			if line != nil {
				t.Errorf("%s: %v", route, line)
			}
		}
	})
}

// A step that waits for its folder and one with a line stand side by side.
func TestOutputReportBesideWait(t *testing.T) {
	waiting := &step{Name: "b.md", Status: "running"}
	ended := &step{Name: "a.md", Status: "done", Attempts: 1, OutputDir: "/srv/x"}
	e := &engine{s: quietSettings(t, nil), folderWaits: map[job]bool{{"r", "b.md"}: true}}
	b, err := json.Marshal(e.viewOfRun(&run{ID: "r", Started: time.Now(), Steps: []*step{ended, waiting}}))
	must(t, err)
	for _, want := range []string{`"output_line":"New files, if any, are in /srv/x"`, `"waits_for":"folder"`} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("no %s in %s", want, b)
		}
	}
}
