package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// outputCheckRun is an engine with one run of one prompt, and the settings
// that were loaded with harness.output_dir set to "out", a folder that is not
// there yet. What a test does to the file system afterwards happened after load.
func outputCheckRun(t *testing.T, body string) (*settings, *engine, job) {
	t.Helper()
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
	must(t, validateOutputDir(s))
	e := idleEngine(t, s)
	r, err := e.createRun(time.Now(), []prompt{{Name: "1a-work.md", Chain: "a", Raw: []byte(body)}}, nil, nil, "manual")
	must(t, err)
	return s, e, job{r.ID, r.Steps[0].Name}
}

// harnessGiven is what the fake harness was given in the session of an attempt.
func harnessGiven(t *testing.T, o outcome) string {
	t.Helper()
	if o.err != nil || o.session == "" {
		t.Fatalf("attempt: session %q, %v", o.session, o.err)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), o.session))
	must(t, err)
	return strings.TrimRight(string(b), "\n")
}

// refusedAttempt fails the test unless the attempt ended before a new session
// was started, for good, with a reason that names the setting and the cause.
// The inbox and the results lie in folders.share, which the rule names first.
func refusedAttempt(t *testing.T, s *settings, j job, o outcome, cause string) {
	t.Helper()
	if o.err == nil || !strings.Contains(o.err.Error(), "harness.output_dir") || !strings.Contains(o.err.Error(), cause) {
		t.Fatalf("the attempt gave %v, want a refusal of harness.output_dir that names %q", o.err, cause)
	}
	if !o.final {
		t.Error("the refusal can be tried again: the link is still there then")
	}
	if o.session != "" {
		t.Errorf("a session was started: %q", o.session)
	}
	state, err := os.ReadFile(filepath.Join(s.folder("results"), j.run, ".state", "run.json"))
	must(t, err)
	if strings.Contains(string(state), "output_dir") {
		t.Errorf("run.json names the refused folder: %s", state)
	}
}

// The check of harness.output_dir at load cannot see a link that is made or
// pointed elsewhere later, so each attempt that tells a prompt the folder
// repeats it against the file system as it is then.
func TestOutputDirCheckedAtAttempt(t *testing.T) {
	attempt := func(e *engine, s *settings, j job, in attemptInput) outcome {
		in.at, in.cancel = time.Now(), func(error) {}
		o, _ := e.attempt(context.Background(), j, s, in)
		return o
	}
	t.Run("a link into the inbox made after load", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(filepath.Dir(s.file), "out"))
		refusedAttempt(t, s, j, attempt(e, s, j, attemptInput{}), "folders.share")
	})
	t.Run("a link pointed at the results after load", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Write to {output_dir}/a.txt")
		home := filepath.Dir(s.file)
		must(t, os.MkdirAll(filepath.Join(home, "real"), 0o755))
		linkOrSkip(t, filepath.Join(home, "real"), filepath.Join(home, "out"))
		must(t, validateOutputDir(s))
		must(t, os.Remove(filepath.Join(home, "out")))
		linkOrSkip(t, folderPath(s, "results"), filepath.Join(home, "out"))
		refusedAttempt(t, s, j, attempt(e, s, j, attemptInput{}), "folders.share")
	})
	t.Run("a link without a target made after load", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		home := filepath.Dir(s.file)
		linkOrSkip(t, filepath.Join(home, "later"), filepath.Join(home, "out"))
		refusedAttempt(t, s, j, attempt(e, s, j, attemptInput{}), "symbolic link")
	})
	t.Run("the fresh session after a lost one", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(filepath.Dir(s.file), "out"))
		refusedAttempt(t, s, j, attempt(e, s, j, attemptInput{session: "gone"}), "folders.share")
	})
	t.Run("a healthy folder gets the note", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		must(t, os.MkdirAll(outputDir(s), 0o755))
		want := strings.ReplaceAll(outputNoteText, "{output_dir}", outputDir(s)) + "\n\nWork"
		if got := harnessGiven(t, attempt(e, s, j, attemptInput{})); got != want {
			t.Fatalf("the harness was given %q, want %q", got, want)
		}
	})
	t.Run("a healthy folder fills the placeholder", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Write to {output_dir}/a.txt")
		if got, want := harnessGiven(t, attempt(e, s, j, attemptInput{})), "Write to "+outputDir(s)+"/a.txt"; got != want {
			t.Fatalf("the harness was given %q, want %q", got, want)
		}
	})
	t.Run("a prompt with a project is not checked", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(filepath.Dir(s.file), "out"))
		if got := harnessGiven(t, attempt(e, s, j, attemptInput{options: overrides{Workdir: t.TempDir()}})); got != "Work" {
			t.Fatalf("a prompt with a workdir was given %q", got)
		}
	})
	t.Run("a session that goes on is not told the folder, so not checked", func(t *testing.T) {
		s, e, j := outputCheckRun(t, "Work")
		first := attempt(e, s, j, attemptInput{})
		harnessGiven(t, first)
		linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(filepath.Dir(s.file), "out"))
		if o := attempt(e, s, j, attemptInput{session: first.session}); o.err != nil || o.session != first.session {
			t.Fatalf("the resumed attempt: session %q, want %q, %v", o.session, first.session, o.err)
		}
	})
}

// A refused output folder fails the step before the harness starts, once: no
// retry can repair a link. A prompt with a project beside it runs as always.
func TestOutputDirRefusedStep(t *testing.T) {
	got := captureEvents(t)
	s := quietSettings(t, func(c config) { c["harness"]["output_dir"] = "out" })
	must(t, validateOutputDir(s))
	linkOrSkip(t, folderPath(s, "inbox"), filepath.Join(filepath.Dir(s.file), "out"))
	e, id := startNight(t, s, map[string]string{
		"1a-work.md":    "Work",
		"1b-project.md": "---\nworkdir: " + t.TempDir() + "\n---\nWork",
	})
	r := finish(t, e, id, ended)
	refused, project := r.getStep("1a-work.md"), r.getStep("1b-project.md")
	if project.Status != "done" {
		t.Errorf("the prompt with a project is %s, want done", project.Status)
	}
	if refused.Status != "failed" || refused.Attempts != 1 || refused.Session != "" || refused.OutputDir != "" {
		t.Fatalf("the refused step: status %s, %d attempts, session %q, output folder %q", refused.Status, refused.Attempts, refused.Session, refused.OutputDir)
	}
	if names := stepRecords(got, "1a-work.md"); strings.Join(names, " ") != "step.started step.failed" {
		t.Fatalf("records: %v", names)
	}
	failed := oneAbout(t, got, "step.failed", "1a-work.md")
	if !is(failed, "cause", "attempt") || !is(failed, "phase", "prepare") || !is(failed, "attempts", 1) || !lacks(failed, "exit_code", "last_lines") {
		t.Fatalf("failed: %+v", failed)
	}
	for _, text := range []string{failed.Message, fieldText(failed.Data["err"]), refused.Events[len(refused.Events)-1].Note} {
		if !strings.Contains(text, "harness.output_dir") || !strings.Contains(text, "folders.share") {
			t.Errorf("the reason does not name the setting and the cause: %q", text)
		}
	}
}
