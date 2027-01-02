package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// inodeAt is the inode of a folder, which the test knows without NightAgent.
func inodeAt(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	return info.Sys().(*syscall.Stat_t).Ino
}

// runOnDisk is the run as run.json has it now.
func runOnDisk(t *testing.T, e *engine, id string) *run {
	t.Helper()
	b, err := os.ReadFile(e.statePath(id))
	must(t, err)
	var r run
	must(t, json.Unmarshal(b, &r))
	return &r
}

// pinsAtStart notes the pins of the first run.json of each run, by the name of
// the step. The second value says whether there is such a step.
func pinsAtStart(t *testing.T) func(name string) (*stepProject, bool) {
	t.Helper()
	var mu sync.Mutex
	pins := map[string]*stepProject{}
	previous := saveNewRun
	saveNewRun = func(e *engine, r *run) error {
		if err := previous(e, r); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		for _, p := range runOnDisk(t, e, r.ID).Steps {
			pins[p.Name] = p.Project
		}
		return nil
	}
	t.Cleanup(func() { saveNewRun = previous })
	return func(name string) (*stepProject, bool) {
		mu.Lock()
		defer mu.Unlock()
		pin, known := pins[name]
		return pin, known
	}
}

func wantPin(t *testing.T, what string, got *stepProject, want stepProject) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s: the pin is %+v, want %+v", what, got, want)
	}
}

// The start pins the project by what the list says, without a look at the disk.
// A project that cannot be used does not stop the start.
func TestProjectPinAtStart(t *testing.T) {
	shop := func(folder, machine, problem string) *stepProject {
		return &stepProject{ID: "shop", Name: "Web shop", Machine: machine, Path: folder, Problem: problem}
	}
	for name, test := range map[string]struct {
		front  string
		change func(*project)
		file   string // of the projects, in place of the project shop
		config func(t *testing.T, c config)
		want   func(folder string) *stepProject
	}{
		"usable":           {front: "project: shop", want: func(folder string) *stepProject { return shop(folder, "", "") }},
		"with a workdir":   {front: "project: shop\nworkdir: cart", want: func(folder string) *stepProject { return shop(folder, "", "") }},
		"no project":       {front: "model: small", want: func(string) *stepProject { return nil }},
		"an empty project": {front: "project:", want: func(string) *stepProject { return nil }},
		"unknown": {front: "project: other", want: func(string) *stepProject {
			return &stepProject{ID: "other", Problem: "there is no project with this ID"}
		}},
		"removed":   {front: "project: shop", change: func(p *project) { p.State = projectStateRemoved }, want: func(folder string) *stepProject { return shop(folder, "", "it was removed") }},
		"not ready": {front: "project: shop", change: func(p *project) { p.State = "creating" }, want: func(folder string) *stepProject { return shop(folder, "", "it is not ready") }},
		"on another machine": {front: "project: shop", change: func(p *project) { p.Machine = "nas" }, want: func(folder string) *stepProject {
			return shop(folder, "nas", "its folder is on another machine, where this release cannot work")
		}},
		"through nightagent-ssh": {front: "project: shop", config: wrapperIn("command", "-p", "{prompt}"), want: func(folder string) *stepProject {
			return shop(folder, "", "the harness runs on another machine through nightagent-ssh, and the folder is on this one")
		}},
		"a list that cannot be read": {front: "project: shop", file: `{"version":2,"projects":[]}`, want: func(string) *stepProject { return &stepProject{ID: "shop", Problem: "cannot read the projects"} }},
	} {
		t.Run(name, func(t *testing.T) {
			s := placeSettings(t, func(c config) {
				if test.config != nil {
					test.config(t, c)
				}
			})
			p := shopAt(projectFolderIn(t, s, "shop"))
			if test.change != nil {
				test.change(&p)
			}
			storedProjects(t, s, p)
			if test.file != "" {
				projectsFileOf(t, s, test.file)
			}
			pins := pinsAtStart(t)
			startNight(t, s, map[string]string{"1a-work.md": promptWith(test.front, "Work"), "1b-other.md": "Other"})
			got, known := pins("1a-work.md")
			if !known {
				t.Fatal("the run has no such step")
			}
			want := test.want(p.Path)
			if want == nil {
				if got != nil {
					t.Errorf("the pin is %+v, want none", got)
				}
			} else {
				if got != nil && strings.Contains(got.Problem, want.Problem) {
					got.Problem = want.Problem
				}
				wantPin(t, "at the start", got, *want)
			}
			if other, _ := pins("1b-other.md"); other != nil {
				t.Errorf("the prompt without a project has the pin %+v", other)
			}
		})
	}
}

// Every way to start a prompt pins its project: the queue, a prompt from
// History and a recurring one.
func TestProjectPinEveryStart(t *testing.T) {
	text := promptWith("project: shop", "Work")
	t.Run("the queue and History", func(t *testing.T) {
		s := placeSettings(t, nil)
		folder := projectFolderIn(t, s, "shop")
		storedProjects(t, s, shopAt(folder))
		pins := pinsAtStart(t)
		e := idleEngine(t, s)
		withQueue(t, e, queuedPrompt(1, "work.md", "a", "upload", "", text))
		id := startQueuedNight(t, e).ID
		e.startLoop()
		want := stepProject{ID: "shop", Name: "Web shop", Path: folder}
		name := finish(t, e, id, ended).Steps[0].Name
		pin, _ := pins(name)
		wantPin(t, "from the queue", pin, want)

		response, body := queuePost(t, e, fmt.Sprintf(`{"history":{"run":%q,"step":%q},"new_chain":true}`, id, name))
		queuePostedID(t, response, body)
		again := finish(t, e, rerunStarted(t, e, id), ended).Steps[0]
		if again.RerunOf == nil || again.RerunOf.Run != id {
			t.Fatalf("the step does not run again: %+v", again)
		}
		pin, _ = pins(again.Name)
		wantPin(t, "from History", pin, want)
	})
	t.Run("a recurring prompt", func(t *testing.T) {
		s := recurringSettings(t, nil)
		folder := projectFolderIn(t, s, "shop")
		storedProjects(t, s, shopAt(folder))
		m := manual(t, s)
		m.add("review", quarterHourly, text)
		m.settle(instant(t, "2026-12-21T08:50:00Z"))
		m.tick(instant(t, "2026-12-21T09:00:00Z"))
		m.wantRuns("review@2026-12-21T09:00:00Z")
		wantPin(t, "recurring", m.e.runs[0].Steps[0].Project, stepProject{ID: "shop", Name: "Web shop", Path: folder})
	})
}

// The first attempt adds the inode, and a restart keeps the whole pin.
func TestProjectPinRestart(t *testing.T) {
	s := placeSettings(t, nil)
	folder := projectFolderIn(t, s, "shop")
	storedProjects(t, s, shopAt(folder))
	got := captureEvents(t)
	e, id := startNight(t, s, map[string]string{"1a-work.md": promptWith("project: shop", "Work"), "1b-other.md": "Other"})
	finish(t, e, id, ended)
	if started := oneAbout(t, got, "step.started", "1a-work.md"); !is(started, "project", "shop") {
		t.Errorf("step.started: %+v", started)
	}
	if started := oneAbout(t, got, "step.started", "1b-other.md"); !lacks(started, "project") {
		t.Errorf("step.started without a project: %+v", started)
	}
	want := stepProject{ID: "shop", Name: "Web shop", Path: folder, Inode: inodeAt(t, folder)}
	wantPin(t, "run.json", runOnDisk(t, e, id).getStep("1a-work.md").Project, want)
	again := restarted(t, e, s)
	locked(again, id, func(r *run) { wantPin(t, "after the restart", r.getStep("1a-work.md").Project, want) })
}

// A problem of the start stops no attempt whose project can be used by then.
func TestProjectPinProblemGone(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: other", "Work"), nil)
	pin := func() (pin *stepProject) {
		locked(p.e, p.j.run, func(r *run) { pin = r.getStep(p.j.step).Project })
		return pin
	}
	wantPin(t, "at the start", pin(), stepProject{ID: "other", Problem: "there is no project with this ID"})
	p.setProjects(newProject("other", "Other", p.folder, time.Now()))
	harnessGiven(t, p.attempt(t.Context()))
	want := stepProject{ID: "other", Name: "Other", Path: p.folder, Inode: inodeAt(t, p.folder)}
	wantPin(t, "after the attempt", pin(), want)
	wantPin(t, "run.json", runOnDisk(t, p.e, p.j.run).Steps[0].Project, want)
}

// A folder that is gone is a problem of the pin, which still says where the
// session worked. When it is back, the session goes on.
func TestProjectPinFolderMissing(t *testing.T) {
	n := startLimitedNight(t, nil)
	away := n.folder + "-away"
	must(t, os.Rename(n.folder, away))
	n.goOn()
	r := finish(t, n.e, n.id, ended)
	want := stepProject{ID: "shop", Name: "Web shop", Path: n.folder, Inode: inodeAt(t, away)}
	broken := want
	broken.Problem = "its folder " + n.folder + " is missing"
	wantPin(t, "while the folder is gone", runOnDisk(t, n.e, n.id).Steps[0].Project, broken)
	if p := r.Steps[0]; p.Status != "failed" || p.Session != n.session {
		t.Errorf("the step is %s with session %q, want %q", p.Status, p.Session, n.session)
	}

	must(t, os.Rename(away, n.folder))
	locked(n.e, n.id, func(r *run) { // another attempt with the session it has
		r.Finished = time.Time{}
		transition(r, r.Steps[0], change{state: "queued"}, time.Now())
	})
	n.e.notify()
	r = finish(t, n.e, n.id, ended)
	if p := r.Steps[0]; p.Status != "done" || p.Session != n.session {
		t.Errorf("the step is %s with session %q, want %q", p.Status, p.Session, n.session)
	}
	wantPin(t, "when it is back", r.Steps[0].Project, want)
}

// Without a pin there is no place to keep, so the problem comes with what the
// list knows.
func TestProjectPinProblemWithoutPin(t *testing.T) {
	p := newPlaceRun(t, promptWith("project: shop", "Work"), nil)
	locked(p.e, p.j.run, func(r *run) { r.Steps[0].Project = nil })
	must(t, os.Remove(p.folder))
	if o := p.attempt(t.Context()); o.err == nil || !o.final {
		t.Fatalf("the attempt: %+v", o)
	}
	locked(p.e, p.j.run, func(r *run) {
		wantPin(t, "the step", r.Steps[0].Project, stepProject{ID: "shop", Name: "Web shop", Path: p.folder, Problem: "its folder " + p.folder + " is missing"})
	})
}

// replaceFolder puts another folder at the path. Both exist for a moment, so
// that the new one cannot get the inode of the old one.
func replaceFolder(t *testing.T, folder string) {
	t.Helper()
	other := filepath.Join(filepath.Dir(folder), "another")
	must(t, os.Mkdir(other, 0700))
	must(t, os.Rename(folder, folder+"-before"))
	must(t, os.Rename(other, folder))
}
