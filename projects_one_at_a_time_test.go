package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Most tests of this rule have an engine that stands still: the test holds its
// lock and calls advance by hand. The folders do not exist, because the rule
// never looks at the disk.

// aloneAt is a project with one_at_a_time on or off.
func aloneAt(id, path string, alone bool) project {
	p := newProject(id, "The "+id, path, time.Now())
	p.OneAtATime = alone
	return p
}

// projectEngine is a fanEngine with these projects.
func projectEngine(t *testing.T, lanes int, list ...project) *engine {
	t.Helper()
	e := fanEngine(t, lanes)
	e.projects.Projects = list
	return e
}

// projectRun is fanRun with the project of a step behind its name, such as
// "x@shop b root". Its steps have the number of their place on the line, as
// steps from the Queue do.
func projectRun(t *testing.T, e *engine, lines ...string) *run {
	t.Helper()
	ids, plain := map[string]string{}, []string{}
	for _, line := range lines {
		head, rest, _ := strings.Cut(line, " ")
		name, id, _ := strings.Cut(head, "@")
		ids[name+".md"], plain = id, append(plain, name+" "+rest)
	}
	r := fanRun(t, e, plain...)
	for i, p := range r.Steps {
		p.Number = stepNumber(r, i)
		if id := ids[p.Name]; id != "" {
			p.Project = pinNow(t, e, id)
		}
	}
	return r
}

// pinNow is the pin of a prompt of this project at the start of a run.
func pinNow(t *testing.T, e *engine, id string) *stepProject {
	t.Helper()
	_, options, _ := parseMarkdown([]byte(promptWith("project: "+id, "Work")))
	return e.pinAtStart(options)
}

// waitsNow are the steps that wait, each with the word of the API and, for a
// project, the step that has it: "y project 1a The shop, z lane".
func waitsNow(e *engine, r *run) string {
	var all []string
	waits := e.waitWords(r)
	for _, p := range r.Steps {
		wait, waiting := waits[p.Name]
		if !waiting {
			continue
		}
		text := stepTitle(p) + " " + wait.WaitsFor
		if wait.Behind != nil {
			text += " " + wait.Behind.Label + " " + wait.Behind.Project
		}
		all = append(all, text)
	}
	return strings.Join(all, ", ")
}

func wantProject(t *testing.T, e *engine, r *run, when, running, waits string) {
	t.Helper()
	if at, said := fanSteps(e, r, "running"), waitsNow(e, r); at != running || said != waits {
		t.Fatalf("%s: running %q, waiting %q, want %q and %q", when, at, said, running, waits)
	}
}

// TestProjectOneAtATimePairs: of two chains in folders that touch, the second
// waits when either project wants one prompt at a time. All others run together.
func TestProjectOneAtATimePairs(t *testing.T) {
	for name, pair := range map[string]struct {
		x, y  string // the projects of both prompts, "" for none
		paths [2]string
		touch bool
	}{
		"the same project":               {"first", "first", [2]string{"/srv/shop", "/srv/none"}, true},
		"two projects of one folder":     {"first", "second", [2]string{"/srv/shop", "/srv/shop"}, true},
		"the second lies inside":         {"first", "second", [2]string{"/srv/shop", "/srv/shop/a/cart"}, true},
		"the second lies around":         {"first", "second", [2]string{"/srv/shop/a/cart", "/srv/shop"}, true},
		"siblings that begin the same":   {"first", "second", [2]string{"/srv/shop", "/srv/shop2"}, false},
		"siblings, the longer one first": {"first", "second", [2]string{"/srv/shop2", "/srv/shop"}, false},
		"two other folders":              {"first", "second", [2]string{"/srv/shop", "/home/night/notes"}, false},
		"only the first has a project":   {"first", "", [2]string{"/srv/shop", "/srv/shop"}, false},
		"only the second has a project":  {"", "first", [2]string{"/srv/shop", "/srv/shop"}, false},
		"no project":                     {"", "", [2]string{"/srv/shop", "/srv/shop"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := fanEngine(t, 3)
			for _, alone := range [][2]bool{{true, true}, {true, false}, {false, true}, {false, false}} {
				e.projects.Projects = []project{aloneAt("first", pair.paths[0], alone[0]), aloneAt("second", pair.paths[1], alone[1])}
				r := projectRun(t, e, "x@"+pair.x+" a", "y@"+pair.y+" b")
				when := fmt.Sprintf("with the switches %v", alone)
				if !pair.touch || !alone[0] && (!alone[1] || pair.x == pair.y) {
					wantProject(t, e, r, when+" before the start", "", "")
					fanTick(e, r)
					wantProject(t, e, r, when, "x y", "")
					fanEnd(e, r, "x", "done")
				} else {
					wantProject(t, e, r, when+" before the start", "", "y project 1a The first")
					fanTick(e, r)
					wantProject(t, e, r, when, "x", "y project 1a The first")
					if behind := e.waitWords(r)["y.md"].Behind; behind.Run != r.ID || behind.Step != "x.md" {
						t.Fatalf("%s: behind %+v", when, behind)
					}
					fanEnd(e, r, "x", "done")
					wantProject(t, e, r, when+" after x", "", "")
					fanTick(e, r)
					wantProject(t, e, r, when+" and a tick after x", "y", "")
				}
				fanEnd(e, r, "y", "done")
				fanTick(e, r)
				if r.Finished.IsZero() {
					t.Fatalf("%s the run did not finish: %v", when, runStatuses(r))
				}
			}
		})
	}
}

// TestProjectOneAtATimeHolders: a step has its folder from its start until its
// worker ended, also while it waits for its next attempt.
func TestProjectOneAtATimeHolders(t *testing.T) {
	shop := aloneAt("shop", "/srv/shop", true)
	for _, state := range []string{"retrying", "waiting_for_budget"} {
		t.Run(state, func(t *testing.T) {
			e := projectEngine(t, 3, shop)
			r := projectRun(t, e, "x@shop a", "y@shop b")
			fanTick(e, r)
			fanEnd(e, r, "x", state)
			r.getStep("x.md").Next = time.Now().Add(time.Hour)
			fanTick(e, r)
			wantProject(t, e, r, "while x waits for its time", "", "y project 1a The shop")
			r.getStep("x.md").Next = time.Time{}
			fanTick(e, r)
			wantProject(t, e, r, "when x goes on", "x", "y project 1a The shop")
			fanEnd(e, r, "x", "failed")
			fanTick(e, r)
			wantProject(t, e, r, "after x", "y", "")
		})
	}
	t.Run("canceled, and its worker ends later", func(t *testing.T) {
		e := projectEngine(t, 3, shop)
		r := projectRun(t, e, "x@shop a", "y@shop b")
		fanTick(e, r)
		must(t, e.control(r, r.getStep("x.md"), "cancel"))
		for range 2 {
			fanTick(e, r)
			wantProject(t, e, r, "while the worker of x ends", "", "y project 1a The shop")
		}
		delete(e.workers, job{r.ID, "x.md"})
		fanTick(e, r)
		wantProject(t, e, r, "after the worker of x ended", "y", "")
	})
	t.Run("canceled in a run that finished", func(t *testing.T) {
		e := projectEngine(t, 4, aloneAt("shop", "/srv/shop", false))
		before := projectRun(t, e, "w@shop a", "v@shop b")
		fanTick(e, before)
		wantProject(t, e, before, "with the switch off", "w v", "")
		for _, p := range before.Steps {
			must(t, e.control(before, p, "cancel"))
		}
		fanTick(e, before)
		e.projects.Projects = []project{shop}
		r := projectRun(t, e, "y@shop a")
		for range 20 { // the workers have no order
			wantProject(t, e, r, "while both workers end", "", "y project 1b The shop")
		}
		fanTick(e, r)
		if behind := e.waitWords(r)["y.md"].Behind; behind == nil || behind.Run != before.ID || behind.Step != "v.md" {
			t.Fatalf("behind %+v", behind)
		}
		delete(e.workers, job{before.ID, "v.md"})
		fanTick(e, r)
		wantProject(t, e, r, "while the worker of w ends", "", "y project 1a The shop")
		delete(e.workers, job{before.ID, "w.md"})
		fanTick(e, r)
		wantProject(t, e, r, "after both workers", "y", "")
	})
	t.Run("at work in a run that waits behind this one", func(t *testing.T) {
		// It goes on only after this run, so this run must not wait for it.
		e := projectEngine(t, 3, shop)
		r := projectRun(t, e, "y@shop a")
		later := projectRun(t, e, "x@shop a")
		later.Steps[0].Status, later.Steps[0].Attempts = "retrying", 1
		wantProject(t, e, r, "before the start", "", "")
		fanTick(e, r)
		wantProject(t, e, r, "after a tick", "y", "")
	})
	t.Run("a step that waits for its output folder", func(t *testing.T) {
		e := projectEngine(t, 3, shop)
		r := projectRun(t, e, "x@shop a", "y@shop b")
		fanTick(e, r)
		e.folderWaits[job{r.ID, "x.md"}] = true
		fanTick(e, r)
		wantProject(t, e, r, "while the folder of x is silent", "x", "x folder, y project 1a The shop")
		r.Paused = true
		wantProject(t, e, r, "while the run is paused", "x", "x folder")
	})
}

// recovered reads the runs again, as a restart does, and gives back r.
func recovered(t *testing.T, e *engine, r *run) *run {
	t.Helper()
	for j := range e.workers {
		delete(e.workers, j)
	}
	must(t, e.persist(r))
	e.runs = nil
	must(t, e.recover())
	return e.getRun(r.ID)
}

// TestProjectOneAtATimeRestart: a step that a restart interrupted goes on
// before others of its folder, also before those that stand earlier in the run.
func TestProjectOneAtATimeRestart(t *testing.T) {
	t.Run("one was at work", func(t *testing.T) {
		e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", true))
		r := projectRun(t, e, "first@shop a", "second@shop b", "x@shop c", "apart d")
		r.getStep("x.md").Attempts = 1
		transition(r, r.getStep("x.md"), change{state: "running"}, time.Now())
		r = recovered(t, e, r)
		wantProject(t, e, r, "after the restart", "", "first project 1c The shop, second project 1c The shop")
		fanTick(e, r)
		wantProject(t, e, r, "a tick later", "x apart", "first project 1c The shop, second project 1c The shop")
		fanEnd(e, r, "x", "done")
		fanTick(e, r)
		wantProject(t, e, r, "after x", "first apart", "second project 1a The shop")
	})
	t.Run("two were at work", func(t *testing.T) {
		// The switch was turned on while both worked.
		e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", true))
		r := projectRun(t, e, "first@shop a", "x@shop b", "y@shop c")
		for _, p := range r.Steps[1:] {
			p.Attempts = 1
			transition(r, p, change{state: "running"}, time.Now())
		}
		r = recovered(t, e, r)
		for _, want := range [][2]string{
			{"x", "first project 1b The shop, y project 1b The shop"},
			{"y", "first project 1c The shop"},
			{"first", ""},
		} {
			fanTick(e, r)
			wantProject(t, e, r, "when "+want[0]+" goes on", want[0], want[1])
			fanEnd(e, r, want[0], "done")
		}
		fanTick(e, r)
		if r.Finished.IsZero() {
			t.Fatalf("the run did not finish: %v", runStatuses(r))
		}
	})
}

// TestProjectOneAtATimeGraphs: splits and joins in one project run one after
// the other, and two projects run beside each other. Each tick ends what ran.
func TestProjectOneAtATimeGraphs(t *testing.T) {
	for name, test := range map[string]struct {
		lines []string
		want  string
	}{
		"a split and its join": {
			[]string{"root@shop a", "x@shop a root", "y@shop b root", "z@shop c root", "join@shop a x y z"},
			"root, x, y, z, join",
		},
		"joins over two projects": {
			[]string{"a@shop a", "b@other b", "x@shop a a b", "y@other b a b", "z@shop c a", "last@other a x y z", "end@shop b y z"},
			"a b, x y, z, last end",
		},
		"three chains": {
			[]string{"a@shop a", "b@shop b", "c@other c", "d@shop a a", "e@shop b b", "f@other c c"},
			"a c, b f, d, e",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", true), aloneAt("other", "/srv/other", true))
			r := projectRun(t, e, test.lines...)
			var ran []string
			for range len(test.lines) + 1 {
				fanTick(e, r)
				if at := fanSteps(e, r, "running"); at != "" {
					ran = append(ran, at)
					for _, step := range strings.Fields(at) {
						fanEnd(e, r, step, "done")
					}
				}
			}
			if got := strings.Join(ran, ", "); got != test.want || r.Finished.IsZero() {
				t.Fatalf("ran %q, want %q, finished %v", got, test.want, r.Finished)
			}
		})
	}
}

// TestProjectOneAtATimeLanes: a step that waits for its project leaves the lane
// to a later one. It says so also while no lane is free.
func TestProjectOneAtATimeLanes(t *testing.T) {
	for lanes, want := range map[int][2]string{
		1: {"x", "y project 1a The shop, z lane, w lane, v project 1a The shop"},
		2: {"x z", "y project 1a The shop, w lane, v project 1a The shop"},
		3: {"x z w", "y project 1a The shop, v project 1a The shop"},
	} {
		t.Run(fmt.Sprintf("%d lanes", lanes), func(t *testing.T) {
			e := projectEngine(t, lanes, aloneAt("shop", "/srv/shop", true), aloneAt("other", "/srv/other", true))
			r := projectRun(t, e, "x@shop a", "y@shop b", "z@other c", "w d", "v@shop e")
			wantProject(t, e, r, "before the start", "", want[1])
			fanTick(e, r)
			wantProject(t, e, r, "after a tick", want[0], want[1])
		})
	}
}

// TestProjectOneAtATimeRetry: a step that is tried again while another one
// works in its project waits for that one.
func TestProjectOneAtATimeRetry(t *testing.T) {
	e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", true))
	r := projectRun(t, e, "x@shop a", "y@shop b", "z@shop c")
	fanTick(e, r)
	fanEnd(e, r, "x", "failed")
	fanTick(e, r)
	must(t, e.control(r, r.getStep("x.md"), "retry"))
	fanTick(e, r)
	wantProject(t, e, r, "after Retry of x", "y", "x project 1b The shop, z project 1b The shop")
	fanEnd(e, r, "y", "done")
	fanTick(e, r)
	wantProject(t, e, r, "after y", "x", "z project 1a The shop")
}

// TestProjectOneAtATimeStop: the stop time ends a step that waits for its
// project as any other that did not start.
func TestProjectOneAtATimeStop(t *testing.T) {
	for trigger, want := range map[string]string{"manual": "moved", "immediate": "not_started"} {
		t.Run(trigger, func(t *testing.T) {
			e := projectEngine(t, 3, aloneAt("shop", "/srv/shop", true))
			r := projectRun(t, e, "x@shop a", "y@shop b")
			r.Trigger = trigger
			fanTick(e, r)
			r.Stop = time.Now().Add(-time.Second)
			wantProject(t, e, r, "at the stop time", "x", "")
			fanTick(e, r)
			if got := r.getStep("y.md").Status; got != want {
				t.Fatalf("y is %s, want %s", got, want)
			}
			fanEnd(e, r, "x", "done")
			fanTick(e, r)
			if r.Finished.IsZero() {
				t.Fatalf("the run did not finish: %v", runStatuses(r))
			}
		})
	}
}
