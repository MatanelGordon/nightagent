package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
)

// Without harness.output_dir nothing of all this is there: not in what the
// harness gets, not in run.json, not in the record.
func TestOutputUnset(t *testing.T) {
	got := captureEvents(t)
	t.Setenv("NIGHTAGENT_OUTPUT_DIR", "/from/the/service")
	looks := countedLooks(t, nil)
	s := tellingSettings(t, "harness", func(c config) { c["harness"]["output_dir"] = "" })
	e, j := noteRun(t, s, "Work")
	o := &ownStep{s: s, e: e, j: j}
	p := o.attempt(t)
	if p.Status != "done" || given(t, p) != "Work" || lastSeen(t) != "unset" {
		t.Errorf("the step is %s, was given %q, and the harness saw %q", p.Status, given(t, p), lastSeen(t))
	}
	if state := savedStep(t, s, j); strings.Contains(state, "output") {
		t.Errorf("run.json: %s", state)
	}
	if !lacks(oneAbout(t, got, "step.started", j.step), "output_dir") || p.outputLine() != "" || looks.Load() != 0 {
		t.Errorf("the record %+v, the line %q, %d looks", got.named("step.started"), p.outputLine(), looks.Load())
	}
}

// countedLooks counts the looks for harness.dir_args, and replaces them by look
// when there is one.
func countedLooks(t *testing.T, look func(string) (fs.FileInfo, error)) *syncatomic.Int32 {
	t.Helper()
	var looks syncatomic.Int32
	before := statOutputDir
	if look == nil {
		look = before
	}
	statOutputDir = func(path string) (fs.FileInfo, error) { looks.Add(1); return look(path) }
	t.Cleanup(func() { statOutputDir = before })
	return &looks
}

// What the harness is told of the folder: its path in the environment, and by
// harness.dir_args the folder that is there already.
func TestOutputTold(t *testing.T) {
	setting := func(key string, value any) func(config) {
		return func(c config) { c["harness"][key] = value }
	}
	t.Run("a folder of its own", func(t *testing.T) {
		o := ownStepOf(t, "Work", nil)
		p := o.attempt(t)
		if want := "dir=" + o.base + "/" + p.OutputID + " pass=" + o.base; p.OutputID == "" || lastSeen(t) != want {
			t.Errorf("the harness saw %q, want %q", lastSeen(t), want)
		}
	})
	t.Run("a shared folder", func(t *testing.T) {
		o := ownStepOf(t, "Work", setting("output_per_step", false))
		o.attempt(t)
		if want := "dir=" + o.base + " pass=" + o.base; lastSeen(t) != want {
			t.Errorf("the harness saw %q, want %q", lastSeen(t), want)
		}
	})
	t.Run("a folder of the front matter", func(t *testing.T) {
		mine := t.TempDir()
		ownStepOf(t, promptWith("output_dir: "+mine, "Work"), nil).attempt(t)
		if want := "dir=" + mine + " pass=" + mine; lastSeen(t) != want {
			t.Errorf("the harness saw %q, want %q", lastSeen(t), want)
		}
	})
	t.Run("a folder that is not there", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "later")
		p := ownStepOf(t, "Work", setting("output_dir", base)).attempt(t)
		if want := "dir=" + base + "/" + p.OutputID; lastSeen(t) != want {
			t.Errorf("the harness saw %q, want %q", lastSeen(t), want)
		}
	})
	t.Run("a link to a folder", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "link")
		linkOrSkip(t, t.TempDir(), base)
		p := ownStepOf(t, "Work", setting("output_dir", base)).attempt(t)
		if want := "dir=" + base + "/" + p.OutputID + " pass=" + base; lastSeen(t) != want {
			t.Errorf("the harness saw %q, want %q", lastSeen(t), want)
		}
	})
	t.Run("a file", func(t *testing.T) {
		base := filepath.Join(t.TempDir(), "file")
		write(t, base, "no folder")
		p := ownStepOf(t, "Work", setting("output_dir", base)).attempt(t)
		if want := "dir=" + base + "/" + p.OutputID; lastSeen(t) != want {
			t.Errorf("the harness saw %q, want %q", lastSeen(t), want)
		}
	})
	t.Run("another machine", func(t *testing.T) {
		looks := countedLooks(t, nil)
		o := ownStepIn(t, tellingSettings(t, "nightagent-ssh", nil), "Work")
		p := o.attempt(t)
		if want := "dir=" + o.base + "/" + p.OutputID; p.OutputID == "" || lastSeen(t) != want || looks.Load() != 0 {
			t.Errorf("the harness saw %q after %d looks, want %q", lastSeen(t), looks.Load(), want)
		}
	})
	t.Run("a session that goes on", func(t *testing.T) {
		o := ownStepOf(t, "[BUDGET:1] Work", nil)
		first, next := o.attempt(t), o.attempt(t)
		seen := seenByHarness(t)
		if next.Status != "done" || next.Session != first.Session || len(seen) != 2 || seen[0] != seen[1] || !strings.HasSuffix(seen[1], " pass="+o.base) {
			t.Errorf("the step is %s and the harness saw %q", next.Status, seen)
		}
	})
	t.Run("no dir_args, no look", func(t *testing.T) {
		looks := countedLooks(t, nil)
		p := ownStepOf(t, "Work", setting("dir_args", []string{})).attempt(t)
		if p.Status != "done" || looks.Load() != 0 {
			t.Errorf("the step is %s after %d looks", p.Status, looks.Load())
		}
	})
	t.Run("only this look gets no answer", func(t *testing.T) {
		shortProjectLook(t, 50*time.Millisecond)
		release := make(chan struct{})
		t.Cleanup(sync.OnceFunc(func() { close(release) }))
		countedLooks(t, func(path string) (fs.FileInfo, error) { <-release; return os.Stat(path) })
		began := time.Now()
		o := ownStepOf(t, "Work", nil)
		p := o.attempt(t)
		if want := "dir=" + o.base + "/" + p.OutputID; p.Status != "done" || lastSeen(t) != want || time.Since(began) > 8*time.Second {
			t.Errorf("the step is %s and the harness saw %q after %s", p.Status, lastSeen(t), time.Since(began))
		}
	})
	t.Run("after the folders that were there before", func(t *testing.T) {
		s := quietSettings(t, setting("dir_args", []string{"--add-dir={dir}"}))
		files, context := t.TempDir(), t.TempDir()
		args := harnessFolderArgs(s, prompt{FilesPath: files, ContextPath: context, Project: promptProject{Context: "/project/context"}, Output: promptOutput{pass: "/out"}})
		if want := []string{"--add-dir=" + files, "--add-dir=" + context, "--add-dir=/project/context", "--add-dir=/out"}; !slices.Equal(args, want) {
			t.Errorf("got %q, want %q", args, want)
		}
	})
}

// folderChecks has room for 64 folders. The steps of a whole night that wait for
// one dead share take two places in it, for the checks and the counts, so every other look goes on.
func TestOutputFolderGate(t *testing.T) {
	s := tellingSettings(t, "harness", nil)
	blockedFolderCheck(t, s, outputDir(s), 20*time.Millisecond)
	blockedLook(t, "count "+outputDir(s))
	var wait sync.WaitGroup
	for range 70 {
		wait.Go(func() {
			folder, err := stepFolder{id: newOutputID()}.at(s, "")
			if err != nil {
				t.Error(err)
				return
			}
			place := attemptOutputPlace(s, prompt{Output: promptOutput{step: folder}}, "", nil)
			if err := checkedOutputDir(t.Context(), s, place); err == nil {
				t.Error("the folder answered")
			}
			if pass := passedOutputDir(t.Context(), s, place); pass != "" {
				t.Errorf("passed %q", pass)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			if files := countOutputFiles(ctx, folder.Dir, 10); files != nil {
				t.Errorf("counted %+v", files)
			}
		})
	}
	wait.Wait()
	folderChecks.mu.Lock()
	places := len(folderChecks.ops)
	folderChecks.mu.Unlock()
	if places != 2 {
		t.Errorf("the dead share takes %d places", places)
	}
	if err := folderChecks.answer(context.Background(), "another look", func() error { return nil }); err != nil {
		t.Errorf("another look: %v", err)
	}
}

// step.started names the folder as far as the launch knows it.
func TestOutputStarted(t *testing.T) {
	mine := t.TempDir()
	started := func(t *testing.T, got *capturedEvents, o *ownStep) record {
		t.Helper()
		found := about(got, "step.started", o.j.step)
		return found[len(found)-1]
	}
	t.Run("a folder of its own, at every attempt", func(t *testing.T) {
		got := captureEvents(t)
		o := ownStepOf(t, "[FAIL] Work", nil)
		first := o.attempt(t)
		if !is(started(t, got, o), "output_dir", first.OutputDir) || first.OutputDir == "" {
			t.Errorf("first: %+v, want %s", started(t, got, o), first.OutputDir)
		}
		o.attempt(t)
		if !is(started(t, got, o), "output_dir", first.OutputDir) {
			t.Errorf("the session that goes on: %+v", started(t, got, o))
		}
		o.change(t, func(p *step) { p.Session = "" })
		o.restart(t)
		o.attempt(t)
		if !is(started(t, got, o), "output_dir", first.OutputDir) {
			t.Errorf("a new session after a restart: %+v", started(t, got, o))
		}
	})
	for name, test := range map[string]struct{ front, want string }{
		"the front matter":    {"output_dir: " + mine, mine},
		"an empty output_dir": {"output_dir:", ""},
		"a workdir":           {"workdir: " + mine, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := captureEvents(t)
			o := ownStepOf(t, promptWith(test.front, "Work"), nil)
			o.attempt(t)
			if r := started(t, got, o); test.want == "" && !lacks(r, "output_dir") || test.want != "" && !is(r, "output_dir", test.want) {
				t.Errorf("started %+v, want %q", r, test.want)
			}
		})
	}
	t.Run("a shared folder", func(t *testing.T) {
		got := captureEvents(t)
		o := ownStepOf(t, "Work", func(c config) { c["harness"]["output_per_step"] = false })
		o.attempt(t)
		if !is(started(t, got, o), "output_dir", o.base) {
			t.Errorf("started %+v", started(t, got, o))
		}
	})
	t.Run("a step that was read from the disk before its first attempt", func(t *testing.T) {
		for _, front := range []string{"", "output_dir: " + mine} {
			got := captureEvents(t)
			o := ownStepOf(t, promptWith(front, "Work"), nil)
			o.restart(t)
			p := o.attempt(t)
			if r := started(t, got, o); !lacks(r, "output_dir") || p.OutputDir == "" {
				t.Errorf("%q: started %+v, the folder %q", front, r, p.OutputDir)
			}
		}
	})
}
