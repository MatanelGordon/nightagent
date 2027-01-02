package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var wantedID = regexp.MustCompile(`^[a-z2-7]{16}$`)

// wantOwn fails the test unless the step has a folder of its own in base that
// run.json, the note of its session and the harness all name alike.
func wantOwn(t *testing.T, p *step, base string) string {
	t.Helper()
	dir := filepath.Join(base, p.OutputID)
	if !wantedID.MatchString(p.OutputID) || p.Told == nil || p.Told.Dir != dir || p.OutputDir != dir {
		t.Fatalf("the step %q has the ID %q, was told %+v and has the folder %q, want one in %s: %s", p.Name, p.OutputID, p.Told, p.OutputDir, base, lastNote(p))
	}
	if got := given(t, p); !strings.HasPrefix(got, noteFor(dir)+"\n\n") {
		t.Fatalf("the harness was given %q, want the note for %s", got, dir)
	}
	if seen := lastSeen(t); seen != "dir="+dir && !strings.HasPrefix(seen, "dir="+dir+" ") {
		t.Fatalf("the harness saw %q, want the folder %s", seen, dir)
	}
	return dir
}

func TestOutputFolderOwn(t *testing.T) {
	t.Run("two steps get two folders", func(t *testing.T) {
		s := tellingSettings(t, "harness", nil)
		e, id := startNight(t, s, map[string]string{"1a-one.md": "One", "2a-two.md": "Two"})
		r := finish(t, e, id, ended)
		one, two := r.getStep("1a-one.md"), r.getStep("2a-two.md")
		if one.Status != "done" || two.Status != "done" || one.OutputID == two.OutputID {
			t.Fatalf("the steps are %s and %s with the IDs %q and %q", one.Status, two.Status, one.OutputID, two.OutputID)
		}
		wantOwn(t, two, outputDir(s))
		if one.Told.Dir != filepath.Join(outputDir(s), one.OutputID) || !wantedID.MatchString(one.OutputID) {
			t.Errorf("the first step has %q and %+v", one.OutputID, one.Told)
		}
		if state := savedStep(t, s, job{id, two.Name}); strings.Count(state, `"output_id": "`) != 2 {
			t.Errorf("run.json: %s", state)
		}
		if _, err := os.Stat(one.Told.Dir); !os.IsNotExist(err) {
			t.Errorf("NightAgent made the folder: %v", err)
		}
	})
	t.Run("the switch is off", func(t *testing.T) {
		o := ownStepOf(t, "Work", func(c config) { c["harness"]["output_per_step"] = false })
		p := o.attempt(t)
		if p.OutputID != "" || p.OutputDir != o.base || p.Told == nil || p.Told.Dir != o.base || given(t, p) != noteFor(o.base)+"\n\nWork" {
			t.Errorf("the step has the ID %q, the folder %q, %+v and was given %q", p.OutputID, p.OutputDir, p.Told, given(t, p))
		}
	})
	t.Run("the placeholder names it", func(t *testing.T) {
		o := ownStepOf(t, "Write to {output_dir}/a.txt", nil)
		p := o.attempt(t)
		if dir := filepath.Join(o.base, p.OutputID); p.OutputID == "" || p.OutputDir != dir || given(t, p) != "Write to "+dir+"/a.txt" {
			t.Errorf("the step has the ID %q and the folder %q, and was given %q", p.OutputID, p.OutputDir, given(t, p))
		}
	})
	t.Run("a relative setting stays inside", func(t *testing.T) {
		o := ownStepOf(t, "Work", func(c config) { c["harness"]["output_dir"] = "out" })
		p := o.attempt(t)
		wantOwn(t, p, filepath.Join(filepath.Dir(o.s.file), "out"))
		if !p.Told.Inside {
			t.Error("the step does not know that the folder has to stay inside")
		}
	})
	t.Run("a new run gets a new folder", func(t *testing.T) {
		o := ownStepOf(t, "Work", nil)
		first := o.attempt(t)
		r, err := o.e.createRun(time.Now(), []prompt{{Name: "1a-work.md", Chain: "a", Raw: []byte("Work"), RerunOf: &rerunOf{Run: o.j.run, Step: o.j.step}}}, nil, nil, "rerun")
		must(t, err)
		o.j.run = r.ID
		if again := o.attempt(t); wantOwn(t, again, o.base) == first.OutputDir {
			t.Errorf("Run again has the folder %s again", first.OutputDir)
		}
	})
}

// No name can change where files go: the ID is all that is added to the setting.
func TestOutputFolderNames(t *testing.T) {
	s := tellingSettings(t, "harness", nil)
	e := idleEngine(t, s)
	for _, name := range []string{"1a-..%2f..%2fetc.md", "1a-with a space.md", "1a-..; rm -rf.md", "1a-日本\u202e.md", "1a-....md"} {
		r, err := e.createRun(time.Now(), []prompt{{Name: name, Chain: "../../etc", Slug: "../etc", Source: "../source", Raw: []byte("Work")}}, nil, nil, "manual")
		must(t, err)
		o := &ownStep{s: s, e: e, j: job{r.ID, name}, base: outputDir(s)}
		wantOwn(t, o.attempt(t), o.base)
	}
}

// A step keeps its folder for every session, whatever became of the settings.
func TestOutputFolderPinned(t *testing.T) {
	saves := map[string]func(*testing.T, *ownStep){
		"the same settings": func(*testing.T, *ownStep) {},
		"another folder":    func(t *testing.T, o *ownStep) { o.set(t, "output_dir", t.TempDir()) },
		"no folder":         func(t *testing.T, o *ownStep) { o.set(t, "output_dir", "") },
		"the switch off":    func(t *testing.T, o *ownStep) { o.set(t, "output_per_step", false) },
	}
	for name, test := range map[string]struct {
		then   func(*testing.T, *ownStep)
		goesOn bool // the session does
	}{
		"a retry that goes on":        {func(*testing.T, *ownStep) {}, true},
		"a retry with a new session":  {func(t *testing.T, o *ownStep) { o.change(t, func(p *step) { p.Session = "" }) }, false},
		"a lost session":              {loseSession, false},
		"another harness":             {anotherHarness, false},
		"a restart":                   {func(t *testing.T, o *ownStep) { o.restart(t) }, true},
		"a restart and a new session": {func(t *testing.T, o *ownStep) { o.change(t, func(p *step) { p.Session = "" }); o.restart(t) }, false},
		"Retry":                       {func(t *testing.T, o *ownStep) { o.failed(t); o.control(t, "retry") }, false},
		"Rerun":                       {func(t *testing.T, o *ownStep) { o.failed(t); o.control(t, "rerun") }, false},
		"Retry after a restart":       {func(t *testing.T, o *ownStep) { o.failed(t); o.restart(t); o.control(t, "retry") }, false},
	} {
		for saved, save := range saves {
			t.Run(name+", "+saved, func(t *testing.T) {
				o := ownStepOf(t, "[FAIL] Work", nil)
				first := o.attempt(t)
				wantOwn(t, first, o.base)
				save(t, o)
				test.then(t, o)
				next := o.attempt(t)
				wantOwn(t, next, o.base)
				if next.OutputID != first.OutputID || (next.Session == first.Session) != test.goesOn {
					t.Errorf("the ID was %q and is %q, the session was %q and is %q", first.OutputID, next.OutputID, first.Session, next.Session)
				}
			})
		}
	}
}

// loseSession makes the harness forget the session of the step.
func loseSession(t *testing.T, o *ownStep) {
	t.Helper()
	must(t, os.Remove(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), o.saved(t).Session)))
}

// anotherHarness saves another harness, which cannot go on with the session.
func anotherHarness(t *testing.T, o *ownStep) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "another")
	must(t, os.WriteFile(path, []byte(tellingHarness), 0700))
	o.set(t, "command", []string{path, "-p", "{prompt}"})
}

// failed takes the automatic retries until the step has failed for good.
func (o *ownStep) failed(t *testing.T) {
	t.Helper()
	for range 3 {
		if o.saved(t).Status == "failed" {
			return
		}
		o.attempt(t)
	}
	t.Fatalf("the step is %s", o.saved(t).Status)
}

func TestOutputFolderReset(t *testing.T) {
	p := step{Session: "s", OutputDir: "/tmp/k7m2x4q5w3hn6tbd", OutputID: "k7m2x4q5w3hn6tbd", Told: &toldOutput{Dir: "/tmp/k7m2x4q5w3hn6tbd"}, OutputFiles: &outputFiles{Count: 3}}
	resetStep(&p, time.Now())
	if p.OutputDir != "" || p.OutputFiles != nil || p.OutputID == "" || p.Told == nil {
		t.Errorf("a reset step: %+v", p)
	}
}

// What is read back from run.json is used as a path only when NightAgent can
// have written it.
func TestOutputFolderChanged(t *testing.T) {
	const other = "k7m2x4q5w3hn6tbd"
	for name, change := range map[string]func(p *step){
		"other characters":             func(p *step) { p.OutputID = "K7M2X4Q5W3HN6TB1"; p.Told.Dir = "/bad/" + p.OutputID },
		"a path":                       func(p *step) { p.OutputID = "../x"; p.Told.Dir = "/bad/../x" },
		"too long":                     func(p *step) { p.OutputID += "a"; p.Told.Dir = "/bad/" + p.OutputID },
		"a line more":                  func(p *step) { p.OutputID += "\n"; p.Told.Dir = "/bad/" + p.OutputID },
		"nothing told":                 func(p *step) { p.Told = nil },
		"no folder told":               func(p *step) { p.Told.Dir = "" },
		"another ID than the folder":   func(p *step) { p.OutputID = other },
		"another folder than the ID":   func(p *step) { p.Told.Dir = "/bad/folder" },
		"a slash at the end":           func(p *step) { p.Told.Dir += "/" },
		"a relative folder":            func(p *step) { p.Told.Dir = "bad/" + p.OutputID },
		"dots on the way":              func(p *step) { p.Told.Dir = "/bad/../etc/" + p.OutputID },
		"a placeholder in the folder":  func(p *step) { p.Told.Dir = "/bad/{prompt}/" + p.OutputID },
		"a line break in the folder":   func(p *step) { p.Told.Dir = "/bad/\n/" + p.OutputID },
		"a folder that is much longer": func(p *step) { p.Told.Dir = "/bad" + strings.Repeat("/long", 300) + "/" + p.OutputID },
	} {
		for _, goesOn := range []bool{false, true} {
			title, want := name+", a new session", "the prompt was not started, because "
			if goesOn {
				title, want = name+", a session that goes on", "the session was not continued, because "
			}
			t.Run(title, func(t *testing.T) {
				got := captureEvents(t)
				o := ownStepOf(t, "[FAIL] Work", nil)
				o.attempt(t)
				o.change(t, func(p *step) {
					change(p)
					if !goesOn {
						p.Session = ""
					}
				})
				o.restart(t)
				p := o.attempt(t)
				if note := lastNote(p); p.Status != "failed" || note != want+"the folder of this step in run.json is not one that NightAgent made"+pinnedWayOut {
					t.Errorf("the step is %s: %s", p.Status, note)
				}
				if seen := seenByHarness(t); len(seen) != 1 {
					t.Errorf("the harness was started: %q", seen)
				}
				started := about(got, "step.started", o.j.step)
				if len(started) != 2 || !lacks(started[1], "output_dir") || p.outputLine() != "" {
					t.Errorf("started %+v, the line %q", started, p.outputLine())
				}
			})
		}
	}
}

// Only a prompt whose folder comes from the setting gets a folder of its own.
func TestOutputFolderNotOwn(t *testing.T) {
	mine, work := t.TempDir(), t.TempDir()
	for name, test := range map[string]struct{ front, folder string }{
		"output_dir in the front matter": {"output_dir: " + mine, mine},
		"the same beside a workdir":      {"output_dir: " + mine + "\nworkdir: " + work, mine},
		"an empty output_dir":            {"output_dir:", ""},
		"a workdir":                      {"workdir: " + work, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p := ownStepOf(t, promptWith(test.front, "Work"), nil).attempt(t)
			if p.Status != "done" || p.OutputID != "" || p.OutputFiles != nil || p.OutputDir != test.folder {
				t.Errorf("the step is %s with the ID %q, the files %+v and the folder %q", p.Status, p.OutputID, p.OutputFiles, p.OutputDir)
			}
		})
	}
	t.Run("a project", func(t *testing.T) {
		s := tellingSettings(t, "harness", nil)
		storedProjects(t, s, shopAt(projectFolderIn(t, s, "shop")))
		p := ownStepIn(t, s, promptWith("project: shop", "Work")).attempt(t)
		if p.Status != "done" || p.OutputID != "" || p.OutputDir != "" || p.Told != nil || lastSeen(t) != "unset" {
			t.Errorf("the step is %s with the ID %q, the folder %q and %+v, and the harness saw %q", p.Status, p.OutputID, p.OutputDir, p.Told, lastSeen(t))
		}
	})
}

// A session from before the switch was told the shared folder and keeps it. The
// next new session gets a folder of its own.
func TestOutputFolderFromBefore(t *testing.T) {
	o := ownStepOf(t, "[BUDGET:2] Work", func(c config) { c["harness"]["output_per_step"] = false })
	first := o.attempt(t)
	o.set(t, "output_per_step", true)
	next := o.attempt(t)
	if next.Session != first.Session || next.OutputID != "" || next.OutputDir != o.base || lastSeen(t) != "dir="+o.base+" pass="+o.base {
		t.Fatalf("the session that goes on has the ID %q and the folder %q, and saw %q", next.OutputID, next.OutputDir, lastSeen(t))
	}
	loseSession(t, o)
	wantOwn(t, o.attempt(t), o.base)
}

// The folder of a step is looked at before each session, and so is the one it
// lies in.
func TestOutputFolderLedElsewhere(t *testing.T) {
	type change = func(*testing.T, *ownStep, *step)
	linked := func(t *testing.T, target, link string) {
		t.Helper()
		must(t, os.RemoveAll(link))
		linkOrSkip(t, target, link)
	}
	intoInbox := func(t *testing.T, o *ownStep, p *step) { linked(t, folderPath(o.s, "inbox"), p.OutputDir) }
	toHome := func(t *testing.T, o *ownStep, p *step) { linked(t, filepath.Dir(o.s.file), o.base) }
	for name, test := range map[string]struct {
		change change
		rule   string
	}{
		"its own folder leads into the inbox":             {intoInbox, "folders.share"},
		"the folder above leads to the configuration now": {toHome, "must not be the folder of the configuration file"},
	} {
		for _, goesOn := range []bool{false, true} {
			for _, earlier := range []bool{false, true} {
				title := name + map[bool]string{false: ", a new session", true: ", a session that goes on"}[goesOn] + map[bool]string{false: "", true: ", another setting"}[earlier]
				t.Run(title, func(t *testing.T) {
					o := ownStepOf(t, "[FAIL] Work", nil)
					first := o.attempt(t)
					test.change(t, o, first)
					if earlier {
						o.set(t, "output_dir", t.TempDir())
					}
					if !goesOn {
						o.change(t, func(p *step) { p.Session = "" })
					}
					p := o.attempt(t)
					note, told := lastNote(p), "the session was told "+first.OutputDir
					if p.Status != "failed" || !strings.Contains(note, "no longer allowed") || !strings.Contains(note, test.rule) || !strings.Contains(note, first.OutputDir+", which now leads to ") {
						t.Errorf("the step is %s: %s", p.Status, note)
					}
					if !strings.HasSuffix(note, pinnedWayOut) || strings.Contains(note, "harness.output_dir must") == earlier {
						t.Errorf("what helps, or which folder is wrong: %s", note)
					}
					if strings.Contains(note, told) != (goesOn && earlier) {
						t.Errorf("who was told what: %s", note)
					}
					if len(seenByHarness(t)) != 1 {
						t.Error("the harness was started")
					}
				})
			}
		}
	}
}

// Retry does not help a step whose own folder is on a disk that died. The reason
// says what does.
func TestOutputFolderGone(t *testing.T) {
	o := ownStepOf(t, "[FAIL] Work", nil)
	first := o.attempt(t)
	blockedFolderCheck(t, o.s, o.base, 20*time.Millisecond)
	o.change(t, func(p *step) { p.Session = "" })
	p := o.attempt(t)
	if note := lastNote(p); p.Status != "failed" || p.OutputID != first.OutputID || !strings.Contains(note, "did not answer within") || !strings.HasSuffix(note, pinnedWayOut) {
		t.Errorf("the step is %s: %s", p.Status, note)
	}
	o.change(t, func(p *step) { p.OutputID, p.OutputDir, p.Told = "", "", nil })
	fresh := o.attempt(t)
	if note := lastNote(fresh); fresh.Status != "failed" || strings.Contains(note, pinnedWayOut) {
		t.Errorf("a step without a folder yet is %s: %s", fresh.Status, note)
	}
}

// A state that cannot be saved leaves the step as it was.
func TestOutputFolderNotSaved(t *testing.T) {
	o := ownStepOf(t, "Work", nil)
	must(t, os.Remove(o.e.statePath(o.j.run)))
	must(t, os.MkdirAll(filepath.Join(o.e.statePath(o.j.run), "in-the-way"), 0o755))
	in := attemptInput{at: time.Now(), cancel: func(error) {}, folder: stepFolder{id: newOutputID()}}
	if out, _ := o.e.attempt(t.Context(), o.j, o.s, in); out.err == nil || !strings.Contains(out.err.Error(), "save the output folder of the step") {
		t.Fatalf("the attempt gave %v", out.err)
	}
	locked(o.e, o.j.run, func(r *run) {
		if p := r.getStep(o.j.step); p.OutputID != "" || p.OutputDir != "" || p.Told != nil {
			t.Errorf("the step kept %q, %q and %+v", p.OutputID, p.OutputDir, p.Told)
		}
	})
	if len(seenByHarness(t)) != 0 {
		t.Error("the harness was started")
	}
}

// A base that is almost too long still works: the longer path of a folder in it
// could not be read back, so that step uses the shared one.
func TestOutputFolderLongSetting(t *testing.T) {
	long := "/" + strings.Repeat("a/", (outputDirBytes-4)/2) + "aa"
	o := ownStepOf(t, "[FAIL] Work", func(c config) { c["harness"]["output_dir"] = long })
	for range 2 {
		if p := o.attempt(t); p.OutputID != "" || p.OutputDir != long || p.Session == "" {
			t.Fatalf("the step has the ID %q and %d bytes of folder: %s", p.OutputID, len(p.OutputDir), lastNote(p))
		}
	}
}
