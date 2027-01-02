package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// answerFiles are the answer, the patch and the page of a step, as the run
// leaves them.
func answerFiles(e *engine, id, name string) []string {
	return []string{
		filepath.Join(e.s.folder("results"), id, outputName(name, ".md")),
		filepath.Join(e.s.folder("results"), id, outputName(name, ".diff")),
		filepath.Join(e.s.folder("responses"), id, outputName(name, ".html")),
	}
}

// writeAnswers gives a step its files, each with a text of its own.
func writeAnswers(t *testing.T, e *engine, id, name string) {
	t.Helper()
	for _, path := range answerFiles(e, id, name) {
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte("answer of "+path), 0o644))
	}
}

// answersOf says which of the files of a step are there with their text.
func answersOf(e *engine, id, name string) (present int) {
	for _, path := range answerFiles(e, id, name) {
		if got, err := os.ReadFile(path); err == nil && string(got) == "answer of "+path {
			present++
		}
	}
	return present
}

// stamp is what a finished step shows besides its files: its report and the
// note of its last event, which is the error of a failed step.
type stamp struct{ report, note string }

// stampRun gives every step a report, and each failed one an error as the note
// of its last event, saves the run, and says what it gave.
func stampRun(t *testing.T, e *engine, r *run) map[string]stamp {
	t.Helper()
	stamps := map[string]stamp{}
	for _, p := range r.Steps {
		p.Report = "report of " + p.Name
		if p.Status == "failed" {
			p.Events = append(p.Events, event{At: time.Now(), Status: "failed", Note: "error of " + p.Name})
		}
		stamps[p.Name] = stampOf(p)
	}
	must(t, e.persist(r))
	return stamps
}

func stampOf(p *step) stamp {
	note := ""
	if len(p.Events) > 0 {
		note = p.Events[len(p.Events)-1].Note
	}
	return stamp{p.Report, note}
}

// checkKept checks that every step that is not queued again has its files, its
// report and its error as before, and that no step.requeued record names it.
func checkKept(t *testing.T, e *engine, got *capturedEvents, r *run, before map[string]stamp) {
	t.Helper()
	for _, p := range r.Steps {
		if p.Status == "queued" {
			continue
		}
		if present := answersOf(e, r.ID, p.Name); present != 3 {
			t.Errorf("%s has %d of its 3 files, and it is %s", p.Name, present, p.Status)
		}
		if now := stampOf(p); now != before[p.Name] {
			t.Errorf("%s shows %+v, was %+v", p.Name, now, before[p.Name])
		}
		if noted := about(got, "step.requeued", p.Name); len(noted) != 0 {
			t.Errorf("step.requeued of the kept %s: %+v", p.Name, noted)
		}
	}
}

// TestRerunKeepsHeldStep: a step that an earlier run holds cannot run again, so
// a Rerun of a step before it leaves it done or failed, with its answer, its
// patch, its report and its error. A skipped step, or one that nobody holds, is
// queued again as before. x is the step that is rerun, c waited for x and for b of the earlier
// run, d is behind c and s behind x alone.
func TestRerunKeepsHeldStep(t *testing.T) {
	d, s := prompt{Name: "d.md", After: []string{"c.md"}}, prompt{Name: "s.md", After: []string{"x.md"}}
	canceled, done := []string{"canceled", "done"}, []string{"done", "done"}
	for _, test := range []struct {
		name     string
		first    []string // of a.md and b.md of the earlier run
		requires bool     // of c.md
		extra    []prompt
		statuses []string
		control  string // the run after the Rerun
		ticks    string // after two ticks
		ends     string // after x ended done and two more ticks
	}{
		{"the step is done", canceled, false, nil, []string{"done", "done"}, "[queued done]", "[running done]", "[done done]"},
		{"x was canceled before", canceled, false, nil, []string{"canceled", "done"}, "[queued done]", "[running done]", "[done done]"},
		{"d done behind it", canceled, false, []prompt{d}, []string{"done", "done", "done"}, "[queued done done]", "[running done done]", "[done done done]"},
		{"d skipped behind it", canceled, false, []prompt{d}, []string{"done", "done", "skipped"}, "[queued done queued]", "[running done skipped]", "[done done skipped]"},
		{"d not started behind it", canceled, false, []prompt{d}, []string{"done", "done", "not_started"}, "[queued done queued]", "[running done skipped]", "[done done skipped]"},
		{"a sibling that waited for nothing", canceled, false, []prompt{s}, []string{"done", "done", "done"}, "[queued done queued]", "[running done queued]", "[done done running]"},
		{"it failed and stays failed", canceled, false, nil, []string{"done", "failed"}, "[queued failed]", "[running failed]", "[done failed]"},
		{"it was skipped", canceled, false, nil, []string{"done", "skipped"}, "[queued queued]", "[running skipped]", "[done skipped]"},
		{"nobody holds it", done, false, nil, []string{"done", "done"}, "[queued queued]", "[running queued]", "[done running]"},
		{"the earlier run is gone", nil, false, nil, []string{"done", "done"}, "[queued queued]", "[running queued]", "[done running]"},
		{"b failed and it requires success", []string{"done", "failed"}, true, nil, []string{"done", "done"}, "[queued done]", "[running done]", "[done done]"},
		{"b failed and it is from before requires_success", []string{"done", "failed"}, false, nil, []string{"done", "old:done"}, "[queued queued]", "[running queued]", "[done running]"},
	} {
		for _, variant := range []string{"", ", after a restart before the Rerun", ", after a restart after the Rerun"} {
			t.Run(test.name+variant, func(t *testing.T) {
				got := captureEvents(t)
				settings := quietSettings(t, nil)
				e := idleEngine(t, settings)
				e.mu.Lock()
				earlier := earlierRun(t, e, test.first)
				items := append([]prompt{{Name: "x.md"}, {Name: "c.md", After: []string{"x.md"}, AfterSteps: []stepRef{{earlier, "b.md"}}, RequiresSuccess: test.requires}}, test.extra...)
				later := closedRun(t, e, items, test.statuses)
				for _, p := range later.Steps {
					writeAnswers(t, e, later.ID, p.Name)
				}
				before := stampRun(t, e, later)
				e.mu.Unlock()
				restart := func() {
					e.close()
					e = idleEngine(t, settings)
				}
				if strings.Contains(variant, "before") {
					restart()
				}
				e.mu.Lock()
				r := e.getRun(later.ID)
				must(t, e.control(r, r.getStep("x.md"), "rerun"))
				e.mu.Unlock()
				if strings.Contains(variant, "after the") {
					restart()
				}
				e.mu.Lock()
				t.Cleanup(e.mu.Unlock)
				r = e.getRun(later.ID)
				if states := fmt.Sprint(runStatuses(r)); states != test.control {
					t.Fatalf("after the Rerun: %s, want %s", states, test.control)
				}
				var requeued []string
				for _, p := range r.Steps {
					again := p.Status == "queued"
					if again {
						requeued = append(requeued, p.Name)
					}
					if present := answersOf(e, r.ID, p.Name); again && present != 0 {
						t.Errorf("%s has %d files, and it is queued again", p.Name, present)
					}
				}
				checkKept(t, e, got, r, before)
				if noted := about(got, "step.requeued", "c.md"); len(noted) != 0 != slices.Contains(requeued, "c.md") {
					t.Errorf("step.requeued of c.md: %+v, queued again: %v", noted, requeued)
				}
				fanTick(e, r)
				fanTick(e, r)
				if states := fmt.Sprint(runStatuses(r)); states != test.ticks {
					t.Fatalf("after the ticks: %s, want %s", states, test.ticks)
				}
				fanEnd(e, r, "x", "done")
				fanTick(e, r)
				fanTick(e, r)
				if states := fmt.Sprint(runStatuses(r)); states != test.ends {
					t.Fatalf("after x ended: %s, want %s", states, test.ends)
				}
				var skipped, want []string
				for _, record := range got.named("step.skipped") {
					skipped = append(skipped, record.Step)
				}
				for _, p := range r.Steps {
					if p.Status == "skipped" {
						want = append(want, p.Name)
					}
				}
				if !slices.Equal(skipped, want) {
					t.Errorf("skipped %v, want %v", skipped, want)
				}
				if finished := !r.Finished.IsZero(); finished != !strings.Contains(test.ends, "running") {
					t.Errorf("finished %v after %s", finished, test.ends)
				}
			})
		}
	}
}

// TestRerunKeptStepTakesNoPart: a step that stays done is not asked for a
// worker, a report or a copy of its prompt, since nothing of it is removed.
func TestRerunKeptStepTakesNoPart(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	e.mu.Lock()
	defer e.mu.Unlock()
	earlier := earlierRun(t, e, []string{"canceled", "done"})
	r := closedRun(t, e, []prompt{{Name: "x.md"}, {Name: "c.md", After: []string{"x.md"}, AfterSteps: []stepRef{{earlier, "b.md"}}}, {Name: "d.md", After: []string{"c.md"}}}, []string{"done", "done", "failed"})
	must(t, os.Remove(filepath.Join(e.s.folder("archive"), r.ID, "c.md")))
	must(t, os.Remove(filepath.Join(e.s.folder("archive"), r.ID, "d.md")))
	e.reports[job{r.ID, "c.md"}] = true
	e.workers[job{r.ID, "d.md"}] = func() {}
	affected, err := e.requeues(r, r.getStep("x.md"), "rerun")
	if err != nil || len(affected) != 1 || affected[0].Name != "x.md" {
		t.Fatalf("Rerun of x: %v, %v, want x alone", affected, err)
	}
	// What is queued again still needs its copy and no worker.
	must(t, os.Remove(filepath.Join(e.s.folder("archive"), r.ID, "x.md")))
	if _, err := e.requeues(r, r.getStep("x.md"), "rerun"); err == nil {
		t.Fatal("Rerun of x is accepted without the copy of x")
	}
}

// TestRerunInsideOneRun: a step that cannot run again after a Rerun keeps its
// result when it is done or failed, also inside one run. x is rerun and j
// waits for x and for y. A step that waits for a parent that is queued again
// is queued again too, since nobody knows yet how that one ends.
func TestRerunInsideOneRun(t *testing.T) {
	x, y, w := prompt{Name: "x.md", Chain: "a"}, prompt{Name: "y.md", Chain: "b"}, prompt{Name: "w.md", Chain: "b"}
	join := func(requires bool) prompt {
		return prompt{Name: "j.md", Chain: "a", After: []string{"x.md", "y.md"}, RequiresSuccess: requires}
	}
	k := prompt{Name: "k.md", Chain: "a", After: []string{"j.md"}}
	late := prompt{Name: "y.md", Chain: "b", After: []string{"w.md"}}
	b, c := prompt{Name: "b.md", Chain: "a", After: []string{"x.md"}}, prompt{Name: "c.md", Chain: "a", After: []string{"b.md"}}
	for _, test := range []struct {
		name     string
		items    []prompt
		statuses []string
		control  string // the run after the Rerun
		ticks    string // after two ticks
		ends     string // after x ended done and two more ticks
	}{
		{"y canceled and j done", []prompt{x, y, join(false)}, []string{"done", "canceled", "done"}, "[queued canceled done]", "[running canceled done]", "[done canceled done]"},
		{"y canceled and j failed", []prompt{x, y, join(false)}, []string{"done", "canceled", "failed"}, "[queued canceled failed]", "[running canceled failed]", "[done canceled failed]"},
		{"y skipped and j done", []prompt{x, y, join(false)}, []string{"done", "skipped", "done"}, "[queued skipped done]", "[running skipped done]", "[done skipped done]"},
		{"y failed and j requires success", []prompt{x, y, join(true)}, []string{"done", "failed", "done"}, "[queued failed done]", "[running failed done]", "[done failed done]"},
		{"y failed and j does not require it", []prompt{x, y, join(false)}, []string{"done", "failed", "done"}, "[queued failed queued]", "[running failed queued]", "[done failed running]"},
		{"y done", []prompt{x, y, join(false)}, []string{"done", "done", "done"}, "[queued done queued]", "[running done queued]", "[done done running]"},
		{"j skipped", []prompt{x, y, join(false)}, []string{"done", "canceled", "skipped"}, "[queued canceled queued]", "[running canceled skipped]", "[done canceled skipped]"},
		{"k done behind a kept j", []prompt{x, y, join(false), k}, []string{"done", "canceled", "done", "done"}, "[queued canceled done done]", "[running canceled done done]", "[done canceled done done]"},
		{"k failed behind a kept j", []prompt{x, y, join(false), k}, []string{"done", "canceled", "done", "failed"}, "[queued canceled done failed]", "[running canceled done failed]", "[done canceled done failed]"},
		{"k skipped behind a kept j", []prompt{x, y, join(false), k}, []string{"done", "canceled", "done", "skipped"}, "[queued canceled done queued]", "[running canceled done skipped]", "[done canceled done skipped]"},
		{"y done that should not have run", []prompt{x, w, late, join(false)}, []string{"done", "canceled", "done", "done"}, "[queued canceled done done]", "[running canceled done done]", "[done canceled done done]"},
		{"b canceled behind x", []prompt{x, b, c}, []string{"done", "canceled", "done"}, "[queued queued queued]", "[running queued queued]", "[done running queued]"},
	} {
		for _, variant := range []string{"", ", after a restart before the Rerun", ", after a restart after the Rerun"} {
			t.Run(test.name+variant, func(t *testing.T) {
				got := captureEvents(t)
				settings := quietSettings(t, func(c config) { c["chains"]["max_parallel_chains"] = 2 })
				e := idleEngine(t, settings)
				e.mu.Lock()
				r := closedRun(t, e, slices.Clone(test.items), test.statuses)
				for _, p := range r.Steps {
					writeAnswers(t, e, r.ID, p.Name)
				}
				before := stampRun(t, e, r)
				e.mu.Unlock()
				restart := func() {
					e.close()
					e = idleEngine(t, settings)
				}
				if strings.Contains(variant, "before") {
					restart()
				}
				e.mu.Lock()
				r = e.getRun(r.ID)
				must(t, e.control(r, r.getStep("x.md"), "rerun"))
				e.mu.Unlock()
				if strings.Contains(variant, "after the") {
					restart()
				}
				e.mu.Lock()
				t.Cleanup(e.mu.Unlock)
				r = e.getRun(r.ID)
				if states := fmt.Sprint(runStatuses(r)); states != test.control {
					t.Fatalf("after the Rerun: %s, want %s", states, test.control)
				}
				for _, p := range r.Steps {
					if present := answersOf(e, r.ID, p.Name); p.Status == "queued" && present != 0 {
						t.Errorf("%s has %d files, and it is queued again", p.Name, present)
					}
				}
				checkKept(t, e, got, r, before)
				fanTick(e, r)
				fanTick(e, r)
				if states := fmt.Sprint(runStatuses(r)); states != test.ticks {
					t.Fatalf("after the ticks: %s, want %s", states, test.ticks)
				}
				fanEnd(e, r, "x", "done")
				fanTick(e, r)
				fanTick(e, r)
				if states := fmt.Sprint(runStatuses(r)); states != test.ends {
					t.Fatalf("after x ended: %s, want %s", states, test.ends)
				}
				open := strings.Contains(test.ends, "running") || strings.Contains(test.ends, "queued")
				if finished := !r.Finished.IsZero(); finished == open {
					t.Errorf("finished %v after %s", finished, test.ends)
				}
			})
		}
	}
}
