package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

// TestRerunKeepsHeldStep: a step that an earlier run holds cannot run again, so
// a Rerun of a step before it leaves it done, with its answer, its patch and
// its report. A step that is not done, or that nobody holds, is queued again as
// before. x is the step that is rerun, c waited for x and for b of the earlier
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
		{"it failed", canceled, false, nil, []string{"done", "failed"}, "[queued queued]", "[running skipped]", "[done skipped]"},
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
					if present := answersOf(e, r.ID, p.Name); again && present != 0 || !again && present != 3 {
						t.Errorf("%s has %d of its 3 files, and it is %s", p.Name, present, p.Status)
					}
				}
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
	r := closedRun(t, e, []prompt{{Name: "x.md"}, {Name: "c.md", After: []string{"x.md"}, AfterSteps: []stepRef{{earlier, "b.md"}}}}, []string{"done", "done"})
	must(t, os.Remove(filepath.Join(e.s.folder("archive"), r.ID, "c.md")))
	e.reports[job{r.ID, "c.md"}] = true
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

// TestRerunInsideOneRun: nothing changes inside one run. A join behind a step
// of its own run that was canceled is queued again with the Rerun, and skipped.
func TestRerunInsideOneRun(t *testing.T) {
	e := fanEngine(t, 2)
	r := closedRun(t, e, []prompt{{Name: "x.md", Chain: "a"}, {Name: "y.md", Chain: "b"}, {Name: "j.md", Chain: "a", After: []string{"x.md", "y.md"}}}, []string{"done", "canceled", "done"})
	must(t, e.control(r, r.getStep("x.md"), "rerun"))
	if states := fmt.Sprint(runStatuses(r)); states != "[queued canceled queued]" {
		t.Fatalf("after the Rerun: %s", states)
	}
	fanTick(e, r)
	fanTick(e, r)
	if states := fmt.Sprint(runStatuses(r)); states != "[running canceled skipped]" {
		t.Fatalf("after the ticks: %s", states)
	}
}
