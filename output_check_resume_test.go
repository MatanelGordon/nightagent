package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// resumedOutput is a step whose first session ended, and how its next attempt
// goes on with that session.
type resumedOutput struct {
	s    *settings
	e    *engine
	j    job
	told string // the folder the step keeps
	in   attemptInput
}

func resumableOutput(t *testing.T, body string, options overrides) resumedOutput {
	t.Helper()
	s, e, j := outputCheckRun(t, body)
	in := attemptInput{options: options, at: time.Now(), cancel: func(error) {}}
	first, _ := e.attempt(context.Background(), j, s, in)
	harnessGiven(t, first)
	in.session = first.session
	locked(e, j.run, func(r *run) { in.told = r.getStep(j.step).OutputDir })
	return resumedOutput{s, e, j, in.told, in}
}

func (r resumedOutput) attempt(s *settings) outcome {
	o, _ := r.e.attempt(context.Background(), r.j, s, r.in)
	return o
}

// with is s with another harness.output_dir, as a save makes it.
func (r resumedOutput) with(t *testing.T, dir string) *settings {
	t.Helper()
	stored := cloneConfig(r.s.stored)
	stored["harness"]["output_dir"] = dir
	s, err := effective(r.s.file, stored)
	must(t, err)
	return s
}

func (r resumedOutput) goesOn(t *testing.T, o outcome) {
	t.Helper()
	if o.err != nil || o.session != r.in.session {
		t.Fatalf("the resumed attempt: session %q, want %q, %v", o.session, r.in.session, o.err)
	}
}

// refused fails the test unless the session was not continued, for good, for a
// reason with these words, and the step still has it and its folder.
func (r resumedOutput) refused(t *testing.T, o outcome, words ...string) {
	t.Helper()
	if o.err == nil || !o.final || o.started || o.session != "" {
		t.Fatalf("the resumed attempt: session %q, final %t, started %t, %v", o.session, o.final, o.started, o.err)
	}
	for _, word := range append(words, "the session was not continued, because its output folder", "harness.output_dir") {
		if !strings.Contains(o.err.Error(), word) {
			t.Errorf("the reason %q does not say %q", o.err, word)
		}
	}
	log, err := os.ReadFile(filepath.Join(r.s.folder("results"), r.j.run, ".state", r.j.step+".log"))
	must(t, err)
	if strings.Contains(string(log), "resuming: true") {
		t.Error("the harness was started")
	}
	locked(r.e, r.j.run, func(run *run) {
		if p := run.getStep(r.j.step); p.Session != r.in.session || p.OutputDir != r.told {
			t.Errorf("the step has session %q and folder %q, want %q and %q", p.Session, p.OutputDir, r.in.session, r.told)
		}
	})
}

// A session that goes on still writes to the folder it was told, so that folder
// is checked again, whatever the setting says now.
func TestOutputDirResumed(t *testing.T) {
	intoInbox := func(t *testing.T, r resumedOutput) {
		t.Helper()
		linkOrSkip(t, folderPath(r.s, "inbox"), filepath.Join(filepath.Dir(r.s.file), "out"))
	}
	t.Run("a good folder", func(t *testing.T) {
		r := resumableOutput(t, "Work", overrides{})
		if r.told != outputDir(r.s) {
			t.Fatalf("the step keeps the folder %q", r.told)
		}
		r.goesOn(t, r.attempt(r.s))
	})
	t.Run("the folder leads into the inbox now", func(t *testing.T) {
		r := resumableOutput(t, "Work", overrides{})
		intoInbox(t, r)
		r.refused(t, r.attempt(r.s), "no longer allowed", "folders.share", "which now leads to")
	})
	t.Run("a dead link", func(t *testing.T) {
		r := resumableOutput(t, "Work", overrides{})
		deadLink(t, r.told)
		r.refused(t, r.attempt(r.s), "symbolic link")
	})
	t.Run("another setting, and the folder is fine", func(t *testing.T) {
		r := resumableOutput(t, "Work", overrides{})
		r.goesOn(t, r.attempt(r.with(t, "other")))
	})
	t.Run("another setting that is bad, and the folder is fine", func(t *testing.T) {
		r := resumableOutput(t, "Work", overrides{})
		s := r.with(t, "other")
		linkOrSkip(t, folderPath(r.s, "inbox"), filepath.Join(filepath.Dir(r.s.file), "other"))
		r.goesOn(t, r.attempt(s))
	})
	for name, dir := range map[string]string{"another setting": "other", "no setting any more": ""} {
		t.Run(name+", and the folder is bad", func(t *testing.T) {
			r := resumableOutput(t, "Work", overrides{})
			s := r.with(t, dir)
			intoInbox(t, r)
			r.refused(t, r.attempt(s), "folders.share", "the session was told "+r.told+", which now leads to")
		})
	}
	t.Run("another setting, and the folder is outside the configuration folder", func(t *testing.T) {
		// Only a relative setting must stay inside.
		r := resumableOutput(t, "Work", overrides{})
		linkOrSkip(t, t.TempDir(), r.told)
		r.goesOn(t, r.attempt(r.with(t, "other")))
		r.refused(t, r.attemptAgain(t), "must stay inside the folder of the configuration file")
	})
	t.Run("told by the prompt itself", func(t *testing.T) {
		r := resumableOutput(t, "Write to {output_dir}/a.txt", overrides{})
		if r.told != "" {
			t.Fatalf("the step keeps the folder %q", r.told)
		}
		intoInbox(t, r)
		r.refused(t, r.attempt(r.s), "folders.share")
	})
	t.Run("a project, so the words stay", func(t *testing.T) {
		r := resumableOutput(t, "Write to {output_dir}/a.txt", overrides{Workdir: t.TempDir()})
		intoInbox(t, r)
		r.goesOn(t, r.attempt(r.s))
	})
	t.Run("slow, then it answers", func(t *testing.T) {
		r := resumableOutput(t, "Work", overrides{})
		answers := blockedOutputCheck(t, r.s, 500*time.Millisecond)
		go func() { waitForLook(r.s, overdue); answers() }()
		r.goesOn(t, inTime(t, func() outcome { return r.attempt(r.s) }))
	})
	t.Run("no answer", func(t *testing.T) {
		r := resumableOutput(t, "Work", overrides{})
		blockedOutputCheck(t, r.s, 50*time.Millisecond)
		r.refused(t, inTime(t, func() outcome { return r.attempt(r.s) }), "did not answer within 50ms, nor within 50ms more")
	})
}

// attemptAgain is attempt with the settings of the first session, on a log that
// holds nothing of the attempts before it.
func (r resumedOutput) attemptAgain(t *testing.T) outcome {
	t.Helper()
	must(t, os.Remove(filepath.Join(r.s.folder("results"), r.j.run, ".state", r.j.step+".log")))
	return r.attempt(r.s)
}

// A step that waits for its usage limit goes on with its session. Its folder
// was pointed into the inbox meanwhile: the step fails before the harness
// starts and keeps what a person needs to look at.
func TestOutputDirResumedStep(t *testing.T) {
	got := captureEvents(t)
	s := quietSettings(t, func(c config) {
		c["harness"]["output_dir"] = "out"
		c["budget"]["retry_minutes"] = 0.03
	})
	e, id := startNight(t, s, map[string]string{"1a-work.md": "[BUDGET:1] Work"})
	waiting := finish(t, e, id, func(r *run) bool { return r.getStep("1a-work.md").Status == "waiting_for_budget" })
	before := waiting.getStep("1a-work.md")
	linkOrSkip(t, folderPath(s, "inbox"), outputDir(s))
	r := finish(t, e, id, ended)
	p := r.getStep("1a-work.md")
	if p.Status != "failed" || p.Attempts != 2 || before.Session == "" || p.Session != before.Session || p.OutputDir != outputDir(s) {
		t.Fatalf("the step: %s after %d attempts, session %q, want %q, folder %q", p.Status, p.Attempts, p.Session, before.Session, p.OutputDir)
	}
	failed := oneAbout(t, got, "step.failed", "1a-work.md")
	if !is(failed, "cause", "attempt") || !is(failed, "phase", "prepare") || !lacks(failed, "exit_code") || !strings.Contains(fieldText(failed.Data["err"]), "the session was not continued") {
		t.Fatalf("failed: %+v", failed)
	}
}
