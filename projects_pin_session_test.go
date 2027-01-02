package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const movedNote = "The folder of the project changed, so a new session starts"

// limitedStep is the step of a limitedNight.
const limitedStep = "1a-work.md"

// limitedNight is a run whose one step, in the project shop, hit a usage limit
// and waits for its next attempt. Each new session hits the limit once.
type limitedNight struct {
	s               *settings
	e               *engine
	id              string
	got             *capturedEvents
	folder, session string
	seen            string // run.json and projects.json as each start of the harness saw them
}

func startLimitedNight(t *testing.T, extra func(config)) *limitedNight {
	t.Helper()
	got := captureEvents(t)
	s, seen := seeingSettings(t, func(c config) {
		c["budget"]["retry_minutes"] = 60.0
		if extra != nil {
			extra(c)
		}
	})
	folder := projectFolderIn(t, s, "shop")
	storedProjects(t, s, shopAt(folder))
	return limitedNightIn(t, s, got, seen, folder)
}

// limitedNightIn starts the night with the project shop, which the list has
// already, in this folder.
func limitedNightIn(t *testing.T, s *settings, got *capturedEvents, seen, folder string) *limitedNight {
	t.Helper()
	e, id := startNight(t, s, map[string]string{limitedStep: promptWith("project: shop", "[BUDGET:1] Work")})
	limited := finish(t, e, id, stepIn(limitedStep, "waiting_for_budget"))
	n := &limitedNight{s: s, e: e, id: id, got: got, folder: folder, session: limited.Steps[0].Session, seen: seen}
	if n.session == "" {
		t.Fatal("the step has no session to go on with")
	}
	return n
}

// seeingSettings are placeSettings whose harness first copies projects.json and
// the run.json of the only run to the folder that it returns, as 1-projects.json
// and 1-run.json for the first start.
func seeingSettings(t *testing.T, extra func(config)) (*settings, string) {
	t.Helper()
	seen := t.TempDir()
	path := filepath.Join(t.TempDir(), "harness")
	must(t, os.WriteFile(path, []byte(`#!/bin/sh
echo start >> "$SEEN/starts"
n=$(grep -c start "$SEEN/starts")
cp "$RESULTS/.projects/projects.json" "$SEEN/$n-projects.json"
cp "$RESULTS"/*/.state/run.json "$SEEN/$n-run.json"
exec "$PLACE_HARNESS" "$@"
`), 0700))
	s := placeSettings(t, func(c config) {
		t.Setenv("PLACE_HARNESS", c["harness"]["command"].([]string)[0])
		c["harness"]["command"] = []string{path, "-p", "{prompt}"}
		if extra != nil {
			extra(c)
		}
	})
	t.Setenv("SEEN", seen)
	t.Setenv("RESULTS", s.folder("results"))
	return s, seen
}

// goOn ends the usage limit.
func (n *limitedNight) goOn() {
	locked(n.e, n.id, func(r *run) { r.Steps[0].Next = time.Now() })
	n.e.notify()
}

// limitedAgain lets the step go on, and returns it when its new session hit the
// limit of its own.
func (n *limitedNight) limitedAgain(t *testing.T) *step {
	t.Helper()
	n.goOn()
	r := finish(t, n.e, n.id, func(r *run) bool { return r.Steps[0].Status == "waiting_for_budget" && r.Steps[0].Waits == 2 })
	return r.Steps[0]
}

// notes are how many notes of the step say that the folder changed.
func movedNotes(p *step) (count int) {
	for _, e := range p.Events {
		if e.Note == movedNote {
			count++
		}
	}
	return count
}

// attemptLines are what the step log says about its attempts.
func (n *limitedNight) attemptLines(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(n.s.folder("results"), n.id, ".state", limitedStep+".log"))
	must(t, err)
	var lines []string
	for line := range strings.Lines(string(b)) {
		if _, resuming, ok := strings.Cut(line, "(resuming: "); ok {
			lines = append(lines, strings.TrimSuffix(strings.TrimSpace(resuming), ")"))
		}
	}
	return lines
}

// A project that the list gives another folder drops the session at the launch,
// so that step.started is right.
func TestProjectPinSessionPathChanged(t *testing.T) {
	n := startLimitedNight(t, nil)
	moved := projectFolderIn(t, n.s, "moved")
	if response := putProject(t, n.e, "shop", changeBody("Web shop", moved, nil)); response.Code != 200 {
		t.Fatalf("PUT: %d %s", response.Code, response.Body)
	}
	p := n.limitedAgain(t)
	if p.Session == "" || p.Session == n.session || movedNotes(p) != 1 {
		t.Errorf("the session is %q, before it was %q, and the notes are %+v", p.Session, n.session, p.Events)
	}
	started := about(n.got, "step.started", limitedStep)
	if len(started) != 2 || !is(started[0], "resuming", false) || !lacks(started[0], "note") || !is(started[1], "resuming", false) || !is(started[1], "note", movedNote) || !is(started[1], "project", "shop") {
		t.Errorf("step.started: %+v", started)
	}
	if lost := n.got.named("step.session_lost"); len(lost) != 0 {
		t.Errorf("the change is told twice: %+v", lost)
	}
	wantPin(t, "the step", p.Project, stepProject{ID: "shop", Name: "Web shop", Path: moved, Inode: inodeAt(t, moved)})
	if got := workedIn(t); !reflect.DeepEqual(got, []string{n.folder, moved}) {
		t.Errorf("the harness worked in %v, want %s and %s", got, n.folder, moved)
	}
}

// Another folder at the same path is found by the look of the attempt. run.json
// has no session any more before the harness starts.
func TestProjectPinSessionFolderReplaced(t *testing.T) {
	n := startLimitedNight(t, nil)
	replaceFolder(t, n.folder)
	p := n.limitedAgain(t)
	if p.Session == "" || p.Session == n.session || movedNotes(p) != 1 {
		t.Errorf("the session is %q, before it was %q, and the notes are %+v", p.Session, n.session, p.Events)
	}
	want := stepProject{ID: "shop", Name: "Web shop", Path: n.folder, Inode: inodeAt(t, n.folder)}
	wantPin(t, "the step", p.Project, want)
	lost := oneAbout(t, n.got, "step.session_lost", limitedStep)
	if !is(lost, "harness", "harness") || !strings.Contains(fieldText(lost.Data["err"]), "the folder of the project is another one than before") {
		t.Errorf("step.session_lost: %+v", lost)
	}
	var seen run
	jsonFile(t, filepath.Join(n.seen, "2-run.json"), &seen)
	if q := seen.Steps[0]; q.Session != "" || q.Told != nil || q.Status != "running" || movedNotes(q) != 1 {
		t.Errorf("the harness started beside %+v", q)
	}
	wantPin(t, "run.json at the start of the harness", seen.Steps[0].Project, want)
	if lines := n.attemptLines(t); !reflect.DeepEqual(lines, []string{"false", "false"}) {
		t.Errorf("the step log says resuming %v", lines)
	}
}

// A link of the workdir that leads to another folder in the project drops the
// session too. A plain folder that was made again does not: a checkout does that.
func TestProjectPinSessionWorkdir(t *testing.T) {
	workdirRun := func(t *testing.T) (*placeRun, string, string) {
		p := newPlaceRun(t, promptWith("project: shop\nworkdir: current", "Work"), nil)
		one, two := filepath.Join(p.folder, "one"), filepath.Join(p.folder, "two")
		must(t, os.Mkdir(one, 0700))
		must(t, os.Mkdir(two, 0700))
		return p, one, two
	}
	t.Run("another link", func(t *testing.T) {
		p, one, two := workdirRun(t)
		link := filepath.Join(p.folder, "current")
		linkOrSkip(t, one, link)
		first := p.attempt(t.Context())
		harnessGiven(t, first)
		want := stepProject{ID: "shop", Name: "Web shop", Path: p.folder, Inode: inodeAt(t, p.folder), Workdir: one}
		wantPin(t, "the first attempt", p.step().Project, want)
		must(t, os.Remove(link))
		linkOrSkip(t, two, link)
		p.in.session = first.session
		second := p.attempt(t.Context())
		harnessGiven(t, second)
		q := p.step()
		if second.session == first.session || movedNotes(&q) != 1 {
			t.Errorf("session %q after %q, notes %+v", second.session, first.session, q.Events)
		}
		want.Workdir = two
		wantPin(t, "the second attempt", q.Project, want)
		if got := workedIn(t); !reflect.DeepEqual(got, []string{one, two}) {
			t.Errorf("the harness worked in %v, want %s and %s", got, one, two)
		}
	})
	t.Run("the folder made again", func(t *testing.T) {
		p, one, _ := workdirRun(t)
		current := filepath.Join(p.folder, "current")
		must(t, os.Rename(one, current))
		first := p.attempt(t.Context())
		harnessGiven(t, first)
		replaceFolder(t, current)
		p.in.session = first.session
		o := p.attempt(t.Context())
		if q := p.step(); o.err != nil || o.session != first.session || movedNotes(&q) != 0 {
			t.Errorf("session %q after %q, %v, notes %+v", o.session, first.session, o.err, q.Events)
		}
	})
}

func TestProjectPinElsewhere(t *testing.T) {
	pin := stepProject{ID: "shop", Name: "Shop", Path: "/srv/shop", Inode: 7, Workdir: "/srv/shop/a"}
	for name, test := range map[string]struct {
		change func(was, now *stepProject)
		want   bool
	}{
		"the same":                    {func(_, _ *stepProject) {}, false},
		"another name":                {func(_, now *stepProject) { now.Name = "Shop 2" }, false},
		"another path":                {func(_, now *stepProject) { now.Path = "/srv/two" }, true},
		"another machine":             {func(_, now *stepProject) { now.Machine = "nas" }, true},
		"another inode":               {func(_, now *stepProject) { now.Inode = 8 }, true},
		"another workdir":             {func(_, now *stepProject) { now.Workdir = "/srv/shop/b" }, true},
		"the project itself before":   {func(was, _ *stepProject) { was.Workdir = "" }, true},
		"nobody looked now":           {func(_, now *stepProject) { now.Inode, now.Workdir = 0, "" }, false},
		"nobody looked before":        {func(was, _ *stepProject) { was.Inode, was.Workdir = 0, "" }, false},
		"no path before":              {func(was, _ *stepProject) { *was = stepProject{ID: "shop"} }, false},
		"another path, nobody looked": {func(was, now *stepProject) { was.Inode, now.Path = 0, "/srv/two" }, true},
	} {
		was, now := pin, pin
		test.change(&was, &now)
		if got := was.elsewhere(now); got != test.want {
			t.Errorf("%s: %t, want %t", name, got, test.want)
		}
	}
	if (*stepProject)(nil).elsewhere(pin) {
		t.Error("a step without a pin has another folder")
	}
}

// The same folder keeps its session, also when the project has another name.
func TestProjectPinSessionKept(t *testing.T) {
	n := startLimitedNight(t, nil)
	if response := putProject(t, n.e, "shop", changeBody("Shop 2", n.folder, nil)); response.Code != 200 {
		t.Fatalf("PUT: %d %s", response.Code, response.Body)
	}
	n.goOn()
	r := finish(t, n.e, n.id, ended)
	p := r.Steps[0]
	if p.Status != "done" || p.Session != n.session || movedNotes(p) != 0 || len(n.got.named("step.session_lost")) != 0 {
		t.Errorf("the step is %s, the session is %q, before it was %q, the notes are %+v", p.Status, p.Session, n.session, p.Events)
	}
	wantPin(t, "the step", p.Project, stepProject{ID: "shop", Name: "Shop 2", Path: n.folder, Inode: inodeAt(t, n.folder)})
	if lines := n.attemptLines(t); !reflect.DeepEqual(lines, []string{"false", "true"}) {
		t.Errorf("the step log says resuming %v", lines)
	}
}

// A run of an earlier build has no pin, so nothing says that its session worked
// in another folder.
func TestProjectPinSessionWithoutPin(t *testing.T) {
	n := startLimitedNight(t, nil)
	locked(n.e, n.id, func(r *run) {
		r.Steps[0].Project = nil
		must(t, n.e.persist(r))
	})
	replaceFolder(t, n.folder)
	n.goOn()
	p := finish(t, n.e, n.id, ended).Steps[0]
	if p.Status != "done" || p.Session != n.session || movedNotes(p) != 0 {
		t.Errorf("the step is %s, the session is %q, before it was %q, the notes are %+v", p.Status, p.Session, n.session, p.Events)
	}
	wantPin(t, "the step", p.Project, stepProject{ID: "shop", Name: "Web shop", Path: n.folder, Inode: inodeAt(t, n.folder)})
}

// A pin without a path, of a project that was unknown, says nothing about the
// folder of the session either.
func TestProjectPinSessionWithoutPath(t *testing.T) {
	p := resumedPlaceRun(t)
	locked(p.e, p.j.run, func(r *run) {
		r.Steps[0].Project = &stepProject{ID: "shop", Problem: "there is no project with this ID"}
	})
	if o := p.attempt(t.Context()); o.err != nil || o.session != p.in.session {
		t.Errorf("session %q, %v, want %q", o.session, o.err, p.in.session)
	}
	wantPin(t, "the step", p.step().Project, stepProject{ID: "shop", Name: "Web shop", Path: p.folder, Inode: inodeAt(t, p.folder)})
}

// A step that is canceled during the look stays canceled, whatever the look finds.
func TestProjectPinSessionCanceled(t *testing.T) {
	t.Run("its worker ends", func(t *testing.T) {
		shortProjectLook(t, 30*time.Second)
		var asked <-chan struct{}
		n := startLimitedNight(t, nil)
		replaceFolder(t, n.folder)
		asked, _ = blockedProjectLook(t)
		n.goOn()
		inTime(t, func() outcome { <-asked; return outcome{} })
		cancelStep(t, n.e, n.id, limitedStep)
		finish(t, n.e, n.id, ended)
		freeWorkers(t, n.e)
		locked(n.e, n.id, func(r *run) {
			if p := r.Steps[0]; p.Status != "canceled" || movedNotes(p) != 0 || p.Session != n.session {
				t.Errorf("the canceled step: %+v", p)
			}
		})
		if len(workedIn(t)) != 1 || len(n.got.named("step.session_lost")) != 0 {
			t.Errorf("the harness worked in %v, events %+v", workedIn(t), n.got.named("step.session_lost"))
		}
	})
	t.Run("just before the save", func(t *testing.T) {
		p := resumedPlaceRun(t)
		replaceFolder(t, p.folder)
		onProjectLook(t, func(int) {
			locked(p.e, p.j.run, func(r *run) { r.Steps[0].Status = "canceled" })
		})
		before := p.step()
		o := p.attempt(t.Context())
		if !errors.Is(o.err, context.Canceled) || o.started {
			t.Errorf("the attempt: started %t, %v", o.started, o.err)
		}
		if after := p.step(); after.Status != "canceled" || after.Session != before.Session || after.Project != before.Project || len(after.Events) != len(before.Events) {
			t.Errorf("the canceled step changed from %+v to %+v", before, after)
		}
	})
}

// A run that cannot be saved starts no harness, and its step stays as it was.
func TestProjectPinNotSaved(t *testing.T) {
	refused := func(t *testing.T, p *placeRun) {
		t.Helper()
		got := captureEvents(t)
		before, starts := p.step(), len(workedIn(t))
		blockRunState(t, p.e, p.j.run)
		var cause error
		p.in.cancel = func(err error) { cause = err }
		o := p.attempt(t.Context())
		if !errors.Is(o.err, errStateNotSaved) || !errors.Is(cause, errStateNotSaved) || o.started || len(workedIn(t)) != starts {
			t.Errorf("the attempt ended with %v, its cause is %v, started %t", o.err, cause, o.started)
		}
		if after := p.step(); !reflect.DeepEqual(after, before) || after.Project != before.Project {
			t.Errorf("the step changed from %+v to %+v", before, after)
		}
		if found := got.named("step.session_lost"); len(found) != 0 {
			t.Errorf("a record of what is not saved: %+v", found)
		}
	}
	t.Run("a dropped session", func(t *testing.T) {
		p := resumedPlaceRun(t)
		replaceFolder(t, p.folder)
		refused(t, p)
	})
	t.Run("only a new pin", func(t *testing.T) {
		refused(t, newPlaceRun(t, promptWith("project: shop", "Work"), nil))
	})
	t.Run("the same pin needs no save", func(t *testing.T) {
		p := resumedPlaceRun(t)
		blockRunState(t, p.e, p.j.run)
		if folder, err := p.e.attemptWorkdir(t.Context(), p.s, p.j, &p.in, p.in.options); err != nil || folder != p.folder {
			t.Errorf("%q, %v, want %q", folder, err, p.folder)
		}
	})
}

// resumedPlaceRun is a placeRun whose step has a session in the project shop.
func resumedPlaceRun(t *testing.T) *placeRun {
	t.Helper()
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	first := p.attempt(t.Context())
	harnessGiven(t, first)
	p.in.session = first.session
	return p
}

// step is a copy of the step of the run.
func (p *placeRun) step() (copied step) {
	locked(p.e, p.j.run, func(r *run) {
		copied = *r.Steps[0]
		copied.Events = append([]event(nil), copied.Events...)
	})
	return copied
}

// onProjectLook runs do after each look at the folder of a project, with the
// number of the look from 1, before the attempt has its answer.
func onProjectLook(t *testing.T, do func(look int)) {
	t.Helper()
	before, looks := projectLook, 0
	projectLook = func(s *settings, p project, workdir string) (projectPlace, *projectProblem) {
		place, problem := before(s, p, workdir)
		looks++
		do(looks)
		return place, problem
	}
	t.Cleanup(func() { projectLook = before })
}
